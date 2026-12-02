package executor

import (
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestWrapWithBecome(t *testing.T) {
	tests := []struct {
		name     string
		cmd      string
		cfg      plugin.BecomeConfig
		expected string
	}{
		{
			name:     "Disabled become returns original command",
			cmd:      "whoami",
			cfg:      plugin.BecomeConfig{Enabled: false},
			expected: "whoami",
		},
		{
			name:     "Empty command returns empty",
			cmd:      "",
			cfg:      plugin.BecomeConfig{Enabled: true, Method: "sudo", User: "root"},
			expected: "",
		},
		{
			name:     "Sudo default user",
			cmd:      "systemctl restart nginx",
			cfg:      plugin.BecomeConfig{Enabled: true, Method: "sudo", User: ""},
			expected: "sudo -u 'root' sh -c 'systemctl restart nginx'",
		},
		{
			name:     "Sudo with single quotes inside command",
			cmd:      "echo 'hello world' && grep 'root' /etc/passwd",
			cfg:      plugin.BecomeConfig{Enabled: true, Method: "sudo", User: "admin"},
			expected: "sudo -u 'admin' sh -c 'echo '\\''hello world'\\'' && grep '\\''root'\\'' /etc/passwd'",
		},
		{
			name:     "Su with single quotes inside command",
			cmd:      "echo 'su test'",
			cfg:      plugin.BecomeConfig{Enabled: true, Method: "su", User: "dbadmin"},
			expected: "su - 'dbadmin' -c 'echo '\\''su test'\\'''",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := plugin.WrapWithBecome(tt.cmd, tt.cfg)
			if result != tt.expected {
				t.Errorf("expected:\n%s\ngot:\n%s", tt.expected, result)
			}
		})
	}
}

func TestApplyBecomeLogic(t *testing.T) {
	bTrue := true
	bFalse := false

	cfg := &config.Config{
		Global: config.GlobalConfig{
			Become:         false,
			BecomeUser:     "globaluser",
			BecomeMethod:   "sudo",
			BecomePassword: "globalpwd",
		},
	}
	tr := &TaskRunner{
		config: cfg,
		logger: logger.NewLogger(&logger.LogConfig{Level: "debug", Console: true}),
	}

	vars := map[string]any{"message": "it's ready"}

	// 1. Task with become disabled
	taskDisabled := config.Task{
		Name:   "test disabled",
		Type:   "shell",
		Become: &bFalse,
		Args: map[string]interface{}{
			"command": "echo test",
		},
	}
	args := tr.applyBecomeLogic(taskDisabled, vars)
	if args["command"] != "echo test" {
		t.Errorf("expected command unchanged, got %v", args["command"])
	}
	if _, ok := args["_become_enabled"]; ok {
		t.Errorf("expected _become_enabled not present when disabled")
	}

	// 2. Task with sudo become
	taskSudo := config.Task{
		Name:         "test sudo",
		Type:         "shell",
		Become:       &bTrue,
		BecomeUser:   "appuser",
		BecomeMethod: "sudo",
		Args: map[string]interface{}{
			"command": "echo {{ message }}",
		},
	}
	args = tr.applyBecomeLogic(taskSudo, vars)
	want := plugin.WrapWithBecome("echo it's ready", plugin.BecomeConfig{Enabled: true, User: "appuser", Method: "sudo"})
	if args["command"] != want {
		t.Errorf("expected final command to be wrapped after rendering, got %v", args["command"])
	}
	if enabled, _ := args["_become_enabled"].(bool); !enabled {
		t.Errorf("expected _become_enabled true")
	}
	if user, _ := args["_become_user"].(string); user != "appuser" {
		t.Errorf("expected _become_user appuser, got %v", user)
	}

	// 3. Task with su become and password
	taskSu := config.Task{
		Name:           "test su",
		Type:           "shell",
		Become:         &bTrue,
		BecomeUser:     "root",
		BecomeMethod:   "su",
		BecomePassword: "secretpassword",
		Args: map[string]interface{}{
			"command": "ls -l /root",
		},
	}
	args = tr.applyBecomeLogic(taskSu, vars)
	if args["command"] != "ls -l /root" {
		t.Error("shell su must receive the original command for its authentication launcher")
	}
	if _, ok := args["expect_pairs"]; ok {
		t.Error("the su password must not be added to expect_pairs")
	}
}
