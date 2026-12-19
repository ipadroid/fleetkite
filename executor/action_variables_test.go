package executor

import (
	"bytes"
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type countingHostVarsSnapshot struct {
	allCalls    atomic.Int64
	lookupCalls atomic.Int64
	data        map[string]any
}

func (s *countingHostVarsSnapshot) All() map[string]any {
	s.allCalls.Add(1)
	out := make(map[string]any, len(s.data))
	for k, v := range s.data {
		out[k] = v
	}
	return out
}

func (s *countingHostVarsSnapshot) Lookup(path []string) (any, bool) {
	s.lookupCalls.Add(1)
	var cur any = s.data
	for _, part := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, ok := m[part]
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func newTestActionRunner(cfg *config.Config, log *logger.Logger) *TaskRunner {
	if log == nil {
		log = logger.NewDiscardLogger()
	}
	return &TaskRunner{
		config: cfg,
		logger: log,
		policy: plugin.NewSensitivePolicy(nil, nil),
	}
}

func TestPrepareBuiltinArgsHostVarsLazyLoading(t *testing.T) {
	data := map[string]any{
		"worker": map[string]any{
			"role":     "backend",
			"port":     "8080",
			"password": "worker-secret-marker",
			"indirect": "{{ hostvars.db.role }}",
			"empty":    "",
		},
		"db": map[string]any{
			"role":     "postgres",
			"password": "db-secret-marker",
		},
		"bastion": map[string]any{
			"user":     "ops",
			"password": "bastion-secret-marker",
		},
		"unused": map[string]any{
			"role": "cache",
		},
	}

	t.Run("plain args skip snapshot", func(t *testing.T) {
		snap := &countingHostVarsSnapshot{data: data}
		vs := plugin.NewVariableStore()
		vs.SetHostVarsSnapshot(snap, false)
		tr := newTestActionRunner(&config.Config{}, nil)

		_, rendered := tr.prepareBuiltinArgs(context.Background(), config.Task{
			Name: "plain",
			Type: "shell",
			Args: map[string]any{"command": "echo hi"},
		}, vs)
		if rendered["command"] != "echo hi" {
			t.Fatalf("unexpected rendered command: %#v", rendered["command"])
		}
		if snap.allCalls.Load() != 0 || snap.lookupCalls.Load() != 0 {
			t.Fatalf("plain args touched snapshot: all=%d lookup=%d", snap.allCalls.Load(), snap.lookupCalls.Load())
		}
	})

	t.Run("nested args and become fields deduplicate literal hosts", func(t *testing.T) {
		snap := &countingHostVarsSnapshot{data: data}
		vs := plugin.NewVariableStore()
		vs.SetHostVarsSnapshot(snap, false)
		enabled := true
		tr := newTestActionRunner(&config.Config{
			Global: config.GlobalConfig{
				BecomeUser: "{{ hostvars.bastion.user }}",
			},
		}, nil)

		task := config.Task{
			Name:           "render",
			Type:           "command",
			Become:         &enabled,
			BecomePassword: "{{ hostvars.bastion.password }}",
			Args: map[string]any{
				"endpoint": "http://{{ hostvars.worker.role }}:{{ hostvars.worker.port }}",
				"nested": map[string]any{
					"items": []any{
						"{{ hostvars.db.role }}",
						map[string]any{"again": "{{ hostvars.worker.role }}"},
					},
				},
			},
		}
		_, rendered := tr.prepareBuiltinArgs(context.Background(), task, vs)
		if rendered["endpoint"] != "http://backend:8080" {
			t.Fatalf("unexpected endpoint: %#v", rendered["endpoint"])
		}
		nested := rendered["nested"].(map[string]any)["items"].([]any)
		if nested[0] != "postgres" || nested[1].(map[string]any)["again"] != "backend" {
			t.Fatalf("unexpected nested rendered args: %#v", nested)
		}
		if rendered["_become_user"] != "ops" || rendered["_become_password"] != "bastion-secret-marker" {
			t.Fatalf("unexpected become args: user=%#v pass=%#v", rendered["_become_user"], rendered["_become_password"])
		}
		if snap.allCalls.Load() != 0 {
			t.Fatalf("literal args called All %d times, want 0", snap.allCalls.Load())
		}
		if snap.lookupCalls.Load() != 3 {
			t.Fatalf("expected 3 deduplicated lookups (worker, db, bastion), got %d", snap.lookupCalls.Load())
		}
	})

	t.Run("dynamic become field falls back to full snapshot", func(t *testing.T) {
		snap := &countingHostVarsSnapshot{data: data}
		vs := plugin.NewVariableStore()
		vs.SetHostVarsSnapshot(snap, false)
		tr := newTestActionRunner(&config.Config{
			Global: config.GlobalConfig{
				BecomeUser: "{{ hostvars['bastion'].user }}",
			},
		}, nil)

		tr.prepareBuiltinArgs(context.Background(), config.Task{
			Name: "dynamic-become",
			Type: "shell",
			Args: map[string]any{"command": "echo {{ hostvars.worker.role }}"},
		}, vs)
		if snap.allCalls.Load() != 1 {
			t.Fatalf("expected dynamic become field to trigger All once, got %d", snap.allCalls.Load())
		}
	})

	t.Run("debug literal fast path and secondary fallback", func(t *testing.T) {
		// 正常字面量 debug：渲染后不再引用 hostvars，也不为空，保持按需读取。
		snap := &countingHostVarsSnapshot{data: data}
		vs := plugin.NewVariableStore()
		vs.SetHostVarsSnapshot(snap, false)
		tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)

		res, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, config.Task{
			Name:       "dbg-literal",
			Type:       "debug",
			Connection: "local",
			Args:       map[string]any{"msg": "{{ hostvars.worker.role }}/{{ hostvars.worker.password }}"},
		}, vs, nil)
		if err != nil {
			t.Fatalf("debug execute failed: %v", err)
		}
		if res.Msg != "backend/***MASKED***" {
			t.Fatalf("unexpected debug output: %q", res.Msg)
		}
		if snap.allCalls.Load() != 0 || snap.lookupCalls.Load() != 1 {
			t.Fatalf("debug literal path unexpected: all=%d lookup=%d", snap.allCalls.Load(), snap.lookupCalls.Load())
		}

		// 二次 debug 渲染引入 hostvars：必须回退加载完整 logging 快照。
		snap2 := &countingHostVarsSnapshot{data: data}
		vs2 := plugin.NewVariableStore()
		vs2.SetHostVarsSnapshot(snap2, false)
		res2, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, config.Task{
			Name:       "dbg-indirect",
			Type:       "debug",
			Connection: "local",
			Args:       map[string]any{"msg": "{{ hostvars.worker.indirect }}"},
		}, vs2, nil)
		if err != nil {
			t.Fatalf("indirect debug execute failed: %v", err)
		}
		if res2.Msg != "postgres" {
			t.Fatalf("unexpected indirect debug output: %q", res2.Msg)
		}
		if snap2.allCalls.Load() != 1 {
			t.Fatalf("expected indirect debug to fall back to All once, got %d", snap2.allCalls.Load())
		}

		// 二次 debug 渲染为空 msg 且无 var（全量 dump）：必须回退加载完整 logging 快照。
		snap3 := &countingHostVarsSnapshot{data: data}
		vs3 := plugin.NewVariableStore()
		vs3.SetHostVarsSnapshot(snap3, false)
		ctx3, rendered3 := tr.prepareBuiltinArgs(context.Background(), config.Task{
			Name: "dbg-empty",
			Type: "debug",
			Args: map[string]any{"msg": "{{ hostvars.worker.empty }}"},
		}, vs3)
		logging3, ok := ctx3.Value(plugin.ContextKeyLoggingVars).(plugin.LoggingVariables)
		if !ok {
			t.Fatal("missing LoggingVariables in debug context")
		}
		if len(logging3["hostvars"].(map[string]any)) != len(data) {
			t.Fatalf("expected full hostvars for empty debug dump, got %#v", logging3["hostvars"])
		}
		if snap3.allCalls.Load() != 1 {
			t.Fatalf("expected empty debug dump to fall back to All once, got %d", snap3.allCalls.Load())
		}
		if rendered3["msg"] != "" {
			t.Fatalf("expected empty msg, got %#v", rendered3["msg"])
		}
	})

	t.Run("eager snapshot preserves secret scanning", func(t *testing.T) {
		var buf bytes.Buffer
		log := logger.NewLogger(&logger.LogConfig{
			Level:         "info",
			Console:       true,
			NoColor:       true,
			ConsoleOutput: &buf,
		})
		snap := &countingHostVarsSnapshot{data: data}
		vs := plugin.NewVariableStore()
		vs.SetHostVarsSnapshot(snap, true)
		tr := newTestActionRunner(&config.Config{}, log)

		tr.prepareBuiltinArgs(context.Background(), config.Task{
			Name: "eager-secret",
			Type: "shell",
			Args: map[string]any{"command": "echo {{ hostvars.worker.role }}"},
		}, vs)
		if snap.allCalls.Load() != 1 {
			t.Fatalf("expected eager snapshot to call All once, got %d", snap.allCalls.Load())
		}
		log.Infof("leak check %s", "db-secret-marker")
		if strings.Contains(buf.String(), "db-secret-marker") {
			t.Fatalf("eager snapshot secret was not redacted: %s", buf.String())
		}
	})
}

