package executor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type liveResultPlugin struct{}

func (*liveResultPlugin) Name() string                          { return "live-result-fixture" }
func (*liveResultPlugin) Validate(map[string]interface{}) error { return nil }
func (*liveResultPlugin) Execute(_ context.Context, _ plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if args["fail"] == true {
		return plugin.Result{Status: plugin.StatusFailed, Data: map[string]interface{}{"rc": 7}}, fmt.Errorf("exit 7")
	}
	return plugin.Result{Status: plugin.StatusChanged, Data: map[string]interface{}{"rc": 0, "stdout": "done"}}, nil
}
func TestLiveResultConditionOverrides(t *testing.T) {
	plugin.Register(&liveResultPlugin{})
	runner := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	for _, test := range []struct {
		task      config.Task
		wantError bool
		status    string
	}{
		{config.Task{Type: "live-result-fixture", FailedWhen: "result.rc == 0"}, true, ""},
		{config.Task{Type: "live-result-fixture", Register: "r", FailedWhen: "r.rc == 0"}, true, ""},
		{config.Task{Type: "live-result-fixture", Args: map[string]interface{}{"fail": true}, FailedWhen: "false"}, false, plugin.StatusOk},
		{config.Task{Type: "live-result-fixture", ChangedWhen: "false"}, false, plugin.StatusOk},
		{config.Task{Type: "live-result-fixture", ChangedWhen: "unknown_value == true"}, true, ""},
		{config.Task{Type: "live-result-fixture", When: "unknown_value == true"}, true, ""},
	} {
		result, err := runner.executeTaskContext(t.Context(), nil, config.Server{}, test.task, plugin.NewVariableStore(), nil)
		if (err != nil) != test.wantError {
			t.Fatalf("condition %+v: unexpected %v", test.task, err)
		}
		if err == nil && result.Status != test.status {
			t.Fatalf("changed_when did not override change: %+v", result)
		}
	}
}
