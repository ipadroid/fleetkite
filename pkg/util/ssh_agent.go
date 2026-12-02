package util

import (
	"context"
	"errors"
	"net"
	"os"
)

func dialSSHAgent(ctx context.Context) (net.Conn, error) {
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket == "" {
		return nil, errors.New("use_ssh_agent requires SSH_AUTH_SOCK")
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
