package executor

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSSHLeaseCancellationIsolation(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 2})
	defer pool.CloseAll()
	first, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, release := taskSSHConnection(ctx, first)
	cancel()
	release()
	pool.Release(first)
	session, err := second.NewSession()
	if err != nil {
		t.Fatalf("sibling lease lost its transport: %v", err)
	}
	defer session.Close()
	if out, err := session.Output("fixture"); err != nil || string(out) != "done" {
		t.Fatalf("sibling command: %q, %v", out, err)
	}
	pool.Release(second)
	idle, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Release(idle)
	if idle != second {
		t.Fatal("healthy idle transport was not reused")
	}
}

func TestSSHLeaseCapacityAndClose(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
	defer pool.CloseAll()
	first, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Acquire(t.Context(), server, global); err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("expected exclusive lease to count toward capacity, got %v", err)
	}
	pool.Release(first)
	pool.CloseAll()
	server.Port = 0
	if _, err := pool.Acquire(t.Context(), server, global); err == nil || !strings.Contains(err.Error(), "pool closed") {
		t.Fatalf("closed pool should reject before dial: %v", err)
	}
}

func TestSSHLeaseDialCapacityAndShutdown(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
	defer pool.CloseAll()
	entered := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	blocked := server
	blocked.SSHDialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan error, 1)
	go func() { _, err := pool.Acquire(ctx, blocked, global); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("dial not started: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("dial not started")
	}
	if n := pool.GetStats()["dialing_connections"]; n != 1 {
		t.Fatalf("in-flight dials = %v", n)
	}
	if _, err := pool.Acquire(t.Context(), server, global); err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Errorf("dial did not reserve capacity: %v", err)
	}
	pool.CloseAll()
	select {
	case err := <-done:
		if err == nil {
			t.Error("dial succeeded after close")
		}
	case <-time.After(time.Second):
		t.Fatal("pool shutdown did not interrupt dial")
	}
}

func TestSSHLeaseFailedDialReturnsSlot(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
	defer pool.CloseAll()
	broken := server
	broken.SSHDialContext = func(context.Context, string, string) (net.Conn, error) { return nil, net.ErrClosed }
	if _, err := pool.Acquire(t.Context(), broken, global); err == nil {
		t.Fatal("expected dial failure")
	}
	if n := pool.GetStats()["dialing_connections"]; n != 0 {
		t.Fatalf("failed dial retained capacity: %v", n)
	}
	client, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	pool.Release(client)
}

func TestSSHLeaseSameAssetChangedEndpoint(t *testing.T) {
	first, global, _ := reviewSSH(t, false)
	second, _, _ := reviewSSH(t, false)
	first.AssetID, second.AssetID = 42, 42
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
	defer pool.CloseAll()
	previous, err := pool.Acquire(t.Context(), first, global)
	if err != nil {
		t.Fatal(err)
	}
	pool.Release(previous)
	current, err := pool.Acquire(t.Context(), second, global)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Release(current)
	if current == previous {
		t.Fatal("reused the old endpoint after an asset changed port")
	}
}
