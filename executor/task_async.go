package executor

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func (tr *TaskRunner) executeAsyncAction(ctx context.Context, client *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) (*plugin.Result, error) {
	if taskConnection(ctx, server, task) == "local" {
		return nil, fmt.Errorf("connection: local does not support detached async tasks")
	}
	if extension.ValidID(task.Type) {
		return nil, fmt.Errorf("external plugin %s does not support async", task.Type)
	}
	if tr.checkMode {
		result := &plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] async task skipped"}
		if task.Register != "" {
			vs.Set(task.Register, resultVariables(*result))
		}
		return result, nil
	}
	if client == nil || !client.IsAlive() {
		var err error
		client, err = tr.connPool.Acquire(ctx, server, tr.config.Global)
		if err != nil {
			return nil, &hostConnectionError{host: server.IP, err: err}
		}
		defer tr.connPool.Release(client)
	}
	actionCtx := ctx
	if timeout := tr.configuredTaskTimeout(task); timeout > 0 {
		var cancel context.CancelFunc
		actionCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	register := task.Register
	if register == "" {
		register = "async_result"
	}
	var finishCapture = vs.CaptureWrites()
	err := tr.executeAsyncTaskContext(actionCtx, client, server, task, vs)
	writes := finishCapture()
	result := &plugin.Result{Status: plugin.StatusChanged, Msg: "async task executed"}
	result.Data, _ = writes[register].(map[string]any)
	if err != nil {
		result.Status = plugin.StatusFailed
		result.Msg = tr.logger.Redact(err.Error())
		if task.IgnoreErrors && ctx.Err() == nil && actionCtx.Err() == nil {
			tr.logger.Warnf("  [warn] %s: %s (ignored)", task.Type, err.Error())
			return result, nil
		}
		return result, fmt.Errorf("task %q: %w", task.Name, err)
	}
	return result, nil
}