func TestHostVarsConditionReadPaths(t *testing.T) {
	tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	vs := plugin.NewVariableStore()
	snapshot := &countingHostVarsSnapshot{data: map[string]any{
		"api.prod": map[string]any{"ready": true},
		"db":       map[string]any{"ready": false},
	}}
	vs.SetHostVarsSnapshot(snapshot, false)
	const expr = `hostvars["api.prod"].ready`
	ok, err := tr.evaluateWhenConditions([]string{expr}, vs)
	if err != nil || !ok {
		t.Fatalf("when: %v %v", ok, err)
	}
	task := config.Task{Register: "probe", FailedWhen: "!" + expr, ChangedWhen: expr, Until: expr + " && probe.status == 'changed'"}
	result, err := tr.evaluateAttempt(task, vs, actionExecution{result: plugin.Result{Status: plugin.StatusOk}}, false)
	if err != nil || result == nil || result.Status != plugin.StatusChanged {
		t.Fatalf("result: %+v %v", result, err)
	}
	ok, err = evaluateUntil(task, vs, *result)
	if err != nil || !ok || snapshot.allCalls.Load() != 0 || snapshot.lookupCalls.Load() != 4 {
		t.Fatalf("until: %v %v all=%d lookup=%d", ok, err, snapshot.allCalls.Load(), snapshot.lookupCalls.Load())
	}
	vs.Set("target", "db")
	ok, err = tr.evaluateWhenConditions(expr+" && !hostvars[target].ready", vs)
	if err != nil || !ok || snapshot.allCalls.Load() != 1 {
		t.Fatalf("dynamic: %v %v all=%d", ok, err, snapshot.allCalls.Load())
	}
}
