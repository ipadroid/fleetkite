package executor

import (
	"context"
	"strings"
	"testing"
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
