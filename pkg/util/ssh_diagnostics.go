package util

import (
	"errors"
	"net"
	"strings"
)

type sshStageError struct {
	stage string
	err   error
}

func (e *sshStageError) Error() string { return e.err.Error() }
func (e *sshStageError) Unwrap() error { return e.err }

// SSHErrorStage identifies the point of failure without changing the original error text.
func SSHErrorStage(err error) string {
	var stage *sshStageError
	if errors.As(err, &stage) {
		return stage.stage
	}
	return ""
}

func sshDialStage(err error, proxy bool) string {
	if proxy {
		return "proxy"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	return "network"
}

func sshHandshakeStage(err error) string {
	if stage := SSHErrorStage(err); stage != "" {
		return stage
	}
	// x/crypto/ssh currently exposes client authentication exhaustion as an error string.
	if strings.Contains(err.Error(), "ssh: unable to authenticate, attempted methods") {
		return "authentication"
	}
	return "handshake"
}
