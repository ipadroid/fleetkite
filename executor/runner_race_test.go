package executor

import (
	"fmt"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
)

// TestTaskRunner_ConcurrentExecutionRace 验证在多服务器高并发执行时
// executionResults map 以及 failureCount 计数器不存在数据竞争
func TestTaskRunner_ConcurrentExecutionRace(t *testing.T) {
	numServers := 20
	servers := make([]config.Server, numServers)
	for i := 0; i < numServers; i++ {
		servers[i] = config.Server{
			IP:   fmt.Sprintf("192.0.2.%d", i+1), // RFC 5737 TEST-NET-1 (non-routable)
			Port: 22,
			User: "testuser",
		}
	}

	cfg := &config.Config{
		Concurrency: 10,
		Global: config.GlobalConfig{
			DefaultPort: 22,
			DefaultUser: "testuser",
		},
		Servers: servers,
		Plays: []config.Play{
			{
				Name:  "Race Test Play 1",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name: "Task 1",
						Type: "debug",
						Args: map[string]interface{}{"msg": "hello"},
					},
				},
			},
			{
				Name:  "Race Test Play 2",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name: "Task 2",
						Type: "debug",
						Args: map[string]interface{}{"msg": "world"},
					},
				},
			},
		},
	}

	logConfig := &logger.LogConfig{
		Console: false,
	}
	testLogger := logger.NewLogger(logConfig)
	defer testLogger.Close()

	// 使用非常短的超时，避免单测耗时过长
	timeout := 10 * time.Millisecond
	runner := NewTaskRunner(cfg, timeout, testLogger, cfg.Concurrency, nil)

	// 运行 Playbook，预期会因为无法连接假 IP 而产生错误，但必须不发生任何 panic 或 data race
	err := runner.Run()
	if err == nil {
		t.Log("Execution unexpectedly succeeded without SSH connection")
	} else {
		t.Logf("Execution finished with expected connection error: %v", err)
	}
}
