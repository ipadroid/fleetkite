package executor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestInvalidRenderedArgumentsStopBeforeInvocation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"shell", map[string]any{"command": "echo", "expect_pairs": []any{map[string]any{"prompt": "{{ pattern }}", "answer": "ok"}}}},
		{"shell", map[string]any{"command": "echo", "expect_pairs": []map[string]any{{"prompt": "{{ pattern }}", "answer": "ok"}}}},
		{"shell", map[string]any{"command": "echo", "end_prompt": "{{ pattern }}"}},
		{"debug", map[string]any{"msg": "ok", "verbosity": "{{ missing }}"}},
		{"async_status", map[string]any{"jid": "{{ missing }}"}},
		{"set_fact", map[string]any{"x": 1, "cacheable": "{{ missing }}"}},
		{"http", map[string]any{"url": "https://example.invalid", "timeout": "{{ missing }}"}},
		{"get_url", map[string]any{"url": "https://example.invalid", "dest": "dest", "timeout": "{{ missing }}"}},
		{"user", map[string]any{"name": "alice", "uid": "{{ missing }}"}},
		{"git", map[string]any{"repo": "example", "dest": "dest", "force": "{{ missing }}"}},
		{"template", map[string]any{"src": "missing", "dest": "out", "engine": "{{ missing }}"}},
		{"transfer_file", map[string]any{"local_path": "missing", "remote_path": "dest", "direction": "{{ missing }}"}},
		{"cron", map[string]any{"name": "job", "job": "true", "disabled": "{{ missing }}"}},
		{"lineinfile", map[string]any{"path": "dest", "line": "x", "backup": "{{ missing }}"}},
		{"unarchive", map[string]any{"src": "missing", "dest": "out", "remote_src": "{{ missing }}"}},
		{"docker", map[string]any{"name": "app", "state": "{{ missing }}"}},
		{"podman", map[string]any{"name": "app", "state": "{{ missing }}"}},
		{"service", map[string]any{"name": "demo", "enabled": "{{ missing }}"}},
		{"systemd", map[string]any{"daemon_reload": "{{ missing }}"}},
		{"apt", map[string]any{"name": "demo", "update_cache": "{{ missing }}"}},
		{"yum", map[string]any{"name": "demo", "state": "{{ missing }}"}},
		{"dnf", map[string]any{"name": "demo", "state": "{{ missing }}"}},
		{"http", map[string]any{"url": "{{ missing }}"}},
		{"file", map[string]any{"path": "/tmp/demo", "state": "{{ missing }}"}},
		{"stat", map[string]any{"path": "/tmp/demo", "follow": "{{ missing }}"}},
		{"wait_for", map[string]any{"port": "{{ missing }}"}},
		{"expect", map[string]any{"command": "echo", "responses": map[string]any{}, "timeout": "{{ missing }}"}},
		{"assert", map[string]any{"that": "true", "quiet": "{{ missing }}"}},
		{"expect", map[string]any{"command": "echo", "responses": map[string]any{"{{ pattern }}": "answer"}}},
		{"expect", map[string]any{"command": "echo", "responses": map[string]any{"{{ other }}": "x", "ready": "y"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := plugin.ValidateTask(tc.name, tc.args); err != nil {
				t.Fatalf("static: %v", err)
			}
			synctest.Test(t, func(t *testing.T) {
				tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
				vs := plugin.NewVariableStore()
				vs.Set("previous", "keep")
				vs.Set("pattern", "[missing")
				vs.Set("other", "ready")
				task := config.Task{Type: tc.name, Args: tc.args, Register: "previous", Until: "false", Retries: 3, Delay: 10, IgnoreErrors: true, FailedWhen: "false", ChangedWhen: "true", Notify: []string{"restart"}}
				handlers := map[string]bool{}
				start := time.Now()
				result, err := tr.executeTaskAction(t.Context(), nil, config.Server{}, task, vs, handlers)
				var invalid *argumentError
				if !errors.As(err, &invalid) || result != nil || strings.Contains(err.Error(), "missing") || time.Since(start) != 0 || len(handlers) != 0 || vs.Get("previous") != "keep" {
					t.Fatalf("result=%v err=%v delay=%s handlers=%v register=%v", result, err, time.Since(start), handlers, vs.Get("previous"))
				}
			})
		})
	}
}

