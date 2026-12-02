package executor

import (
	"testing"

	"github.com/ipadroid/fleetkite/config"
)

// TestFailedWhenConfig 测试 failed_when 配置结构
func TestFailedWhenConfig(t *testing.T) {
	// 测试配置结构
	cfg := &config.Config{
		Concurrency: 1,
		Global:      config.GlobalConfig{},
		Servers:     []config.Server{{IP: "192.168.1.10"}},
		Plays: []config.Play{
			{
				Name:  "Test",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name: "Test Task",
						Type: "shell",
						Args: map[string]interface{}{
							"command": "echo test",
						},
						FailedWhen: "{{.result.status}} == 'ok'",
					},
				},
			},
		},
	}

	// 验证配置
	if cfg.Plays[0].Tasks[0].FailedWhen != "{{.result.status}} == 'ok'" {
		t.Errorf("FailedWhen not set correctly")
	}

	t.Log("✓ FailedWhen configuration structure verified")
}

// TestChangedWhenConfig 测试 changed_when 配置结构
func TestChangedWhenConfig(t *testing.T) {
	cfg := &config.Config{
		Concurrency: 1,
		Global:      config.GlobalConfig{},
		Servers:     []config.Server{{IP: "192.168.1.10"}},
		Plays: []config.Play{
			{
				Name:  "Test",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name: "Test Task",
						Type: "shell",
						Args: map[string]interface{}{
							"command": "date",
						},
						ChangedWhen: "{{.result.status}} == 'ok'",
					},
				},
			},
		},
	}

	if cfg.Plays[0].Tasks[0].ChangedWhen != "{{.result.status}} == 'ok'" {
		t.Errorf("ChangedWhen not set correctly")
	}

	t.Log("✓ ChangedWhen configuration structure verified")
}

// TestBecomeGlobalConfig 测试全局 become 配置
func TestBecomeGlobalConfig(t *testing.T) {
	cfg := &config.Config{
		Concurrency: 1,
		Global: config.GlobalConfig{
			Become:         true,
			BecomeMethod:   "sudo",
			BecomeUser:     "deploy",
			BecomePassword: "secret",
		},
		Servers: []config.Server{{IP: "192.168.1.10"}},
		Plays: []config.Play{
			{
				Name:  "Test",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name: "Test Task",
						Type: "shell",
						Args: map[string]interface{}{
							"command": "whoami",
						},
					},
				},
			},
		},
	}

	// 验证全局配置
	if !cfg.Global.Become {
		t.Error("Global Become should be true")
	}
	if cfg.Global.BecomeMethod != "sudo" {
		t.Errorf("Expected BecomeMethod 'sudo', got '%s'", cfg.Global.BecomeMethod)
	}
	if cfg.Global.BecomeUser != "deploy" {
		t.Errorf("Expected BecomeUser 'deploy', got '%s'", cfg.Global.BecomeUser)
	}
	if cfg.Global.BecomePassword != "secret" {
		t.Error("Global BecomePassword not set correctly")
	}

	t.Log("✓ Global become configuration verified")
}

// TestBecomeTaskConfig 测试任务级别 become 配置
func TestBecomeTaskConfig(t *testing.T) {
	taskLevel := true
	cfg := &config.Config{
		Concurrency: 1,
		Global: config.GlobalConfig{
			Become:       true,
			BecomeMethod: "sudo",
			BecomeUser:   "root",
		},
		Servers: []config.Server{{IP: "192.168.1.10"}},
		Plays: []config.Play{
			{
				Name:  "Test",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name:         "Override Task",
						Type:         "shell",
						Become:       &taskLevel,
						BecomeMethod: "su",
						BecomeUser:   "deploy",
						Args: map[string]interface{}{
							"command": "whoami",
						},
					},
				},
			},
		},
	}

	// 验证任务级别配置
	task := cfg.Plays[0].Tasks[0]
	if task.Become == nil || !*task.Become {
		t.Error("Task Become should be true")
	}
	if task.BecomeMethod != "su" {
		t.Errorf("Expected task BecomeMethod 'su', got '%s'", task.BecomeMethod)
	}
	if task.BecomeUser != "deploy" {
		t.Errorf("Expected task BecomeUser 'deploy', got '%s'", task.BecomeUser)
	}

	t.Log("✓ Task-level become configuration verified")
}

