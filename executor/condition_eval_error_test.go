package executor

import (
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

func TestResultConditionEvalErrors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		initialStatus string
		taskError     error
		failedWhen    string
		changedWhen   string
		ignoreErrors  bool
		wantKind      string
	}{
		{
			name:          "failed_when from ok",
			initialStatus: plugin.StatusOk,
			failedWhen:    "missing_var == 1",
			wantKind:      "failed_when",
		},
		{
			name:          "failed_when from changed ignores ignore_errors",
			initialStatus: plugin.StatusChanged,
			failedWhen:    "missing_var == 1",
			ignoreErrors:  true,
			wantKind:      "failed_when",
		},
		{
			name:          "changed_when from ok",
			initialStatus: plugin.StatusOk,
			changedWhen:   "missing_var == 1",
			wantKind:      "changed_when",
		},
		{
			name:          "changed_when from changed ignores ignore_errors",
			initialStatus: plugin.StatusChanged,
			changedWhen:   "missing_var == 1",
			ignoreErrors:  true,
			wantKind:      "changed_when",
		},
		{
			name:          "changed_when after failed_when override",
			initialStatus: plugin.StatusFailed,
			taskError:     errors.New("nonzero exit"),
			failedWhen:    "false",
			changedWhen:   "missing_var == 1",
			ignoreErrors:  true,
			wantKind:      "changed_when",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
				vs := plugin.NewVariableStore()
				task := config.Task{
					Name:         "cond-check",
					Type:         "command",
					Register:     "res",
					FailedWhen:   tc.failedWhen,
					ChangedWhen:  tc.changedWhen,
					Until:        "true",
					Retries:      3,
					Delay:        1,
					IgnoreErrors: tc.ignoreErrors,
				}
				calls := 0
				result, err := runAttempts(t.Context(), task, vs, tr.logger, func(*plugin.WriteOutcome) (*plugin.Result, error) {
					calls++
					action := actionExecution{
						result: plugin.Result{
							Status: tc.initialStatus,
							Msg:    "original message",
							Data: map[string]any{
								"rc":     42,
								"stdout": "keep-me",
							},
						},
						taskError: tc.taskError,
					}
					return tr.evaluateAttempt(task, vs, action, false)
				})

				if calls != 1 {
					t.Fatalf("expected no replay (1 call), got %d", calls)
				}
				if err == nil {
					t.Fatalf("expected %s error, got nil", tc.wantKind)
				}
				var condErr *conditionEvalError
				if !errors.As(err, &condErr) || condErr.kind != tc.wantKind {
					t.Fatalf("expected conditionEvalError(%q), got %T %v", tc.wantKind, err, err)
				}
				if !strings.Contains(err.Error(), tc.wantKind+":") {
					t.Fatalf("error missing kind prefix: %v", err)
				}
				if result == nil || result.Status != plugin.StatusFailed {
					t.Fatalf("expected failed result, got %+v", result)
				}
				if result.Data["rc"] != 42 || result.Data["stdout"] != "keep-me" {
					t.Fatalf("expected data preserved, got %+v", result.Data)
				}
				if !strings.Contains(result.Msg, tc.wantKind+":") {
					t.Fatalf("expected result.Msg to include error context, got %q", result.Msg)
				}
				if got := vs.Get("res.status"); got != plugin.StatusFailed {
					t.Fatalf("expected registered status failed, got %v", got)
				}
				if vs.Get("res.rc") != 42 || vs.Get("res.stdout") != "keep-me" {
					t.Fatalf("expected registered data preserved, got %v", vs.Get("res"))
				}
				if msg, _ := vs.Get("res.msg").(string); !strings.Contains(msg, tc.wantKind+":") {
					t.Fatalf("expected registered msg to include error context, got %q", msg)
				}
			})
		})
	}
}

