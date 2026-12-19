package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	return runRemoteSession(ctx, conn, command, nil, writes)
}

// A streamed body goes only to stdin. Discard command output so that an
// error cannot echo sensitive file contents into diagnostics.
func runRemoteInput(ctx context.Context, conn plugin.ServerConnection, command, body string, writes *plugin.WriteOutcome) error {
	_, err := runRemoteSession(ctx, conn, command, strings.NewReader(body), writes)
	return err
}

func runRemoteSession(ctx context.Context, conn plugin.ServerConnection, command string, input io.Reader, writes *plugin.WriteOutcome) (string, error) {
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
	// A remote command may already be running if the exec reply is lost.
	var output []byte
	if input != nil {
		session.Stdin = input
		err = session.Run(command)
	} else {
		output, err = session.CombinedOutput(command)
	}
	if writes != nil {
		writes.Merge(plugin.WriteOutcome{Applied: err == nil, Unconfirmed: err != nil})
	}
	return string(output), err
}

// A negative file test exits with 1. Any output or other error makes the
// result ambiguous and must stop the attempt before modifying the path.
func probeRemotePath(ctx context.Context, conn plugin.ServerConnection, test, escaped string) (bool, error) {
	out, err := runRemoteCommand(ctx, conn, "[ "+test+" "+escaped+" ]", nil)
	if err != nil && !hasRemoteExitStatus(err, 1) {
		return false, fmt.Errorf("file probe failed: %w", err)
	}
	if out != "" {
		return false, fmt.Errorf("unexpected file probe output")
	}
	return err == nil, nil
}

func queryRemote(conn plugin.ServerConnection, command string) (string, error) {
	output, err := runRemote(conn, command)
	return strings.TrimSpace(output), err
}

func hasRemoteExitStatus(err error, status int) bool {
	var exitErr *ssh.ExitError
	return errors.As(err, &exitErr) && exitErr.Signal() == "" && exitErr.ExitStatus() == status
}

func applyRemoteChangeWithOutcome(ctx context.Context, conn plugin.ServerConnection, operation, command, message string) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	output, err := runRemoteCommand(ctx, conn, command, &writes)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("%s command failed: %w, output: %s", operation, err, output)
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: message}, writes, nil
}
