package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestServiceAndSystemdImplementWriteAwarePlugin(t *testing.T) {
	var _ plugin.WriteAwarePlugin = (*ServicePlugin)(nil)
	var _ plugin.WriteAwarePlugin = (*SystemdPlugin)(nil)
}

func TestServicePluginWriteOutcome(t *testing.T) {
	p := &ServicePlugin{}

	t.Run("invalid args before query", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":  "nginx",
			"state": "invalid",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed invalid args, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no remote commands, got %v", *cmds)
		}
	})

	t.Run("query failure is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "not-found\n", "", 4
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":  "missing",
			"state": "started",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed query, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 1 || !strings.Contains((*cmds)[0], "is-active") {
			t.Fatalf("expected only is-active query, got %v", *cmds)
		}
	})

	t.Run("already in target state is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "active\n", "", 0
			}
			if strings.Contains(cmd, "is-enabled") {
				return "enabled\n", "", 0
			}
			return "", "unexpected write", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":    "nginx",
			"state":   "started",
			"enabled": true,
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected ok, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 2 {
			t.Fatalf("expected 2 query commands, got %v", *cmds)
		}
	})

	t.Run("check mode is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "inactive\n", "", 3
			}
			return "", "unexpected write", 1
		})
		ctx := context.WithValue(context.Background(), plugin.ContextKeyCheckMode, true)
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "started",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected check mode changed, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 1 || !strings.Contains((*cmds)[0], "is-active") {
			t.Fatalf("expected only is-active query, got %v", *cmds)
		}
	})

	t.Run("canceled context before write is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "restarted",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed canceled context, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no commands after cancel, got %v", *cmds)
		}
	})

	t.Run("successful update sets applied", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "inactive\n", "", 3
			}
			if strings.Contains(cmd, "is-enabled") {
				return "disabled\n", "", 1
			}
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":    "nginx",
			"state":   "started",
			"enabled": true,
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected changed, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied=true, got %+v", writes)
		}
		if res.Msg != "Service nginx updated (state: started, enabled: true)" {
			t.Fatalf("unexpected msg: %q", res.Msg)
		}
		wantCmd := "systemctl start -- 'nginx' && systemctl enable -- 'nginx'"
		if len(*cmds) != 3 || (*cmds)[2] != wantCmd {
			t.Fatalf("expected command %q, got %v", wantCmd, *cmds)
		}
	})

	t.Run("nonzero exit marks unconfirmed", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "inactive\n", "", 3
			}
			return "", "boom", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":  "nginx",
			"state": "started",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed=true, got %+v", writes)
		}
	})

	t.Run("lost reply marks unconfirmed", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "inactive\n", "", 3
			}
			// 负状态码模拟命令发出后丢失 exit-status 回执。
			return "", "", -1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":  "nginx",
			"state": "started",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed=true, got %+v", writes)
		}
		if len(*cmds) != 2 || (*cmds)[1] != "systemctl start -- 'nginx'" {
			t.Fatalf("expected start command dispatched, got %v", *cmds)
		}
	})

	t.Run("execute wrapper matches write-aware result", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "active\n", "", 0
			}
			return "", "", 0
		})
		res, err := p.Execute(context.Background(), conn, map[string]interface{}{
			"name":  "nginx",
			"state": "started",
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected ok, got res=%+v err=%v", res, err)
		}
	})
}

