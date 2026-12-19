package executor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func retryPlugin(t *testing.T, url string) *extension.PluginResolver {
	t.Helper()
	dir := t.TempDir()
	const manifest = `apiVersion: fleetkite.io/v1.5
kind: Plugin
id: demo/retry-err
version: 1.0.0
title: Retry Error Fixture
description: Produce a real extension.ScriptError for retry contract tests
runtime: {type: goja, entry: index.js}
permissions: [http.request]
argsSchema: {type: object, additionalProperties: false, properties: {msg: {type: string}}}
examples: [{name: Example, args: {}}]
`
	const script = `module.exports = (h, a) => {
	if (!a.msg) h.http.request("notify", {test: true});
 throw new Error(a.msg || "post succeeded but plugin failed");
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
	if err := store.ApproveWithScopes(bundle, extension.ApprovalScopes{HTTPEndpoints: map[string]extension.HTTPEndpoint{"notify": {Method: "POST", URL: url}}}); err != nil {
		t.Fatal(err)
	}
	return store.NewResolver(extension.ProjectLock{
		Version: 1,
		Plugins: map[string]extension.Pin{
			"demo/retry-err": {Version: bundle.Manifest.Version, Digest: bundle.Digest},
		},
	}, true)
}

func newExtensionScriptError(t *testing.T, msg string) error {
	t.Helper()
	selected, err := retryPlugin(t, "http://127.0.0.1/unused").Resolve("demo/retry-err")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := selected.Prepare(extension.Invocation{Args: map[string]any{"msg": msg}})
	if err != nil {
		t.Fatal(err)
	}

	_, execErr := prepared.Execute(t.Context(), &extensionHost{})
	var scriptErr *extension.ScriptError
	if !errors.As(execErr, &scriptErr) {
		t.Fatalf("expected *extension.ScriptError, got %T: %v", execErr, execErr)
	}
	return execErr
}

func TestExtensionRetryContract(t *testing.T) {
	scriptErr := newExtensionScriptError(t, "script failed after apply")
	lost := errors.New("worker exited without response")
	deadline := fmt.Errorf("plugin invocation timed out: %w", context.DeadlineExceeded)
	for _, tc := range []struct {
		name      string
		operation extension.OperationStatus
		cause     error
		attempts  int
	}{
		{"applied_then_worker_lost_receipt", extension.OperationApplied, lost, 1},
		{"applied_then_subcontext_deadline", extension.OperationApplied, deadline, 1},
		{"applied_then_script_error", extension.OperationApplied, scriptErr, 1},
		{"no_write_plain_error_retries", extension.OperationUnchanged, lost, 3},
		{"check_mode_would_change_error_retries", extension.OperationWouldChange, lost, 3},
		{"success_until_not_met_retries", extension.OperationUnchanged, nil, 3},
		{"successful_write_with_explicit_polling", extension.OperationApplied, nil, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
				tr.checkMode = tc.operation == extension.OperationWouldChange
				vs := plugin.NewVariableStore()
				task := config.Task{Type: "demo/write", Register: "res", Until: "false", Retries: 3, Delay: 1}
				calls, start := 0, time.Now()
				result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
					calls++
					host := &extensionHost{check: tr.checkMode}
					host.operation("fs.write", tc.operation, "")
					action := tr.extensionResult(task.Type, extension.APIVersion, host, extension.Output{}, tc.cause)
					return tr.evaluateAttempt(task, vs, action, true)
				})
				if calls != tc.attempts || time.Since(start) != time.Duration(tc.attempts-1)*time.Second || err == nil || result == nil || result.Status != plugin.StatusFailed || vs.Get("res.status") != plugin.StatusFailed {
					t.Fatalf("calls=%d elapsed=%s result=%+v err=%v", calls, time.Since(start), result, err)
				}
				var stopped *extensionWriteError
				if errors.As(err, &stopped) != (tc.attempts == 1) || strings.Contains(result.Msg, "changes were applied") != (tc.attempts == 1) {
					t.Fatalf("wrong write disposition: %+v %v", result, err)
				}
				if tc.cause == deadline && !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("lost deadline identity")
				}
				if tc.cause == scriptErr && !strings.Contains(result.Msg, "script failed after apply") {
					t.Fatal("lost script error")
				}
				if tc.cause == nil && !strings.Contains(result.Msg, "until condition not met") {
					t.Fatal("lost exhaustion reason")
				}
			})
		})
	}
}

// Exercise the real Goja bridge, approved host operation and outer retry
// loop. Count POSTs at the receiver, independent of executor bookkeeping.
func TestExtensionPostStopsAfterWriteFailure(t *testing.T) {
	for _, drop := range []bool{true, false} {
		t.Run(fmt.Sprintf("drop_reply=%t", drop), func(t *testing.T) {
			var posts atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("unexpected %s", r.Method)
				}
				posts.Add(1)
				if drop {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(http.StatusAccepted)
			}))
			defer endpoint.Close()
			server, global, _ := reviewSSH(t, false)
			tr := NewTaskRunner(&config.Config{Global: global}, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
			tr.extensions = retryPlugin(t, endpoint.URL)
			tr.connPool = NewSSHConnectionPool(PoolConfig{MaxPoolSize: 1})
			defer tr.connPool.CloseAll()
			vs := plugin.NewVariableStore()
			task := config.Task{Type: "demo/retry-err", Args: map[string]any{}, Register: "res", Until: "false", Retries: 3, Delay: 1, IgnoreErrors: true, FailedWhen: "false"}
			ctx := context.WithValue(t.Context(), managedTransportKey{}, true)
			result, err := tr.executeTaskContext(ctx, nil, server, task, vs, nil)
			warning := "changes were applied"
			if drop {
				warning = "write outcome is unknown"
			}
			var stopped *extensionWriteError
			if !errors.As(err, &stopped) || posts.Load() != 1 || result == nil || !strings.Contains(result.Msg, warning) || vs.Get("res.status") != plugin.StatusFailed || vs.Get("res.msg") != result.Msg {
				t.Fatalf("posts=%d result=%+v err=%v register=%v", posts.Load(), result, err, vs.Get("res"))
			}
		})
	}
}
