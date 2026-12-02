package util

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

type forwardTestTransport struct{ net.Dialer }

func (forwardTestTransport) Listen(string, string) (net.Listener, error) {
	return nil, errors.New("forwarding request denied")
}

func TestSSHForwardsReconnectAndRelease(t *testing.T) {
	manager := NewSSHForwards()
	t.Cleanup(manager.Close)
	port := func() int {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		return port
	}
	save := func(rule SSHForwardRule) string {
		t.Helper()
		if err := manager.Save(rule); err != nil {
			t.Fatal(err)
		}
		for _, item := range manager.Snapshot() {
			if item.Name == rule.Name {
				return item.ID
			}
		}
		t.Fatal("rule not saved")
		return ""
	}
	waitStatus := func(id, status string) SSHForwardStatus {
		t.Helper()
		var found SSHForwardStatus
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, item := range manager.Snapshot() {
				if item.ID == id {
					found = item
					if item.Status == status {
						return item
					}
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("wanted %s, got %+v", status, found)
		return found
	}
	released := func(port int, expected bool) {
		t.Helper()
		address := (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()
		listener, err := net.Listen("tcp", address)
		if listener != nil {
			_ = listener.Close()
		}
		if got := err == nil; got != expected {
			t.Fatalf("port released = %t, want %t", got, expected)
		}
	}

	bind := port()
	local := save(SSHForwardRule{Name: "automatic", Mode: "local", BindPort: bind, TargetHost: "localhost",
		TargetPort: 8080, AutoStart: true, CloseWithSession: true})
	detach := manager.Attach(t.Context(), &forwardTestTransport{})
	waitStatus(local, "running")
	released(bind, false)

	kept := port()
	dynamic := save(SSHForwardRule{Name: "reserved", Mode: "dynamic", BindPort: kept})
	if err := manager.Action(dynamic, "start"); err != nil {
		t.Fatal(err)
	}
	waitStatus(dynamic, "running")

	conflict := save(SSHForwardRule{Name: "conflict", Mode: "dynamic", BindPort: kept})
	if err := manager.Action(conflict, "start"); err != nil {
		t.Fatal(err)
	}
	if message := waitStatus(conflict, "error").LastError; !strings.Contains(message, "address already in use") {
		t.Fatalf("unexpected bind error: %s", message)
	}

	remote := save(SSHForwardRule{Name: "denied", Mode: "remote", BindPort: 8080, TargetHost: "localhost", TargetPort: 8080})
	if err := manager.Action(remote, "start"); err != nil {
		t.Fatal(err)
	}
	if message := waitStatus(remote, "error").LastError; !strings.Contains(message, "AllowTcpForwarding") {
		t.Fatalf("unexpected remote error: %s", message)
	}

	detach()
	waitStatus(local, "stopped")
	waitStatus(dynamic, "starting")
	released(bind, true)
	released(kept, false)
	defer manager.Attach(context.Background(), &forwardTestTransport{})()
	waitStatus(local, "running")
	waitStatus(dynamic, "running")
	manager.Close()
	released(bind, true)
	released(kept, true)
}

type socksTestStream struct {
	*bytes.Reader
	output *bytes.Buffer
}

func (s socksTestStream) Write(data []byte) (int, error) { return s.output.Write(data) }

func TestSSHForwardSOCKSAddresses(t *testing.T) {
	for _, test := range []struct {
		host    []byte
		address string
	}{
		{[]byte{1, 127, 0, 0, 1}, "127.0.0.1:5432"},
		{append([]byte{3, 9}, []byte("localhost")...), "localhost:5432"},
		{append([]byte{4}, net.ParseIP("::1")...), "[::1]:5432"},
	} {
		data := append(append([]byte{5, 1, 0, 5, 1, 0}, test.host...), 21, 56)
		var output bytes.Buffer
		address, err := sshSOCKSTarget(socksTestStream{bytes.NewReader(data), &output})
		if err != nil || address != test.address || !bytes.Equal(output.Bytes(), []byte{5, 0}) {
			t.Fatalf("address = %s, response = %v, error = %v", address, &output, err)
		}
	}
	var output bytes.Buffer
	if _, err := sshSOCKSTarget(socksTestStream{bytes.NewReader([]byte{5, 1, 2}), &output}); err == nil ||
		!bytes.Equal(output.Bytes(), []byte{5, 255}) {
		t.Fatalf("unsupported authentication response = %v (%v)", &output, err)
	}
}
