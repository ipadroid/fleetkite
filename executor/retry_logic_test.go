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
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestRetryExhaustion(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		retries, delay, attempts int
		elapsed                  time.Duration
		ignore                   bool
	}{
		{"defaults", 0, 0, 3, 10 * time.Second, false},
		{"negative", -1, -2, 3, 10 * time.Second, true},
		{"explicit", 4, 2, 4, 6 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				vs := plugin.NewVariableStore()
				task := config.Task{Name: "probe", Register: "state", Until: "state.rc == 0", Retries: tc.retries, Delay: tc.delay, IgnoreErrors: tc.ignore}
				start := time.Now()
				calls := 0
				result, err := runAttempts(t.Context(), task, vs, logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
					calls++
					return &plugin.Result{Status: plugin.StatusChanged, Data: map[string]any{"rc": calls}}, nil
				})
				if (err == nil) != tc.ignore || calls != tc.attempts || time.Since(start) != tc.elapsed {
					t.Fatalf("attempts=%d elapsed=%s err=%v", calls, time.Since(start), err)
				}
				if result.Status != plugin.StatusFailed || vs.Get("state.status") != result.Status || vs.Get("state.rc") != calls || !strings.Contains(result.Msg, "task 'probe': until condition not met") {
					t.Fatalf("result=%+v register=%v", result, vs.Get("state"))
				}
			})
		})
	}
}

func TestRetryDecisions(t *testing.T) {
	failure := errors.New("attempt failed")
	for _, tc := range []struct {
		name, until, status string
		firstErr            error
		wantCalls           int
		wantErr             bool
	}{
		{"single action", "", plugin.StatusOk, failure, 1, true},
		{"transient error", "true", plugin.StatusOk, failure, 2, false},
		{"skipped", "false", plugin.StatusSkipped, nil, 1, false},
		{"invalid condition", "unknown_retry_variable == 0", plugin.StatusOk, nil, 1, true},
		{"second result", "result.rc == 2 && rc == 2 && stdout == 'ready'", plugin.StatusOk, nil, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				vs := plugin.NewVariableStore()
				vs.Set("result", "outer")
				calls := 0
				task := config.Task{Until: tc.until, Retries: 3, Delay: 1}
				result, err := runAttempts(t.Context(), task, vs, logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
					calls++
					if calls == 1 && tc.firstErr != nil {
						return nil, tc.firstErr
					}
					return &plugin.Result{Status: tc.status, Data: map[string]any{"rc": calls, "stdout": "ready"}}, nil
				})
				if (err != nil) != tc.wantErr || calls != tc.wantCalls || vs.Get("result") != "outer" || (err == nil && result.Status != tc.status) {
					t.Fatalf("calls=%d result=%+v err=%v outer=%v", calls, result, err, vs.Get("result"))
				}
			})
		})
	}
}

func TestRetryStopsDuringDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		last := &plugin.Result{Status: plugin.StatusOk}
		result, err := runAttempts(ctx, config.Task{Until: "false"}, plugin.NewVariableStore(), logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
			calls++
			return last, nil
		})
		if calls != 1 || result != last || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
		}
	})
}

func TestRetryRestoresRegisterOnInterruption(t *testing.T) {
	for _, cancelDuringWait := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			vs := plugin.NewVariableStore()
			vs.Set("res", "previous")
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if !cancelDuringWait {
				ctx = t.Context()
			}
			calls := 0
			capture := vs.CaptureWrites()
			_, err := runAttempts(ctx, config.Task{Register: "res", Until: "false", Delay: 2, Retries: 2}, vs, logger.NewDiscardLogger(), func(*plugin.WriteOutcome) (*plugin.Result, error) {
				calls++
				if calls == 2 {
					return nil, errors.New("transport failure")
				}
				r := &plugin.Result{Status: plugin.StatusChanged}
				vs.Set("res", resultVariables(*r))
				return r, nil
			})
			if err == nil || errors.Is(err, context.DeadlineExceeded) != cancelDuringWait || vs.Get("res") != "previous" || len(capture()) != 0 {
				t.Fatalf("interrupted retry leaked a temporary register: %v %v", err, vs.Get("res"))
			}
		})
	}
}
