package util

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestSSHDialStage(t *testing.T) {
	dns := &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "test.invalid"}}
	if stage := sshDialStage(dns, false); stage != "dns" {
		t.Fatal(stage)
	}
	if stage := sshDialStage(errors.New("refused"), false); stage != "network" {
		t.Fatal(stage)
	}
	refused := errors.New("proxy refused the request")
	_, err := NewSSHClientWithContext(context.Background(), SSHConfig{Password: "fixture", DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, refused }})
	if SSHErrorStage(err) != "proxy" || !errors.Is(err, refused) {
		t.Fatal(err)
	}
}
