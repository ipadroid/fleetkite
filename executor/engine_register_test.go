package executor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestEvaluateAttemptPublishesFailedEngineResultAcrossRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const secret = "super-secret-token"
		log := logger.NewDiscardLogger()
		log.AddSecrets(secret)
		tr := NewTaskRunner(&config.Config{}, time.Second, log, 1, nil)
		vs := plugin.NewVariableStore()
		vs.Set("res", "previous")
		capture := vs.CaptureWrites()

		task := config.Task{
			Name:     "apply-ext",
			Type:     "demo",
			Register: "res",
			Until:    "false",
			Retries:  2,
			Delay:    1,
		}
		calls := 0
		result, err := runAttempts(t.Context(), task, vs, log, func(*plugin.WriteOutcome) (*plugin.Result, error) {
			calls++
			if calls == 1 {
				action := tr.extensionResult("demo", extension.APIVersion, &extensionHost{}, extension.Output{
					Message: "first attempt ok",
					Data:    map[string]any{"step": 1},
				}, nil)
				return tr.evaluateAttempt(task, vs, action, true)
			}
			host := &extensionHost{writes: plugin.WriteOutcome{Applied: true}}
			host.diffs.WriteString("diff contains " + secret)
			action := tr.extensionResult("demo", extension.APIVersion, host, extension.Output{
				Message: "second attempt",
				Data:    map[string]any{"step": 2, "msg": "data-msg-" + secret},
			}, errors.New("engine boom "+secret))
			return tr.evaluateAttempt(task, vs, action, true)
		})

		if calls != 2 || err == nil || result == nil {
			t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(result.Msg, secret) {
			t.Fatalf("secret leaked: err=%q msg=%q", err.Error(), result.Msg)
		}
		if result.Status != plugin.StatusFailed {
			t.Fatalf("expected failed status, got %q", result.Status)
		}
		if diff, _ := result.Data["diff"].(string); strings.Contains(diff, secret) || !strings.Contains(diff, "diff contains") {
			t.Fatalf("unexpected diff: %q", diff)
		}
		if vs.Get("res.status") != plugin.StatusFailed {
			t.Fatalf("expected register status failed, got %v", vs.Get("res.status"))
		}
		if vs.Get("res.step") != 2 {
			t.Fatalf("expected register step 2, got %v", vs.Get("res.step"))
		}
		if vs.Get("res.msg") != result.Msg || !strings.Contains(result.Msg, "engine boom") {
			t.Fatalf("expected redacted failure msg in register, got msg=%v result=%q", vs.Get("res.msg"), result.Msg)
		}
		if writes := capture(); len(writes) != 1 || writes["res"] == nil {
			t.Fatalf("expected register write to be captured, got %v", writes)
		}
	})
}

func TestEvaluateAttemptEngineErrorNeverPublishesSuccess(t *testing.T) {
	const secret = "inline-secret"
	log := logger.NewDiscardLogger()
	log.AddSecrets(secret)
	tr := NewTaskRunner(&config.Config{}, time.Second, log, 1, nil)
	vs := plugin.NewVariableStore()
	vs.Set("res", map[string]any{"status": "pending", "step": 0})
	sentinel := errors.New("engine invariant failed")

	task := config.Task{Name: "check", Type: "demo", Register: "res", Until: "false"}
	action := actionExecution{
		result: plugin.Result{
			Status: plugin.StatusOk,
			Msg:    "should fail " + secret,
			Data:   map[string]any{"keep": "yes", "diff": "changed " + secret},
		},
		engineError: sentinel,
	}

	result, err := tr.evaluateAttempt(task, vs, action, true)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error identity, got %v", err)
	}
	if result == nil || result.Status != plugin.StatusFailed {
		t.Fatalf("expected failed result, got %+v", result)
	}
	if strings.Contains(result.Msg, secret) {
		t.Fatalf("secret leaked in msg: %q", result.Msg)
	}
	if diff, _ := result.Data["diff"].(string); strings.Contains(diff, secret) {
		t.Fatalf("secret leaked in diff: %q", diff)
	}
	if vs.Get("res.status") != plugin.StatusFailed || vs.Get("res.keep") != "yes" || vs.Get("res.msg") != result.Msg {
		t.Fatalf("unexpected register value: %v", vs.Get("res"))
	}
}

