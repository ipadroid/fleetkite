package executor

import (
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestUntilPublishesOnlyFinalSuccess(t *testing.T) {
	for _, tc := range []struct {
		name, until              string
		ignore, wantErr, publish bool
	}{
		{"ignored", "false", true, false, false},
		{"failed", "false", false, true, false},
		{"met", "true", false, false, true},
		{"no retry", "", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			tr.facts = &hostFacts{values: make(map[string]map[string]any)}
			vs := plugin.NewVariableStore()
			notified := map[string]bool{"previous": true}
			task := config.Task{Name: "cache", Type: "set_fact", Connection: "local", Args: map[string]any{"marker": "ok", "cacheable": true}, Until: tc.until, Retries: 1, IgnoreErrors: tc.ignore, Notify: []string{"reload"}, Register: "attempt"}
			result, err := tr.executeTaskContext(t.Context(), nil, config.Server{IP: "localhost"}, task, vs, notified)
			if (err != nil) != tc.wantErr || result == nil || vs.Get("attempt.status") != result.Status {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if !notified["previous"] || notified["reload"] != tc.publish || (len(tr.facts.values) > 0) != tc.publish {
				t.Fatalf("notifications=%v facts=%v", notified, tr.facts.values)
			}
		})
	}
}

func TestDebugMasksBeforeRegister(t *testing.T) {
	tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	vs := plugin.NewVariableStore()
	vs.Set("profile", map[string]any{"password": "sentinel", "user": "visible"})
	task := config.Task{Type: "debug", Connection: "local", Args: map[string]any{"msg": "{{ profile.user }} {{ profile.password }}"}, Register: "observed"}
	result, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, task, vs, nil)
	if err != nil || result == nil || vs.Get("observed.msg") != "visible ***MASKED***" {
		t.Fatalf("expected masked register, err=%v", err)
	}
}