func TestSystemdPluginWriteOutcome(t *testing.T) {
	p := &SystemdPlugin{}

	t.Run("check mode is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		ctx := context.WithValue(context.Background(), plugin.ContextKeyCheckMode, true)
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]interface{}{
			"name":          "nginx",
			"state":         "started",
			"daemon_reload": true,
		})
		if err != nil || res.Status != plugin.StatusSkipped {
			t.Fatalf("expected skipped, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no commands, got %v", *cmds)
		}
	})

	t.Run("invalid args is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"state": "started",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed invalid args, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no commands, got %v", *cmds)
		}
	})

	t.Run("pure query no change is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "is-active") {
				return "active\n", "", 0
			}
			if strings.Contains(cmd, "is-enabled") {
				return "enabled\n", "", 0
			}
			return "", "unexpected", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":    "nginx",
			"state":   "started",
			"enabled": true,
		})
		if err != nil || res.Status != plugin.StatusOk || res.Msg != "no change" {
			t.Fatalf("expected ok no change, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 2 {
			t.Fatalf("expected 2 query commands, got %v", *cmds)
		}
	})

	t.Run("pure query failure without daemon_reload is not a write", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "not-found\n", "", 4
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":  "missing",
			"state": "started",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed query, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("canceled context before daemon_reload is not a write", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]interface{}{
			"daemon_reload": true,
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed canceled context, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no commands, got %v", *cmds)
		}
	})

	t.Run("daemon_reload lost reply marks unconfirmed", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if cmd == "systemctl daemon-reload" {
				return "", "", -1
			}
			return "", "unexpected", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":          "nginx",
			"state":         "started",
			"daemon_reload": true,
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed=true, got %+v", writes)
		}
		if len(*cmds) != 1 || (*cmds)[0] != "systemctl daemon-reload" {
			t.Fatalf("expected only daemon-reload, got %v", *cmds)
		}
	})

	t.Run("daemon_reload success preserved when subsequent query fails", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if cmd == "systemctl daemon-reload" {
				return "", "", 0
			}
			return "not-found\n", "", 4
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":          "missing",
			"state":         "started",
			"daemon_reload": true,
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed query, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied=true retained from daemon-reload, got %+v", writes)
		}
		if len(*cmds) != 2 {
			t.Fatalf("expected daemon-reload and is-active, got %v", *cmds)
		}
	})

	t.Run("multi-step partial failure with nonzero exit", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case cmd == "systemctl daemon-reload":
				return "", "", 0
			case strings.Contains(cmd, "is-active"):
				return "inactive\n", "", 3
			case strings.Contains(cmd, "is-enabled"):
				return "disabled\n", "", 1
			case cmd == "systemctl start -- 'nginx'":
				return "", "", 0
			case cmd == "systemctl enable -- 'nginx'":
				return "", "enable failed", 1
			default:
				return "", "unexpected", 1
			}
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":          "nginx",
			"state":         "started",
			"enabled":       true,
			"daemon_reload": true,
		})
		if err == nil || res.Status != plugin.StatusFailed || !strings.Contains(err.Error(), "failed to enable nginx") {
			t.Fatalf("expected enable failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: true}) {
			t.Fatalf("expected Applied=true and Unconfirmed=true, got %+v", writes)
		}
		if len(*cmds) != 5 {
			t.Fatalf("expected 5 commands, got %v", *cmds)
		}
	})

	t.Run("multi-step partial failure with lost reply on enable", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case cmd == "systemctl daemon-reload":
				return "", "", 0
			case strings.Contains(cmd, "is-active"):
				return "inactive\n", "", 3
			case strings.Contains(cmd, "is-enabled"):
				return "disabled\n", "", 1
			case cmd == "systemctl start -- 'nginx'":
				return "", "", 0
			case cmd == "systemctl enable -- 'nginx'":
				// 负状态码模拟 enable 命令发出后回执丢失。
				return "", "", -1
			default:
				return "", "unexpected", 1
			}
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":          "nginx",
			"state":         "started",
			"enabled":       true,
			"daemon_reload": true,
		})
		if err == nil || res.Status != plugin.StatusFailed || !strings.Contains(err.Error(), "failed to enable nginx") {
			t.Fatalf("expected enable failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: true}) {
			t.Fatalf("expected Applied=true and Unconfirmed=true, got %+v", writes)
		}
		if len(*cmds) != 5 {
			t.Fatalf("expected 5 commands, got %v", *cmds)
		}
	})

	t.Run("lost reply on start stops before enable", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "is-active"):
				return "inactive\n", "", 3
			case strings.Contains(cmd, "is-enabled"):
				return "disabled\n", "", 1
			case cmd == "systemctl start -- 'nginx'":
				return "", "", -1
			default:
				return "", "unexpected", 1
			}
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":    "nginx",
			"state":   "started",
			"enabled": true,
		})
		if err == nil || res.Status != plugin.StatusFailed || !strings.Contains(err.Error(), "failed to start nginx") {
			t.Fatalf("expected start failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed=true only, got %+v", writes)
		}
		if len(*cmds) != 3 {
			t.Fatalf("expected 3 commands (is-active, is-enabled, start), got %v", *cmds)
		}
	})

	t.Run("all steps succeed sets applied", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case cmd == "systemctl daemon-reload":
				return "", "", 0
			case strings.Contains(cmd, "is-active"):
				return "inactive\n", "", 3
			case strings.Contains(cmd, "is-enabled"):
				return "disabled\n", "", 1
			case cmd == "systemctl start -- 'nginx'", cmd == "systemctl enable -- 'nginx'":
				return "", "", 0
			default:
				return "", "unexpected", 1
			}
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"name":          "nginx",
			"state":         "started",
			"enabled":       true,
			"daemon_reload": true,
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected changed, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied=true, got %+v", writes)
		}
		wantMsg := "daemon-reload executed, service nginx start, service nginx enable"
		if res.Msg != wantMsg {
			t.Fatalf("expected msg %q, got %q", wantMsg, res.Msg)
		}
		if len(*cmds) != 5 {
			t.Fatalf("expected 5 commands, got %v", *cmds)
		}
	})

	t.Run("standalone daemon_reload succeeds and sets applied", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if cmd == "systemctl daemon-reload" {
				return "", "", 0
			}
			return "", "unexpected", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]interface{}{
			"daemon_reload": true,
		})
		if err != nil || res.Status != plugin.StatusChanged || res.Msg != "daemon-reload executed" {
			t.Fatalf("expected changed daemon-reload, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied=true, got %+v", writes)
		}
		if len(*cmds) != 1 || (*cmds)[0] != "systemctl daemon-reload" {
			t.Fatalf("expected only daemon-reload, got %v", *cmds)
		}
	})

	t.Run("execute wrapper matches write-aware result", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		res, err := p.Execute(context.Background(), conn, map[string]interface{}{
			"daemon_reload": true,
		})
		if err != nil || res.Status != plugin.StatusChanged || res.Msg != "daemon-reload executed" {
			t.Fatalf("expected changed daemon-reload, got res=%+v err=%v", res, err)
		}
	})
}