// executeAsyncTaskContext launches a detached shell worker and tracks it by job ID.
func (tr *TaskRunner) executeAsyncTaskContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) error {
	// Generate unique job ID
	jid := fmt.Sprintf("fleetkite_async_%d", time.Now().UnixNano())

	variables, _ := vs.ActionVariables(tr.needsHostVars(task), false)
	renderedArgs := tr.applyBecomeLogic(task, variables)
	tr.logger.AddSecrets(tr.policy.SensitiveValues(renderedArgs)...)
	tr.logger.AddSecrets(tr.policy.SensitiveValues(variables)...)

	// Get the command from args (for shell plugin it's "command", for others it varies)
	command, ok := renderedArgs["command"].(string)
	if !ok || command == "" {
		return fmt.Errorf("task '%s': async task requires 'command' argument", task.Name)
	}

	jobDir := "/tmp/" + jid
	owner := rand.Text()
	quotedDir := util.ShellEscape(jobDir)
	ownsJob := fmt.Sprintf(`test "$(cat %s 2>/dev/null)" = %s`, util.ShellEscape(jobDir+"/owner"), owner)
	// GNU timeout starts a process group for the command. Its monitor is a
	// member of that group, so signaling group 0 cannot target a recycled ID.
	// SIGKILL stops the whole group, even if the command ignores SIGTERM.
	// Closing the pipe wakes the monitor immediately on normal completion.
	supervise := `
command=$1
cleanup=$2
exec 8> >(
	while :; do
		IFS= read -r -t 0.05
		if test "$?" -le 128; then exit 0; fi
		if test -f "$cleanup"; then kill -KILL 0; fi
	done
)
monitor=$!
bash -c "$command" 8>&-
rc=$?
exec 8>&-
wait "$monitor"
exit "$rc"
`
	// The worker holds the lock before publishing its own PID. The launch shell's
	// $! can name the intermediate setsid process, so it is never used as identity.
	script := fmt.Sprintf(`
workdir=$PWD
cd -- %s || exit 1
exec 9>lock || exit 1
flock -n 9 || exit 1
printf '%%s %%s\n' %s "$$" > identity.tmp && mv -- identity.tmp identity || exit 1
if test -f cleanup; then
	rc=125
else
	(cd -- "$workdir" && exec timeout --signal=TERM --kill-after=2s %ds bash -c %s bash %s %s) 9>&-
	rc=$?
fi
printf '%%s\n' "$rc" > rc.tmp && mv -- rc.tmp rc || exit 1
if test -f cleanup; then rm -rf -- %s; fi
`, quotedDir, owner, task.Async, util.ShellEscape(supervise), util.ShellEscape(command), util.ShellEscape(jobDir+"/cleanup"), quotedDir)
	asyncCmd := fmt.Sprintf(`umask 077
mkdir -m 700 %[1]s || exit 1
(cd -- %[1]s &&
printf '%%s\n' %[2]s > owner.tmp && mv -- owner.tmp owner) || exit 1
nohup setsid bash -c %[3]s > %[1]s/stdout 2>&1 < /dev/null &
attempt=0
while test "$attempt" -lt 50; do
	if test -f %[1]s/identity; then cat %[1]s/identity; exit $?; fi
	attempt=$((attempt + 1))
	sleep 0.02
done
exit 1
`, quotedDir, owner, util.ShellEscape(script))

	tr.logger.Debugf("  Task '%s': launching async task (jid=%s)", task.Name, jid)

	pidOutput, launchErr := tr.runSSHCommand(ctx, sshClient, asyncCmd)
	pid := asyncIdentity(string(pidOutput), owner)
	if launchErr != nil || pid == "" {
		if launchErr == nil {
			launchErr = errors.New("invalid async launch reply")
		}
		var observation string
		pid, observation = tr.recoverAsyncLaunch(sshClient, server, quotedDir, ownsJob, owner)
		if pid == "" {
			var cleanupErr error
			if task.Poll > 0 || ctx.Err() != nil {
				cleanupErr = tr.cleanupAsyncJob(sshClient, server, quotedDir, ownsJob)
			}
			return fmt.Errorf("async launch unconfirmed (jid=%s, %s): %w", jid, observation, errors.Join(launchErr, ctx.Err(), cleanupErr))
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("async launch canceled (jid=%s): %w", jid, errors.Join(err, tr.cleanupAsyncJob(sshClient, server, quotedDir, ownsJob)))
	}
	tr.logger.Debugf("  Task '%s': async task started with PID %s (jid=%s)", task.Name, pid, jid)

	// Build the async result
	asyncResult := map[string]interface{}{
		"fleetkite_job_id": jid,
		"pid":              pid,
		"started":          true,
		"output_file":      fmt.Sprintf("/tmp/%s/stdout", jid),
		"async":            task.Async,
		"poll":             task.Poll,
	}

	// Store the async result
	if task.Register != "" {
		vs.Set(task.Register, asyncResult)
	} else {
		vs.Set("async_result", asyncResult)
	}

	// If poll > 0, we need to wait for the task to complete
	if task.Poll > 0 {
		tr.logger.Debugf("  Task '%s': polling async task every %d seconds (timeout=%d)", task.Name, task.Poll, task.Async)
		err := tr.pollAsyncResultContext(ctx, sshClient, server, jid, pid, task.Async, task.Poll, vs, task.Register)
		cleanupErr := tr.cleanupAsyncJob(sshClient, server, quotedDir, ownsJob)
		if err := errors.Join(err, cleanupErr); err != nil {
			return fmt.Errorf("task '%s': async task failed (jid=%s): %w", task.Name, jid, err)
		}

	}

	return nil
}

// asyncIdentity accepts only the worker's atomically published job token and PID.
func asyncIdentity(output, owner string) string {
	fields := strings.Fields(output)
	if len(fields) == 2 && fields[0] == owner {
		if pid, err := strconv.Atoi(fields[1]); err == nil && pid > 0 {
			return fields[1]
		}
	}
	return ""
}

func (tr *TaskRunner) recoverAsyncLaunch(client *util.SSHClient, server config.Server, dir, ownsJob, owner string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	probe := fmt.Sprintf(`# async launch probe
if ! test -d %[1]s; then echo 'directory absent'; exit; fi
if ! %[2]s; then echo 'ownership unconfirmed'; exit; fi
cd -- %[1]s || exit 1
if ! test -f identity; then echo 'worker not published'; exit; fi
if ! test -f rc; then
	flock -n -E 75 lock true
	case $? in
		75) ;;
		0) if ! test -f rc; then echo 'worker exited without status'; exit; fi ;;
		*) exit 1 ;;
	esac
fi
cat identity
`, dir, ownsJob)
	observation := "remote state unavailable"
	for ctx.Err() == nil {
		output, err := tr.runAsyncRecoveryCommand(ctx, client, server, probe)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				observation = "remote state unavailable"
			}
		case asyncIdentity(string(output), owner) != "":
			return asyncIdentity(string(output), owner), ""
		default:
			switch state := strings.TrimSpace(string(output)); state {
			case "directory absent", "ownership unconfirmed", "worker not published", "worker exited without status":
				observation = state
			default:
				observation = "invalid remote job identity"
			}
		}
		if waitContext(ctx, 100*time.Millisecond) != nil {
			break
		}
	}
	return "", observation
}

