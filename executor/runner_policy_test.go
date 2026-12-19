package executor

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestConcurrentRunnerSensitiveRules(t *testing.T) {
	shared := logger.NewDiscardLogger()
	shared.AddSecrets("parent-marker")
	const play = `
servers:
  - ip: example
    connection: local
    vars: {profile: {badge: alpha, staff_code: beta}}
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - type: debug
        args: {msg: "{{ profile.badge }} {{ profile.staff_code }}"}
`
	var wg sync.WaitGroup
	for _, tc := range []struct{ rules, want, visible, hidden string }{
		{"keywords: [badge]", "***MASKED*** beta", "staff_code", "badge"},
		{"patterns: [staff_]", "alpha ***MASKED***", "badge", "staff_code"},
	} {
		dir := t.TempDir()
		wg.Go(func() {
			cfg, err := config.LoadConfigWithBase("global: {sensitive: {"+tc.rules+"}}\n"+play, dir)
			if err != nil {
				t.Error(err)
				return
			}
			tr := NewTaskRunner(cfg, time.Second, shared, 1, nil)
			tr.SetProgressEventCallback(func(ev ProgressEvent) {
				if ev.Type == eventTaskEnd && ev.Line != tc.want {
					t.Errorf("got %q want %q", ev.Line, tc.want)
				}
			})
			if err := tr.Run(); err != nil || tr.Summary().Tasks.OK != 1 {
				t.Errorf("run: %v", err)
			}
			if got := tr.Redact("alpha beta parent-marker"); got != tc.want+" ***MASKED***" {
				t.Errorf("redaction: %s", got)
			}
			clean := tr.safeFacts(map[string]any{"badge": "a", "staff_code": "b"})
			if len(clean) != 1 || clean[tc.visible] == nil || clean[tc.hidden] != nil {
				t.Errorf("facts: %v", clean)
			}
		})
	}
	wg.Wait()
	if shared.Redact("alpha beta") != "***MASKED*** ***MASKED***" || shared.WithSecretScope().Redact("alpha beta") != "alpha beta" || plugin.IsSensitiveKey("badge") || plugin.IsSensitiveKey("staff_code") {
		t.Fatal("parent redaction or sibling isolation failed")
	}
}

func TestCompensationDetachesValuesAndKeepsPolicy(t *testing.T) {
	policy := plugin.NewSensitivePolicy([]string{"badge"}, nil)
	vs := plugin.NewVariableStoreWithPolicy(policy)
	entry := map[string]any{"badge": "original", "label": "before"}
	vs.Set("items", []any{entry})
	var stack compensationStack
	stack.add(context.Background(), config.Task{Compensate: []config.Task{{Type: "debug"}}}, vs)
	entry["label"] = "after"
	saved := stack[0].vars
	if saved.Get("items[0].label") != "before" || saved.SensitivePolicy() != policy {
		t.Fatal("compensation did not capture policy and nested state")
	}
	display := plugin.LoggingVariables(saved.GetAllForLogging())
	if got := display.Lookup("items[0].badge"); got != "***MASKED***" {
		t.Fatal("compensation output exposed custom secret")
	}
}

func TestConditionFailureDoesNotPublishOrScheduleCompensation(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: example, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - type: set_fact
        args: {phase: before}
        compensate: [{type: debug, args: {msg: undo}}]
      - type: debug
        args: {msg: original}
        changed_when: missing_var
        until: true
        retries: 3
        ignore_errors: true
        compensate: [{type: debug, args: {msg: unexpected}}]
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.Run(); err == nil {
		t.Fatal("condition failure was ignored")
	}
	got := tr.Metrics()
	if got.Attempts != 3 || got.Retries != 0 || got.Tasks.Failed != 1 || got.Tasks.CompensationOK != 1 || got.Tasks.Changed != 1 || got.Tasks != tr.Summary().Tasks {
		t.Fatalf("incorrect outcome: %+v", got)
	}
	vs := plugin.NewVariableStore()
	task := cfg.Plays[0].Tasks[1]
	task.Register = "res"
	task.Connection = "local"
	_, err = tr.executeTaskContext(t.Context(), nil, config.Server{}, task, vs, nil)
	msg, _ := vs.Get("res.msg").(string)
	if err == nil || !strings.Contains(msg, "changed_when") || vs.Get("res.status") != "failed" {
		t.Fatalf("stale result: %v", vs.Get("res"))
	}
}