func TestEvaluateAttemptEngineErrorWithoutResultRestoresBinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logger.NewDiscardLogger()
		tr := NewTaskRunner(&config.Config{}, time.Second, log, 1, nil)
		vs := plugin.NewVariableStore()
		vs.Set("res", "previous")
		capture := vs.CaptureWrites()
		sentinel := errors.New("missing result")

		task := config.Task{Name: "no-result", Type: "demo", Register: "res", Until: "false", Retries: 2, Delay: 1}
		calls := 0
		result, err := runAttempts(t.Context(), task, vs, log, func(*plugin.WriteOutcome) (*plugin.Result, error) {
			calls++
			if calls == 1 {
				action := tr.extensionResult("demo", extension.APIVersion, &extensionHost{}, extension.Output{
					Message: "first ok",
					Data:    map[string]any{"step": 1},
				}, nil)
				return tr.evaluateAttempt(task, vs, action, true)
			}
			return tr.evaluateAttempt(task, vs, actionExecution{engineError: sentinel}, true)
		})

		if calls != 2 || result != nil || !errors.Is(err, sentinel) {
			t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
		}
		if vs.Get("res") != "previous" || len(capture()) != 0 {
			t.Fatalf("expected restored binding and no captured writes, res=%v writes=%v", vs.Get("res"), capture())
		}
	})
}

func TestEvaluateAttemptEngineCancellationSemantics(t *testing.T) {
	t.Run("parent canceled restores original binding", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			log := logger.NewDiscardLogger()
			tr := NewTaskRunner(&config.Config{}, time.Second, log, 1, nil)
			vs := plugin.NewVariableStore()
			vs.Set("res", "previous")
			capture := vs.CaptureWrites()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			task := config.Task{Name: "cancel-ext", Type: "demo", Register: "res", Until: "false", Retries: 2, Delay: 1}
			calls := 0
			_, err := runAttempts(ctx, task, vs, log, func(*plugin.WriteOutcome) (*plugin.Result, error) {
				calls++
				if calls == 1 {
					action := tr.extensionResult("demo", extension.APIVersion, &extensionHost{}, extension.Output{
						Message: "first ok",
						Data:    map[string]any{"step": 1},
					}, nil)
					return tr.evaluateAttempt(task, vs, action, true)
				}
				cancel()
				action := tr.extensionResult("demo", extension.APIVersion, &extensionHost{writes: plugin.WriteOutcome{Applied: true}}, extension.Output{
					Message: "canceled",
					Data:    map[string]any{"step": 2},
				}, context.Canceled)
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 2 || !errors.Is(err, context.Canceled) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if vs.Get("res") != "previous" || len(capture()) != 0 {
				t.Fatalf("expected restored binding and no captured writes, res=%v writes=%v", vs.Get("res"), capture())
			}
		})
	})

	t.Run("plugin timeout without parent cancel publishes failed result", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			log := logger.NewDiscardLogger()
			tr := NewTaskRunner(&config.Config{}, time.Second, log, 1, nil)
			vs := plugin.NewVariableStore()
			vs.Set("res", "previous")
			capture := vs.CaptureWrites()

			task := config.Task{Name: "timeout-ext", Type: "demo", Register: "res", Until: "false", Retries: 2, Delay: 1}
			calls := 0
			result, err := runAttempts(t.Context(), task, vs, log, func(*plugin.WriteOutcome) (*plugin.Result, error) {
				calls++
				if calls == 1 {
					action := tr.extensionResult("demo", extension.APIVersion, &extensionHost{}, extension.Output{
						Message: "first ok",
						Data:    map[string]any{"step": 1},
					}, nil)
					return tr.evaluateAttempt(task, vs, action, true)
				}
				action := tr.extensionResult("demo", extension.APIVersion, &extensionHost{writes: plugin.WriteOutcome{Applied: true}}, extension.Output{
					Message: "timed out",
					Data:    map[string]any{"step": 2},
				}, context.DeadlineExceeded)
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 2 || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if result == nil || result.Status != plugin.StatusFailed {
				t.Fatalf("expected failed result, got %+v", result)
			}
			if vs.Get("res.status") != plugin.StatusFailed || vs.Get("res.step") != 2 {
				t.Fatalf("expected failed register result, got %v", vs.Get("res"))
			}
			if writes := capture(); len(writes) != 1 || writes["res"] == nil {
				t.Fatalf("expected register write to be captured, got %v", writes)
			}
		})
	})
}

func TestRunnerReleaseSecretScope(t *testing.T) {
	root := logger.NewDiscardLogger()
	root.AddSecrets("permanent")
	cfg := &config.Config{Global: config.GlobalConfig{DefaultPassword: "runner-value"}}
	a := NewTaskRunner(cfg, time.Second, root, 1, nil)
	b := NewTaskRunner(cfg, time.Second, root, 1, nil)
	a.ReleaseSecretScope()
	if root.Redact("runner-value") == "runner-value" {
		t.Fatal("lost overlapping protection")
	}
	b.ReleaseSecretScope()
	if got := root.Redact("runner-value permanent"); got != "runner-value ***MASKED***" || a.Redact("runner-value") == "runner-value" {
		t.Fatal("incorrect scope release")
	}
}
