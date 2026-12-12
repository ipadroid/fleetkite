package plugins

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

// runRemote owns one non-interactive session. Keep raw output and exit errors
// intact. Callers decide whether output can safely appear in diagnostics.
func runRemote(conn plugin.ServerConnection, command string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()
	output, err := session.CombinedOutput(command)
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
	output, err := runRemote(conn, command)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("%s command failed: %w, output: %s", operation, err, output)
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: message}, nil
}
