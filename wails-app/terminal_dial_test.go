package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestTerminalInitialDialRetry(t *testing.T) {
	unreachable := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.EHOSTUNREACH}
	for _, failures := range []int{0, 1, 2, 3} {
		calls := 0
		want := &util.SSHClient{}
		got, endpoint, err := retryTerminalDial(context.Background(), func(context.Context) (*util.SSHClient, string, error) {
			calls++
			if calls <= failures {
				return nil, "host", unreachable
			}
			return want, "host", nil
		}, []time.Duration{0, 0})
		expectedCalls := failures + 1
		if expectedCalls > 3 {
			expectedCalls = 3
		}
		if calls != expectedCalls || endpoint != "host" {
			t.Fatalf("failures=%d calls=%d endpoint=%q", failures, calls, endpoint)
		}
		if failures < 3 && (got != want || err != nil) {
			t.Fatalf("did not recover: %v", err)
		}
		if failures == 3 && !errors.Is(err, syscall.EHOSTUNREACH) {
			t.Fatalf("lost final network error: %v", err)
		}
	}
}

func TestTerminalInitialDialDoesNotRetryOtherErrors(t *testing.T) {
	for _, err := range []error{
		errors.New("ssh: unable to authenticate"), errors.New("host key mismatch"),
		&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED},
		&net.OpError{Op: "dial", Err: syscall.ETIMEDOUT},
		&net.OpError{Op: "read", Err: syscall.EHOSTUNREACH},
		&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", IsNotFound: true}},
	} {
		calls := 0
		_, _, got := retryTerminalDial(context.Background(), func(context.Context) (*util.SSHClient, string, error) { calls++; return nil, "", err }, []time.Duration{0, 0})
		if calls != 1 || got != err {
			t.Fatalf("retried or replaced %v: calls=%d err=%v", err, calls, got)
		}
	}
	if !retryableTerminalDial(&net.OpError{Op: "dial", Err: syscall.ENETUNREACH}) {
		t.Fatal("network route unreachable not eligible")
	}
}

func TestTerminalInitialDialCancellationBeforeRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	_, endpoint, err := retryTerminalDial(ctx, func(context.Context) (*util.SSHClient, string, error) {
		calls++
		cancel()
		return nil, "local", &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}
	}, []time.Duration{0})
	if !errors.Is(err, context.Canceled) || calls != 1 || endpoint != "local" {
		t.Fatalf("calls=%d endpoint=%q err=%v", calls, endpoint, err)
	}
}

func TestTerminalInitialDialCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	done := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		_, _, err := retryTerminalDial(ctx, func(context.Context) (*util.SSHClient, string, error) {
			calls++
			close(started)
			return nil, "", &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}
		}, []time.Duration{time.Hour})
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("cancellation calls=%d err=%v", calls, err)
		}
	case <-time.After(time.Second):
		t.Fatal("retry delay ignored cancellation")
	}
}

func TestTerminalSocketRecoversInitialUnreachable(t *testing.T) {
	port, _, _, _, _, _ := startTestTerminalSSH(t)
	var calls atomic.Int32
	server, err := newTerminalServer(fstest.MapFS{"terminal.html": &fstest.MapFile{Data: []byte("<!doctype html>")}}, func(ctx context.Context, id int64) (*util.SSHClient, string, error) {
		if id != 42 {
			return nil, "", fmt.Errorf("wrong asset %d", id)
		}
		if calls.Add(1) == 1 {
			return nil, "", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.EHOSTUNREACH}
		}
		client, err := util.NewSSHClientWithContext(ctx, util.SSHConfig{Host: "127.0.0.1", Port: port, User: "terminal-user", Password: "test-ssh-password", Timeout: 3 * time.Second})
		return client, "test host", err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.close()
	rawURL, err := server.issue(42, "zh", nil)
	if err != nil {
		t.Fatal(err)
	}
	conn, _, _ := dialTerminalSocket(t, rawURL, 80, 24)
	defer conn.Close()
	if label := waitForTerminalReady(t, conn); label != "test host" {
		t.Fatalf("unexpected endpoint %q", label)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected recovery in same tab, dial count=%d", calls.Load())
	}
}
