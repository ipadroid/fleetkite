package plugins

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

// runRemote owns one non-interactive session. Keep raw output and exit errors
// intact. Callers decide whether output can safely appear in diagnostics.
func runRemote(conn plugin.ServerConnection, command string) (string, error) {
	return runRemoteCommand(context.Background(), conn, command, nil)
}

// Only pass writes for mutations. A failed SSH command can have already
// changed the target, even if the remote process reported a nonzero exit.
func runRemoteCommand(ctx context.Context, conn plugin.ServerConnection, command string, writes *plugin.WriteOutcome) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	session, err := conn.NewSession()
	if err != nil {
		return "", fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	output, err := session.CombinedOutput(command)
	if writes != nil {
		writes.Merge(plugin.WriteOutcome{Applied: err == nil, Unconfirmed: err != nil})
	}
	return string(output), err
}

func queryRemote(conn plugin.ServerConnection, command string) (string, error) {
	output, err := runRemote(conn, command)
	return strings.TrimSpace(output), err
}

func hasRemoteExitStatus(err error, status int) bool {
	var exitErr *ssh.ExitError
	return errors.As(err, &exitErr) && exitErr.Signal() == "" && exitErr.ExitStatus() == status
}

func applyRemoteChange(conn plugin.ServerConnection, operation, command, message string) (plugin.Result, error) {
	r, _, err := applyRemoteChangeWithOutcome(context.Background(), conn, operation, command, message)
	return r, err
}

func applyRemoteChangeWithOutcome(ctx context.Context, conn plugin.ServerConnection, operation, command, message string) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	output, err := runRemoteCommand(ctx, conn, command, &writes)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("%s command failed: %w, output: %s", operation, err, output)
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: message}, writes, nil
}
