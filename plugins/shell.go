package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type ShellPlugin struct{}

var _ plugin.WriteAwarePlugin = (*ShellPlugin)(nil)

// splitLines splits stdout into lines, removing empty trailing lines
func splitLines(stdout string) []interface{} {
	lines := strings.Split(stdout, "\n")
	// Remove empty trailing lines
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	result := make([]interface{}, len(lines))
	for i, line := range lines {
		result[i] = line
	}
	return result
}

// getReturnCode extracts return code from error
func getReturnCode(err error) int {
	if err == nil {
		return 0
	}
	var remoteExit interface{ ExitStatus() int }
	if errors.As(err, &remoteExit) {
		return remoteExit.ExitStatus()
	}
	// For local exit errors, try to extract exit code
	if exitErr, ok := err.(interface{ ExitCode() int }); ok {
		return exitErr.ExitCode()
	}
	return 1
}

func init() {
	plugin.Register(&ShellPlugin{})
}

func (p *ShellPlugin) Name() string {
	return "shell"
}

func (p *ShellPlugin) Validate(args map[string]interface{}) error {
	command, err := config.GetStringArg(args, "command", "")
	if err != nil {
		return err
	}
	if command == "" {
		return fmt.Errorf("command is required")
	}
	return nil
}

func (p *ShellPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *ShellPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] unsafe operation skipped"}, writes, nil
	}
	command, _ := config.GetStringArg(args, "command", "")

	expectPairsData, _ := config.GetMapSliceArg(args, "expect_pairs")

	// Parse expect pairs
	var expectPairs []plugin.ExpectPair
	for _, pairData := range expectPairsData {
		prompt, _ := config.GetStringArg(pairData, "prompt", "")
		answer, _ := config.GetStringArg(pairData, "answer", "")
		expectPairs = append(expectPairs, plugin.ExpectPair{
			Prompt: prompt,
			Answer: answer,
		})
	}

	endPrompt, _ := config.GetStringArg(args, "end_prompt", "[#$]\\s*$")

	become := plugin.GetBecomeConfigFromArgs(args)
	passwordSu := become.Enabled && become.Method == "su" && become.Password != ""
	if local, ok := plugin.LocalFromContext(ctx); ok {
		if passwordSu {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("su password authentication requires an SSH session")
		}
		if len(expectPairs) != 0 {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("expect_pairs requires an SSH session")
		}
		if ctx != nil && ctx.Err() != nil {
			res, err := shellOutput(nil, ctx.Err())
			return res, writes, err
		}
		out, err := local.CommandOutput(ctx, command)
		res, err := shellOutput(out, err)
		return res, localWriteOutcome(ctx, err), err
	}

	// Create session
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	if passwordSu {
		if len(expectPairs) != 0 {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("expect_pairs cannot be used with su password authentication")
		}
		out, suWrites, err := runPasswordSuWithWriteOutcome(session, command, become)
		res, err := shellOutput(out, err)
		return res, suWrites, err
	}

	// Extract timeout from context
	var timeout time.Duration = 30 * time.Second
	if t, ok := ctx.Value(plugin.ContextKeyTimeout).(time.Duration); ok {
		timeout = t
	}

	// 7. Decide whether to use interactive executor or direct execution
	if len(expectPairs) == 0 {
		// Use direct execution for better output capture
		out, err := session.CombinedOutput(command)
		res, err := shellOutput(out, err)
		return res, sshWriteOutcome(err), err
	}

	// Use interactive executor for expect logic
	exec, err := plugin.NewInteractiveCommandExecutor(session, timeout)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create executor: %w", err)
	}
	defer exec.Close()

	stdout, err := exec.Execute(command, expectPairs, endPrompt)
	writes = interactiveWriteOutcome(err)
	rc := getReturnCode(err)
	if err != nil {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    fmt.Sprintf("Interactive command exited with status %d", rc),
			Data: map[string]interface{}{
				"stdout":       stdout,
				"stdout_lines": splitLines(stdout),
				"rc":           rc,
			},
		}, writes, err
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    "Interactive command successful",
		Data: map[string]interface{}{
			"stdout":       stdout,
			"stdout_lines": splitLines(stdout),
			"rc":           rc,
		},
	}, writes, nil
}

// sshWriteOutcome 仅在拿到远端明确的退出码（非信号终止）时确认退出，其余异常保守标记为 Unconfirmed。
func sshWriteOutcome(err error) plugin.WriteOutcome {
	if err == nil {
		return plugin.WriteOutcome{}
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) && exitErr.Signal() == "" && exitErr.ExitStatus() >= 0 {
		return plugin.WriteOutcome{}
	}
	return plugin.WriteOutcome{Unconfirmed: true}
}

// localWriteOutcome 区分本地进程启动前失败、正常退出（含非零退出码）与信号/超时/取消等无法确认的结果。
func localWriteOutcome(ctx context.Context, err error) plugin.WriteOutcome {
	if err == nil {
		return plugin.WriteOutcome{}
	}
	if ctx != nil && ctx.Err() != nil {
		return plugin.WriteOutcome{Unconfirmed: true}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ProcessState != nil && exitErr.ProcessState.Exited() && exitErr.ExitCode() >= 0 {
			return plugin.WriteOutcome{}
		}
		return plugin.WriteOutcome{Unconfirmed: true}
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		return plugin.WriteOutcome{}
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return plugin.WriteOutcome{}
	}
	return plugin.WriteOutcome{Unconfirmed: true}
}

// interactiveWriteOutcome 在交互模式启动前失败时返回零值；命令可能发出后因不等待 SSH exit-status，保守标记为 Unconfirmed。
func interactiveWriteOutcome(err error) plugin.WriteOutcome {
	if err != nil && (strings.HasPrefix(err.Error(), "failed to request PTY:") || strings.HasPrefix(err.Error(), "failed to start shell:")) {
		return plugin.WriteOutcome{}
	}
	return plugin.WriteOutcome{Unconfirmed: true}
}

func shellOutput(out []byte, err error) (plugin.Result, error) {
	stdout := string(out)
	rc := getReturnCode(err)

	if err != nil {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    fmt.Sprintf("Command exited with status %d. Output:\n%s", rc, stdout),
			Data: map[string]interface{}{
				"stdout":       stdout,
				"stdout_lines": splitLines(stdout),
				"rc":           rc,
			},
		}, err
	}
	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Command executed successfully. Output:\n%s", stdout),
		Data: map[string]interface{}{
			"stdout":       stdout,
			"stdout_lines": splitLines(stdout),
			"rc":           rc,
		},
	}, nil
}

func (p *ShellPlugin) SupportsLocalMode() bool { return true }
