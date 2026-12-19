package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestPluginInvocationLeaseLifetime(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	tr := NewTaskRunner(&config.Config{Global: global}, time.Second, logger.NewDiscardLogger(), 1, nil)
	tr.connPool = NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
	defer tr.connPool.CloseAll()
	ctx := context.WithValue(t.Context(), managedTransportKey{}, true)
	call := pluginInvocation{server: server, timeout: time.Second}
	var previous context.Context
	for i := range 3 {
		out := tr.invokePlugin(ctx, call, func(taskCtx context.Context, conn plugin.ServerConnection) actionExecution {
			if previous == taskCtx || taskCtx.Err() != nil || !conn.IsAlive() {
				t.Fatalf("attempt %d inherited a stale scope", i)
			}
			if _, ok := taskCtx.Deadline(); !ok || taskCtx.Value(plugin.ContextKeySSHUser) != server.User {
				t.Fatal("missing invocation metadata")
			}
			previous = taskCtx
			if _, err := conn.NewSession(); err != nil {
				t.Fatal(err)
			} // cleanup owns the session
			if i == 1 {
				return actionExecution{taskError: errors.New("script failed")}
			}
			return actionExecution{result: plugin.Result{Status: plugin.StatusOk}}
		})
		if out.engineError != nil || (out.taskError != nil) != (i == 1) || !errors.Is(previous.Err(), context.Canceled) {
			t.Fatalf("attempt %d: %+v", i, out)
		}
	}
	if uses := tr.connPool.GetStats()["total_uses"]; uses != int64(3) {
		t.Fatalf("healthy transport not reused: %v", uses)
	}
	client, err := tr.connPool.Acquire(ctx, server, global)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.connPool.Release(client)
	call.client = client
	out := tr.invokePlugin(ctx, call, func(context.Context, plugin.ServerConnection) actionExecution { return actionExecution{} })
	if out.engineError != nil || !client.IsAlive() {
		t.Fatalf("borrowed transport was closed: %v", out.engineError)
	}
	if extra, err := tr.connPool.Acquire(ctx, server, global); err == nil {
		tr.connPool.Release(extra)
		t.Fatal("play lease returned by attempt")
	}
}

func TestPluginInvocationCancellationIsTerminal(t *testing.T) {
	tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	call := pluginInvocation{local: &plugin.LocalConnection{Directory: t.TempDir()}, timeout: time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	run := func(ctx context.Context, conn plugin.ServerConnection) actionExecution {
		calls++
		if local, ok := plugin.LocalFromContext(ctx); !ok || local != conn {
			t.Fatal("missing local scope")
		}
		cancel()
		return actionExecution{result: plugin.Result{Status: plugin.StatusChanged}}
	}
	for range 2 {
		out := tr.invokePlugin(ctx, call, run)
		if !errors.Is(out.engineError, context.Canceled) || out.result.Status != "" {
			t.Fatalf("late success escaped cancellation: %+v", out)
		}
	}
	if calls != 1 {
		t.Fatalf("pre-canceled attempt executed: %d", calls)
	}
	out := tr.extensionResult("demo/probe", extension.APIVersion15, &extensionHost{writes: plugin.WriteOutcome{Applied: true}, changed: true}, extension.Output{}, context.Canceled)
	if !errors.Is(out.engineError, context.Canceled) || !strings.Contains(out.engineError.Error(), "changes were applied") || out.result.Status != plugin.StatusFailed {
		t.Fatalf("lost applied-state warning: %+v", out)
	}
}

type invocationMode struct{ calls int }

func (m *invocationMode) MarshalJSON() ([]byte, error) {
	m.calls++
	if m.calls > 1 {
		return []byte(`"fail"`), nil
	}
	return []byte(`"ok"`), nil
}

// Use the real store, resolver, SSH transport and Goja runtime. Each call must
// validate before borrowing a lease and start with fresh guest state.
func TestExtensionInvocationLifecycle(t *testing.T) {
	dir := t.TempDir()
	const manifest = `apiVersion: fleetkite.io/v1
kind: Plugin
id: demo/probe
version: 1.0.0
title: Probe
description: Test invocation
runtime: {type: goja, entry: index.js}
permissions: []
argsSchema: {type: object, additionalProperties: false, properties: {mode: {type: string}}}
examples: [{name: Example, args: {}}]
`
	const script = `let count = 0;
module.exports = (h, a) => {
	if (a.mode === "spin") while (true) {}
	if (a.mode === "fail") throw new Error("fixture");
	return {message: String(++count)};
};`
	for name, data := range map[string]string{"manifest.yaml": manifest, "index.js": script} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store := extension.Store(t.TempDir())
	bundle, err := store.Install(extension.Directory(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}
	server, global, _ := reviewSSH(t, false)
	tr := NewTaskRunner(&config.Config{Global: global}, time.Second, logger.NewDiscardLogger(), 1, nil)
	tr.extensions = store.NewResolver(extension.ProjectLock{Version: 1, Plugins: map[string]extension.Pin{"demo/probe": {Version: bundle.Manifest.Version, Digest: bundle.Digest}}}, true)
	tr.connPool = NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
	defer tr.connPool.CloseAll()
	ctx := context.WithValue(t.Context(), managedTransportKey{}, true)
	vs := plugin.NewVariableStore()
	handlers := map[string]bool{}
	task := config.Task{Type: "demo/probe", Register: "probe", FailedWhen: "false", IgnoreErrors: true, ChangedWhen: "true", Notify: []string{"reload"}}
	run := func(mode any) (*plugin.Result, error) {
		task.Args = map[string]any{"mode": mode}
		return tr.executeTaskContext(ctx, nil, server, task, vs, handlers)
	}
	task.Until, task.Retries, task.Delay = "false", 3, 1
	tr.monitor.start(&taskOutcomeAccumulator{}, tr.connPool)
	for _, mode := range []any{123, "{{ missing }}"} {
		_, err := run(mode)
		var invalid *argumentError
		if !errors.As(err, &invalid) || !strings.Contains(err.Error(), "invalid demo/probe arguments") {
			t.Fatalf("invalid input reached invocation: %v", err)
		}
	}
	tr.monitor.finish()
	if m := tr.Metrics(); m.Attempts != 2 || m.Retries != 0 || m.Pool.Dials != 0 {
		t.Fatalf("invalid input retried or dialed: %+v", m)
	}
	task.Until, task.Retries, task.Delay = "", 0, 0
	task.Timeout = "40ms"
	_, err = run("spin")
	_, registered := vs.GetAll()["probe"]
	if !errors.Is(err, context.DeadlineExceeded) || handlers["reload"] || registered {
		t.Fatalf("timeout committed state: %v, %v", err, handlers)
	}
	task.Timeout = "1s"
	if result, err := run("fail"); err != nil || result.Status != plugin.StatusChanged || !handlers["reload"] {
		t.Fatalf("business failure override: %+v %v", result, err)
	}
	mode := &invocationMode{}
	if result, err := run(mode); err != nil || mode.calls != 1 || result.Msg != "1" {
		t.Fatalf("preflight encoded mode %d times: %+v %v", mode.calls, result, err)
	}
	for range 2 {
		result, err := run("ok")
		if err != nil || result.Msg != "1" || vs.Get("probe.msg") != "1" {
			t.Fatalf("guest state: %+v %v", result, err)
		}
	}
}
