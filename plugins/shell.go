package plugins

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type ShellPlugin struct{}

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
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] unsafe operation skipped"}, nil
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
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("su password authentication requires an SSH session")
		}
		if len(expectPairs) != 0 {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("expect_pairs requires an SSH session")
		}
		out, err := local.CommandOutput(ctx, command)
		return shellOutput(out, err)
	}

	// Create session
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	if passwordSu {
		if len(expectPairs) != 0 {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("expect_pairs cannot be used with su password authentication")
		}
		out, err := runPasswordSu(session, command, become)
		return shellOutput(out, err)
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
		return shellOutput(out, err)
	}

	// Use interactive executor for expect logic
	exec, err := plugin.NewInteractiveCommandExecutor(session, timeout)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create executor: %w", err)
	}
	defer exec.Close()

	stdout, err := exec.Execute(command, expectPairs, endPrompt)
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
		}, err
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    "Interactive command successful",
		Data: map[string]interface{}{
			"stdout":       stdout,
			"stdout_lines": splitLines(stdout),
			"rc":           rc,
		},
	}, nil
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