func (tr *TaskRunner) cleanupAsyncJob(client *util.SSHClient, server config.Server, dir, ownsJob string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Publish cleanup before checking rc. Either this command sees completion,
	// or the worker sees the marker after publishing rc. Only the in-group
	// supervisor can signal the live command group.
	cmd := fmt.Sprintf(`# async cleanup
if %[2]s; then
	if test -f %[1]s/rc; then rm -rf -- %[1]s; exit $?; fi
	if ! touch -- %[1]s/cleanup; then test ! -d %[1]s; exit $?; fi
	if test -f %[1]s/rc; then rm -rf -- %[1]s; fi
fi
`, dir, ownsJob)
	if _, err := tr.runAsyncRecoveryCommand(ctx, client, server, cmd); err != nil {
		return fmt.Errorf("async cleanup could not be confirmed: %w", err)
	}
	return nil
}

func (tr *TaskRunner) runAsyncRecoveryCommand(ctx context.Context, client *util.SSHClient, server config.Server, command string) ([]byte, error) {
	if client.IsAlive() {
		if output, err := tr.runSSHCommand(ctx, client, command); err == nil {
			return output, nil
		}
	}
	global := tr.config.Global
	sshConfig := global.SSHConfig(global.EffectiveServer(server))
	sshConfig.Timeout = tr.timeout
	reconnected, err := util.NewSSHClientWithContext(ctx, sshConfig)
	if err != nil {
		return nil, err
	}
	defer reconnected.Close()
	return tr.runSSHCommand(ctx, reconnected, command)
}

// pollAsyncResultContext checks once more at the deadline before reporting a timeout.
func (tr *TaskRunner) pollAsyncResultContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, jid, pid string, timeoutSec, pollSec int, vs *plugin.VariableStore, registerName string) error {
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	interval := time.Duration(pollSec) * time.Second
	checkCmd := fmt.Sprintf("test -f %s && echo done || echo running", util.ShellEscape("/tmp/"+jid+"/rc"))

	for {
		finalCheck := !time.Now().Before(deadline)
		output, err := tr.runAsyncRecoveryCommand(ctx, sshClient, server, checkCmd)
		if err != nil {
			return err
		}

		switch strings.TrimSpace(string(output)) {
		case "done":
			tr.logger.Debugf("  Async poll: process %s completed", pid)
			return tr.collectAsyncOutputContext(ctx, sshClient, server, jid, vs, registerName)
		case "running":
			if finalCheck {
				return fmt.Errorf("async task timed out after %d seconds", timeoutSec)
			}
		default:
			return fmt.Errorf("invalid async poll response")
		}

		tr.logger.Debugf("  Async poll: process %s still running...", pid)
		if err := waitContext(ctx, min(time.Until(deadline), interval)); err != nil {
			return err
		}
	}
}

// collectAsyncOutput collects the output of a completed async task
func (tr *TaskRunner) collectAsyncOutputContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, jid string, vs *plugin.VariableStore, registerName string) error {
	jobDir := "/tmp/" + jid
	code, err := tr.runAsyncRecoveryCommand(ctx, sshClient, server, "cat "+util.ShellEscape(jobDir+"/rc"))
	if err != nil {
		return err
	}
	rc, err := strconv.Atoi(strings.TrimSpace(string(code)))
	if err != nil {
		return fmt.Errorf("invalid async exit status")
	}
	output, err := tr.runAsyncRecoveryCommand(ctx, sshClient, server, "cat "+util.ShellEscape(jobDir+"/stdout"))
	if err != nil {
		return err
	}

	// Build the completed result
	completedResult := map[string]interface{}{
		"fleetkite_job_id": jid,
		"finished":         true,
		"rc":               rc,
		"stdout":           strings.TrimSpace(string(output)),
	}

	// Update the registered variable
	if registerName == "" {
		registerName = "async_result"
	}
	if existingResult, ok := vs.Get(registerName).(map[string]interface{}); ok {
		for k, v := range existingResult {
			if _, exists := completedResult[k]; !exists {
				completedResult[k] = v
			}
		}
	}
	vs.Set(registerName, completedResult)

	tr.logger.Debugf("  Async: collected output for jid=%s", jid)
	if rc != 0 {
		return fmt.Errorf("async command exited with status %d", rc)
	}
	return nil
}

func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (tr *TaskRunner) runSSHCommand(ctx context.Context, client *util.SSHClient, command string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, tr.timeout)
	defer cancel()
	conn, release := taskSSHConnection(ctx, client)
	defer release()
	session, err := conn.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return plugin.CombinedOutputContext(ctx, session, command)
}
