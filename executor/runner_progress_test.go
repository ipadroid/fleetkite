package executor

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// mockDiffPlugin 模拟返回 changed 状态以及 diff 文本的插件
type mockDiffPlugin struct{}

func (m *mockDiffPlugin) Name() string                               { return "mock_diff_plugin" }
func (m *mockDiffPlugin) Validate(args map[string]interface{}) error { return nil }
func (m *mockDiffPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    "file updated with diff",
		Data: map[string]interface{}{
			"diff": "--- /etc/hosts\n+++ /etc/hosts\n@@ -1 +1 @@\n-127.0.0.1 localhost\n+127.0.0.1 localhost myhost\n",
		},
	}, nil
}

func init() {
	plugin.Register(&mockDiffPlugin{})
}

// TestProgressEvent_DiffAndStatus 验证事件回调中能够准确获取 changed 状态与 diff 内容
func TestProgressEvent_DiffAndStatus(t *testing.T) {
	logConfig := &logger.LogConfig{
		Level:      "error",
		OutputPath: "",
		Console:    false,
	}
	l := logger.NewLogger(logConfig)

	cfg := &config.Config{
		Concurrency: 1,
		Servers:     []config.Server{{IP: "127.0.0.1"}},
		Plays: []config.Play{
			{
				Name:  "Test Diff Play",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name: "Update Config with Diff",
						Type: "mock_diff_plugin",
					},
				},
			},
		},
	}

	tr := NewTaskRunner(cfg, 5*time.Second, l, 1, nil)
	tr.SetDiffMode(true)

	var mu sync.Mutex
	var events []ProgressEvent

	tr.SetProgressEventCallback(func(e ProgressEvent) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
	})

	// 直接通过 executeTask 验证单任务的执行与返回
	vs := plugin.NewVariableStore()
	res, err := tr.executeTaskContext(t.Context(), nil, cfg.Servers[0], cfg.Plays[0].Tasks[0], vs, nil)
	if err != nil {
		t.Fatalf("executeTask failed: %v", err)
	}

	if res == nil {
		t.Fatalf("expected non-nil result from executeTask")
	}

	if res.Status != plugin.StatusChanged {
		t.Errorf("expected status 'changed', got '%s'", res.Status)
	}

	diffVal, ok := res.Data["diff"].(string)
	if !ok || diffVal == "" {
		t.Fatalf("expected diff string in result data, got %v", res.Data["diff"])
	}

	// 模拟触发 notifyProgress 并验证事件结构
	tr.notifyProgress("task_end", "127.0.0.1", "Test Diff Play", "Update Config with Diff", res.Status, res.Msg, diffVal, "")

	mu.Lock()
	defer mu.Unlock()

	if len(events) == 0 {
		t.Fatalf("expected ProgressEvent to be captured")
	}

	lastEvent := events[len(events)-1]
	if lastEvent.Type != "task_end" {
		t.Errorf("expected event type 'task_end', got '%s'", lastEvent.Type)
	}
	if lastEvent.Status != "changed" {
		t.Errorf("expected status 'changed', got '%s'", lastEvent.Status)
	}
	if lastEvent.Diff != diffVal {
		t.Errorf("expected diff '%s', got '%s'", diffVal, lastEvent.Diff)
	}
	if lastEvent.Line != "file updated with diff" {
		t.Errorf("expected line 'file updated with diff', got '%s'", lastEvent.Line)
	}

}
