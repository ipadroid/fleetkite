package executor

import (
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
)

func TestSerial_TaskRunner_CircuitBreaker(t *testing.T) {
	// 配置 4 台主机，Play 设置 serial: 2
	// 预期被划分为两个批次：
	// 批次 1: 192.0.2.1, 192.0.2.2
	// 批次 2: 192.0.2.3, 192.0.2.4
	servers := []config.Server{
		{IP: "192.0.2.1", Port: 22, User: "test"},
		{IP: "192.0.2.2", Port: 22, User: "test"},
		{IP: "192.0.2.3", Port: 22, User: "test"},
		{IP: "192.0.2.4", Port: 22, User: "test"},
	}

	cfg := &config.Config{
		Concurrency: 2,
		Global: config.GlobalConfig{
			DefaultPort: 22,
			DefaultUser: "test",
		},
		Servers: servers,
		Plays: []config.Play{
			{
				Name:   "Rolling Play with Serial",
				Hosts:  "all",
				Serial: 2,
				Tasks: []config.Task{
					{
						Name: "Task 1",
						Type: "debug",
						Args: map[string]interface{}{"msg": "ping"},
					},
				},
			},
		},
	}

	testLogger := logger.NewLogger(&logger.LogConfig{Console: false})
	defer testLogger.Close()

	// 极短超时，快速失败
	runner := NewTaskRunner(cfg, 10*time.Millisecond, testLogger, 2, nil)

	var mu sync.Mutex
	attemptedHosts := make(map[string]bool)

	runner.SetProgressEventCallback(func(event ProgressEvent) {
		if event.Type == "host_start" {
			mu.Lock()
			attemptedHosts[event.Host] = true
			mu.Unlock()
		}
	})

	// 运行
	_ = runner.Run()

	mu.Lock()
	defer mu.Unlock()

	// 验证：批次 1 应该被尝试，批次 2 的主机因批次 1 失败熔断而绝不应该被调度
	if len(attemptedHosts) > 2 {
		t.Errorf("Expected at most 2 hosts (batch 1) to be attempted due to circuit breaker, got %d: %v",
			len(attemptedHosts), attemptedHosts)
	}

	if attemptedHosts["192.0.2.3"] || attemptedHosts["192.0.2.4"] {
		t.Errorf("Hosts from batch 2 should NOT have been executed after batch 1 failure: %v", attemptedHosts)
	}
}