// This legacy plugin deliberately does not implement RenderedValidator.
type argumentProbe struct {
	validation   error
	checks, runs int
}

func (*argumentProbe) Name() string { return "probe" }
func (p *argumentProbe) Validate(map[string]any) error {
	p.checks++
	return p.validation
}
func (p *argumentProbe) Execute(context.Context, plugin.ServerConnection, map[string]any) (plugin.Result, error) {
	p.runs++
	if p.runs < 3 {
		return plugin.Result{Status: plugin.StatusFailed}, errors.New("invalid probe arguments: transient")
	}
	return plugin.Result{Status: plugin.StatusOk}, nil
}

func TestArgumentRetryClassification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
		cause := errors.New("bad field")
		p := &argumentProbe{validation: cause}
		tr.builtins = map[string]plugin.Plugin{p.Name(): p}
		vs := plugin.NewVariableStore()
		vs.Set("res", "original")
		task := config.Task{Type: p.Name(), Register: "res", Until: "true", Retries: 3, Delay: 1}
		start := time.Now()
		run := func() (*plugin.Result, error) {
			return tr.executeTaskAction(t.Context(), nil, config.Server{}, task, vs, nil)
		}
		if _, err := run(); !errors.Is(err, cause) || p.checks != 1 || p.runs != 0 || time.Since(start) != 0 || !terminalAttemptError(fmt.Errorf("wrap: %w", err)) {
			t.Fatalf("unexpected validation retry: %+v %v", p, err)
		}
		p.validation = nil
		if r, err := run(); err != nil || p.runs != 3 || time.Since(start) != 2*time.Second || r.Status != plugin.StatusOk {
			t.Fatalf("transient: %+v %v", p, err)
		}
		tr.logger.AddSecrets("secret-value")
		p.validation = errors.New("invalid field secret-value")
		if _, err := run(); err == nil || strings.Contains(err.Error(), "secret-value") || errors.Is(err, p.validation) {
			t.Fatalf("unredacted validation error: %v", err)
		}
	})
}

func TestAsyncShellPreflightBeforeDial(t *testing.T) {
	for _, tc := range []struct {
		name, command, method string
		args                  map[string]any
	}{
		{"empty after rendering", "{{ blank }}", "sudo", nil},
		{"interactive privilege escalation", "echo", "su", nil},
		{"interactive input", "echo", "", map[string]any{"expect_pairs": []any{map[string]any{"prompt": "ready", "answer": "ok"}}}},
		{"completion prompt", "echo", "", map[string]any{"end_prompt": "ready"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			tr.connPool = tr.newConnectionPool()
			defer tr.connPool.CloseAll()
			vs := plugin.NewVariableStore()
			vs.Set("blank", "   ")
			vs.Set("res", "previous")
			enabled := tc.method != ""
			task := config.Task{Type: "shell", Async: 5, Register: "res", IgnoreErrors: true, Args: map[string]any{"command": tc.command}, Become: &enabled, BecomeMethod: tc.method, BecomePassword: "private-canary"}
			for k, v := range tc.args {
				task.Args[k] = v
			}
			result, err := tr.executeTaskContext(t.Context(), nil, config.Server{IP: "127.0.0.1", Port: 1}, task, vs, nil)
			if err == nil || strings.Contains(err.Error(), "private-canary") || tr.connPool.Metrics().Dials != 0 || result != nil || vs.Get("res") != "previous" {
				t.Fatalf("unexpected preflight result=%v err=%v metrics=%+v", result, err, tr.connPool.Metrics())
			}
		})
	}
}
