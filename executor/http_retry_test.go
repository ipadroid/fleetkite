package executor

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestBuiltinHTTPRetryBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, method    string
		first, accepted int
		parseBody       bool
		warning         string
	}{
		{"dropped", "POST", 0, 200, false, "write outcome is unknown"},
		{"unexpected", "PATCH", 503, 200, false, "write outcome is unknown"},
		{"accepted_error", "DELETE", 503, 503, false, "write outcome is unknown"},
		{"bad_body", "PUT", 200, 200, true, "changes were applied"},
		{"readonly", "GET", 503, 200, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.method {
					t.Errorf("method %s", r.Method)
				}
				if calls.Add(1) == 1 {
					if tc.first == 0 {
						panic(http.ErrAbortHandler)
					}
					w.WriteHeader(tc.first)
				}
			}))
			defer endpoint.Close()
			tr := NewTaskRunner(&config.Config{}, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			task := config.Task{Type: "http", Connection: "local", Args: map[string]any{"url": endpoint.URL, "method": tc.method, "status_code": tc.accepted}, Register: "res", Until: "res.status_code == 200", Retries: 2, Delay: 1}
			if tc.warning != "" {
				task.Until = "false"
				task.IgnoreErrors = true
				task.FailedWhen = "false"
			}
			if tc.parseBody {
				task.Args["body_format"] = "json"
			}
			result, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, task, vs, nil)
			if tc.warning == "" {
				if calls.Load() != 2 || err != nil || result == nil || result.Status != plugin.StatusOk {
					t.Fatalf("read polling: calls=%d result=%+v err=%v", calls.Load(), result, err)
				}
				return
			}
			if calls.Load() != 1 || err == nil || result == nil || result.Status != plugin.StatusFailed || !strings.Contains(result.Msg, tc.warning) || vs.Get("res.msg") != result.Msg || vs.Get("res.status") != plugin.StatusFailed {
				t.Fatalf("calls=%d result=%+v err=%v register=%v", calls.Load(), result, err, vs.Get("res"))
			}
		})
	}
}