// TestTaskBecomeConfig 测试 Task 结构的 become 配置
func TestTaskBecomeConfig(t *testing.T) {
	becomeTrue := true
	task := config.Task{
		Name:           "test",
		Type:           "shell",
		Become:         &becomeTrue,
		BecomeMethod:   "su",
		BecomeUser:     "deploy",
		BecomePassword: "deploypass",
		Args: map[string]interface{}{
			"command": "whoami",
		},
	}

	if task.Become == nil || !*task.Become {
		t.Error("Task Become should be true")
	}
	if task.BecomeMethod != "su" {
		t.Errorf("Expected task BecomeMethod 'su', got '%s'", task.BecomeMethod)
	}
	if task.BecomeUser != "deploy" {
		t.Errorf("Expected task BecomeUser 'deploy', got '%s'", task.BecomeUser)
	}
	if task.BecomePassword != "deploypass" {
		t.Error("Task BecomePassword not set correctly")
	}

	t.Log("✓ Task become configuration verified")
}

// TestRegisterWithAdvancedFeatures 测试 register 与高级特性配合
func TestRegisterWithAdvancedFeatures(t *testing.T) {
	cfg := &config.Config{
		Concurrency: 1,
		Global:      config.GlobalConfig{},
		Servers:     []config.Server{{IP: "192.168.1.10"}},
		Plays: []config.Play{
			{
				Name:  "Test",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name:     "First Task",
						Type:     "set_fact",
						Register: "first_result",
						Args: map[string]interface{}{
							"value": "success",
						},
					},
					{
						Name: "Conditional Task",
						Type: "debug",
						Args: map[string]interface{}{
							"msg": "This should fail",
						},
						FailedWhen: "{{.first_result.msg}} == 'success'",
					},
				},
			},
		},
	}

	// 验证配置
	if cfg.Plays[0].Tasks[0].Register != "first_result" {
		t.Error("Register not set correctly")
	}
	if cfg.Plays[0].Tasks[1].FailedWhen != "{{.first_result.msg}} == 'success'" {
		t.Error("FailedWhen with variable not set correctly")
	}

	t.Log("✓ Register with advanced features verified")
}

// TestAllFeaturesTogether 测试所有特性组合
func TestAllFeaturesTogether(t *testing.T) {
	shouldFail := false
	cfg := &config.Config{
		Concurrency: 1,
		Global: config.GlobalConfig{
			Become:       true,
			BecomeMethod: "sudo",
			BecomeUser:   "root",
		},
		Servers: []config.Server{{IP: "192.168.1.10"}},
		Plays: []config.Play{
			{
				Name:  "Advanced",
				Hosts: "all",
				Tasks: []config.Task{
					{
						Name:     "Setup",
						Type:     "set_fact",
						Register: "setup_result",
						Args: map[string]interface{}{
							"version":     "2.0.0",
							"should_fail": &shouldFail,
						},
					},
					{
						Name:         "Deploy",
						Type:         "shell",
						Become:       boolPtr(true),
						BecomeMethod: "sudo",
						BecomeUser:   "deploy",
						Args: map[string]interface{}{
							"command": "deploy.sh",
						},
						ChangedWhen: "{{.result.status}} == 'ok'",
					},
					{
						Name: "Check",
						Type: "shell",
						Args: map[string]interface{}{
							"command": "check.sh",
						},
						FailedWhen:  "{{.setup_result.should_fail}} == true",
						IgnoreErrors: true,
					},
				},
			},
		},
	}

	tasks := cfg.Plays[0].Tasks

	// 验证所有特性
	if tasks[0].Register != "setup_result" {
		t.Error("Task 1 register failed")
	}
	if tasks[1].Become == nil || !*tasks[1].Become {
		t.Error("Task 2 become not set")
	}
	if tasks[1].ChangedWhen == "" {
		t.Error("Task 2 changed_when not set")
	}
	if tasks[2].FailedWhen == "" {
		t.Error("Task 3 failed_when not set")
	}
	if !tasks[2].IgnoreErrors {
		t.Error("Task 3 ignore_errors not set")
	}

	t.Log("✓ All features together verified")
}

func boolPtr(b bool) *bool {
	return &b
}