func TestUntilConditionEvalErrorUpdatesResultAndRegister(t *testing.T) {
	for _, tc := range []struct {
		name          string
		initialStatus string
		ignoreErrors  bool
	}{
		{name: "from ok", initialStatus: plugin.StatusOk, ignoreErrors: false},
		{name: "from changed ignores ignore_errors", initialStatus: plugin.StatusChanged, ignoreErrors: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				vs := plugin.NewVariableStore()
				task := config.Task{
					Name:         "until-check",
					Register:     "state",
					Until:        "missing_var == 1",
					Retries:      3,
					Delay:        1,
					IgnoreErrors: tc.ignoreErrors,
				}
				calls := 0
				result, err := runAttempts(t.Context(), task, vs, logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
					calls++
					res := plugin.Result{
						Status: tc.initialStatus,
						Msg:    "ok msg",
						Data: map[string]any{
							"rc":     7,
							"stdout": "payload",
						},
					}
					vs.Set(task.Register, resultVariables(res))
					return &res, nil
				})

				if calls != 1 {
					t.Fatalf("expected no replay (1 call), got %d", calls)
				}
				if err == nil {
					t.Fatal("expected until error, got nil")
				}
				var condErr *conditionEvalError
				if !errors.As(err, &condErr) || condErr.kind != "until" {
					t.Fatalf("expected conditionEvalError(until), got %T %v", err, err)
				}
				if result == nil || result.Status != plugin.StatusFailed {
					t.Fatalf("expected failed result, got %+v", result)
				}
				if result.Data["rc"] != 7 || result.Data["stdout"] != "payload" {
					t.Fatalf("expected data preserved, got %+v", result.Data)
				}
				if !strings.Contains(result.Msg, "until:") {
					t.Fatalf("expected result.Msg to include error context, got %q", result.Msg)
				}
				if got := vs.Get("state.status"); got != plugin.StatusFailed {
					t.Fatalf("expected registered status failed, got %v", got)
				}
				if vs.Get("state.rc") != 7 || vs.Get("state.stdout") != "payload" {
					t.Fatalf("expected registered data preserved, got %v", vs.Get("state"))
				}
				if msg, _ := vs.Get("state.msg").(string); !strings.Contains(msg, "until:") {
					t.Fatalf("expected registered msg to include error context, got %q", msg)
				}
			})
		})
	}
}

func TestRunAttemptsNoReplayForWrappedConditionErrorAndRetriesNormalError(t *testing.T) {
	t.Run("wrapped conditionEvalError does not replay", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			wrapped := fmt.Errorf("outer: %w", &conditionEvalError{kind: "failed_when", err: errors.New("bad expr")})
			_, err := runAttempts(t.Context(), config.Task{Name: "t", Until: "true", Retries: 3, Delay: 1}, plugin.NewVariableStore(), logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
				calls++
				return &plugin.Result{Status: plugin.StatusFailed}, wrapped
			})
			if calls != 1 {
				t.Fatalf("expected 1 call, got %d", calls)
			}
			if !errors.Is(err, wrapped) {
				t.Fatalf("expected wrapped error, got %v", err)
			}
		})
	})

	t.Run("normal retryable error still retries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			result, err := runAttempts(t.Context(), config.Task{Name: "t", Until: "true", Retries: 3, Delay: 1}, plugin.NewVariableStore(), logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
				calls++
				if calls == 1 {
					return &plugin.Result{Status: plugin.StatusFailed}, errors.New("temporary failure")
				}
				return &plugin.Result{Status: plugin.StatusOk}, nil
			})
			if err != nil || calls != 2 || result == nil || result.Status != plugin.StatusOk {
				t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
			}
		})
	})

	t.Run("normal ignore_errors still swallows action error", func(t *testing.T) {
		tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
		vs := plugin.NewVariableStore()
		task := config.Task{Name: "ignorable", Type: "command", Register: "r", IgnoreErrors: true}
		action := actionExecution{
			result:    plugin.Result{Status: plugin.StatusFailed, Msg: "boom", Data: map[string]any{"rc": 1}},
			taskError: errors.New("boom"),
		}
		result, err := tr.evaluateAttempt(task, vs, action, false)
		if err != nil {
			t.Fatalf("expected nil error with ignore_errors, got %v", err)
		}
		if result.Status != plugin.StatusFailed || vs.Get("r.status") != plugin.StatusFailed {
			t.Fatalf("expected failed status preserved, result=%+v reg=%v", result, vs.Get("r"))
		}
	})
}
