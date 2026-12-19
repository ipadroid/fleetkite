package plugin

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/util"
)

var fullContainerID = regexp.MustCompile("^[0-9a-f]{64}$")

func containerCreateCommand(binary, action, name string, args containerArgs) string {
	cmd := fmt.Sprintf("%s %s --name %s", binary, action, util.ShellEscape(name))
	for _, port := range args.ports {
		cmd += " -p " + util.ShellEscape(port)
	}
	for k, v := range args.env {
		cmd += " -e " + util.ShellEscape(k) + "=" + util.ShellEscape(fmt.Sprint(v))
	}
	return cmd + " -- " + util.ShellEscape(args.image)
}

type containerReplacement struct {
	ctx                               context.Context
	journal, token                    string
	conn                              ServerConnection
	binary, name, original, candidate string
	running                           bool
	writes                            WriteOutcome
}

// runMutation 执行会变更宿主机容器状态的命令，并按单次调用并集记录写入证据。
// 仅在 session.Run 实际发起后记录：成功记 Applied，失败或中断记 Unconfirmed。
func (r *containerReplacement) runMutation(cmd string) (string, string, error) {
	out, stderr, attempted, err := runContainerCommandAttempt(r.ctx, r.conn, cmd)
	if attempted {
		if err == nil {
			r.writes.Applied = true
		} else {
			r.writes.Unconfirmed = true
		}
	}
	return out, stderr, err
}

func (r *containerReplacement) command(action string, args ...string) error {
	cmd := r.binary + " " + action + " --"
	for _, arg := range args {
		cmd += " " + util.ShellEscape(arg)
	}
	_, _, err := r.runMutation(cmd)
	return err
}

func (r *containerReplacement) verifyRunning(id string) error {
	cmd := r.binary + " container inspect --format '{{.Name}}:{{.State.Status}}' -- " + util.ShellEscape(id)
	out, _, err := runContainerCommand(r.ctx, r.conn, cmd)
	if err != nil {
		return err
	}
	if strings.TrimPrefix(strings.TrimSpace(out), "/") != r.name+":running" {
		return fmt.Errorf("expected %s running, got %q", r.name, out)
	}
	return nil
}

func (r *containerReplacement) recreate(args containerArgs, previousImage string, wasRunning bool) (Result, error) {
	failed := Result{Status: StatusFailed}
	binary := r.binary
	r.running = false
	// Stopping an auto-remove container destroys the only rollback target.
	// Refuse ambiguous IDs, aliases and transitional states before any mutation.
	cmd := binary + " container inspect --format '{{.Id}}:{{.Name}}:{{.HostConfig.AutoRemove}}:{{.State.Status}}:{{.Config.Image}}' -- " + util.ShellEscape(args.name)
	out, _, err := runContainerCommand(r.ctx, r.conn, cmd)
	if err != nil {
		return failed, fmt.Errorf("inspect before replacement: %w", err)
	}
	snapshot := strings.TrimSpace(out)
	fields := strings.SplitN(snapshot, ":", 5)
	if len(fields) != 5 || !fullContainerID.MatchString(fields[0]) || strings.TrimPrefix(fields[1], "/") != args.name ||
		fields[2] != "false" || fields[4] != previousImage {
		return failed, fmt.Errorf("cannot safely replace container (identity, auto-remove or image changed): %q", out)
	}
	r.original = fields[0]
	switch fields[3] {
	case "running":
		r.running = true
	case "created", "exited", "stopped":
	default:
		return failed, fmt.Errorf("cannot replace container in state %q", fields[3])
	}

	if r.running != wasRunning {
		return failed, fmt.Errorf("container running state changed before replacement")
	}

	// Pull and create while the original is still serving. Never remove by name.
	r.token = rand.Text()
	if err := r.record(false); err != nil {
		return failed, fmt.Errorf("record replacement intent: %w", err)
	}
	token := r.token
	temp := "fk-new-" + token
	backup := "fk-old-" + token
	out, _, err = r.runMutation(containerCreateCommand(binary, "create", temp, args))
	if err != nil {
		return failed, fmt.Errorf("create replacement %s: %w", temp, err)
	}
	r.candidate = strings.TrimSpace(out)
	if !fullContainerID.MatchString(r.candidate) || r.candidate == r.original {
		return failed, fmt.Errorf("invalid replacement ID; inspect %s manually", temp)
	}
	if err := r.record(false); err != nil {
		return failed, errors.Join(fmt.Errorf("record replacement ID: %w", err), r.discard())
	}
	// Image pulls can take minutes. Recheck the name binding before cutover.
	current, _, err := runContainerCommand(r.ctx, r.conn, cmd)
	if err != nil {
		return failed, errors.Join(fmt.Errorf("recheck original: %w", err), r.discard())
	}
	if strings.TrimSpace(current) != snapshot {
		return failed, errors.Join(errors.New("original changed during creation"), r.discard())
	}
	if err := r.command("rename", r.original, backup); err != nil {
		return failed, errors.Join(fmt.Errorf("rename original %s to %s: %w", r.original, backup, err), r.discard())
	}
	if r.running {
		if err := r.command("stop", r.original); err != nil {
			return failed, r.rollback(fmt.Errorf("stop original: %w", err))
		}
	}
	if err := r.command("rename", r.candidate, args.name); err != nil {
		return failed, r.rollback(fmt.Errorf("rename replacement: %w", err))
	}
	if err := r.command("start", r.candidate); err != nil {
		return failed, r.rollback(fmt.Errorf("start replacement: %w", err))
	}
	if err := r.waitHealthy(r.ctx, r.candidate); err != nil {
		return failed, r.rollback(fmt.Errorf("verify replacement: %w", err))
	}
	if err := r.record(true); err != nil {
		return failed, r.rollback(fmt.Errorf("record replacement commit: %w", err))
	}
	// Commit point. Cleanup failure must not take down the working replacement.
	if err := r.command("rm", r.original); err != nil {
		return failed, fmt.Errorf("replacement running; remove backup %s (%s) failed: %w", backup, r.original, err)
	}
	if err := os.Remove(r.journal); err != nil {
		return failed, fmt.Errorf("clear replacement journal: %w", err)
	}
	return Result{Status: StatusChanged, Msg: fmt.Sprintf("container recreated with image %s", args.image)}, nil
}

func (r *containerReplacement) discard() error {
	if err := r.command("rm -f", r.candidate); err != nil {
		return fmt.Errorf("remove replacement %s: %w", r.candidate, err)
	}
	return nil
}

func (r *containerReplacement) rollback(cause error) error {
	cleanup := r.discard()
	if err := r.command("rename", r.original, r.name); err != nil {
		return errors.Join(cause, cleanup, fmt.Errorf("rollback rename %s to %s failed: %w", r.original, r.name, err))
	}
	if r.running {
		if err := r.command("start", r.original); err != nil {
			return errors.Join(cause, cleanup, fmt.Errorf("rollback start %s failed: %w", r.original, err))
		}
		if err := r.verifyRunning(r.original); err != nil {
			return errors.Join(cause, cleanup, fmt.Errorf("rollback verify %s failed: %w", r.original, err))
		}
	}
	if cleanup == nil {
		cleanup = os.Remove(r.journal)
	}
	return errors.Join(fmt.Errorf("%w; original container restored", cause), cleanup)
}
