package executor

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func retryClient(t *testing.T, server config.Server) *util.SSHClient {
	t.Helper()
	client, err := util.NewSSHClientWithContext(t.Context(), util.SSHConfig{Host: server.IP, Port: server.Port, User: server.User, Password: server.Password, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func TestBuiltinWriteRetryLostReceipt(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "input"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shell", "expect", "docker", "podman", "transfer_file", "get_url", "template", "apt", "dnf", "yum", "systemd", "service", "user", "git", "file", "lineinfile", "cron", "unarchive"} {
		t.Run(name, func(t *testing.T) {
			var mutations atomic.Int32
			server, global, _ := reviewSSHWithExit(t, false, func(cmd string) (string, int) {
				switch {
				case strings.HasPrefix(cmd, "LC_ALL=C dpkg -s "):
					return "Status: install ok installed", 0
				case strings.HasPrefix(cmd, "LC_ALL=C rpm -q "):
					return "demo-1", 0
				case strings.HasPrefix(cmd, "getent passwd "):
					return "", 2
				case strings.HasPrefix(cmd, "test -d "):
					return "", 1
				case strings.Contains(cmd, " container inspect "):
					return "true:fixture", 0
				case name == "lineinfile" && strings.HasPrefix(cmd, "[ -f "):
					return "", 0
				case name == "lineinfile" && strings.HasPrefix(cmd, "set -C; cat >"):
					return "", 0
				case name == "lineinfile" && strings.HasPrefix(cmd, "cat "):
					return "existing=1\n", 0
				case name == "cron" && strings.HasPrefix(cmd, "LC_ALL=C crontab -l"):
					return "# existing\n", 0
				case strings.HasPrefix(cmd, "[ -d ") || strings.HasPrefix(cmd, "[ -f "):
					return "", 1
				case strings.HasPrefix(cmd, "rm -f "):
					return "", 0
				case strings.HasPrefix(cmd, "stat "):
					return "600", 0
				case name == "transfer_file" && classifyPrivilegedCommand(cmd) == "read":
					return "missing\n", 0
				}
				mutations.Add(1)
				return "", -1
			}, name == "template")
			task := config.Task{Name: name, Type: name, Register: "res", Until: "false", Retries: 3, Delay: 1, IgnoreErrors: true, FailedWhen: "false", Notify: []string{"restart"}}
			switch name {
			case "apt", "dnf", "yum":
				task.Args = map[string]any{"name": "demo", "state": "absent", "update_cache": true}
			case "service", "systemd":
				task.Args = map[string]any{"name": "demo", "state": "restarted"}
			case "user":
				task.Args = map[string]any{"name": "demo"}
			case "git":
				task.Args = map[string]any{"repo": "https://example.invalid/demo.git", "dest": "/tmp/demo"}
			case "file":
				task.Args = map[string]any{"path": "/tmp/demo", "state": "touch"}
			case "lineinfile":
				task.Args = map[string]any{"path": "/tmp/demo.conf", "line": "enabled=true"}
			case "cron":
				task.Args = map[string]any{"name": "demo", "job": "/bin/true"}
			case "unarchive":
				task.Args = map[string]any{"src": "/tmp/demo.tar.gz", "dest": "/tmp/out", "remote_src": true}
			case "expect":
				task.Args = map[string]any{"command": "example", "responses": map[string]any{"{{ prompt }}": "answer"}, "timeout": 2}
			case "shell":
				task.Args = map[string]any{"command": "example"}
			case "docker", "podman":
				task.Args = map[string]any{"name": "demo", "state": "stopped"}
			case "get_url":
				task.Args = map[string]any{"url": "https://example.invalid/file", "dest": "/opt/app/file", "force": true}
			case "transfer_file":
				global.Become = true
				global.TransferSecurity = &config.TransferSecurityConfig{AllowedDirectories: []string{"/opt/app"}}
				task.Args = map[string]any{"local_path": "input", "remote_path": "/opt/app/file"}
			case "template":
				if runtime.GOOS == "windows" {
					t.Skip("loopback SFTP uses POSIX paths")
				}
				task.Args = map[string]any{"src": "input", "dest": filepath.Join(dir, "rendered"), "mode": "0640"}
			}
			tr := NewTaskRunner(&config.Config{BaseDir: dir, Global: global}, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			vs.Set("prompt", "ready:")
			vs.Set("res", map[string]any{"status": "stale"})
			handlers := map[string]bool{}
			result, err := tr.executeTaskContext(t.Context(), retryClient(t, server), server, task, vs, handlers)
			var stopped *actionWriteError
			if !errors.As(err, &stopped) || result == nil || result.Status != plugin.StatusFailed || !strings.Contains(result.Msg, "write outcome is unknown") || mutations.Load() != 1 || vs.Get("res.status") != plugin.StatusFailed || vs.Get("res.msg") != result.Msg || len(handlers) != 0 {
				t.Fatalf("calls=%d result=%+v err=%v register=%v handlers=%v", mutations.Load(), result, err, vs.Get("res"), handlers)
			}
			if name == "template" {
				data, err := os.ReadFile(filepath.Join(dir, "rendered"))
				if err != nil || string(data) != "payload" || !strings.Contains(result.Msg, "changes were applied") {
					t.Fatalf("post-rename failure: %q %v %+v", data, err, result)
				}
			}
		})
	}
}

func TestBuiltinWriteRetryPolling(t *testing.T) {
	for _, name := range []string{"shell", "docker", "file", "apt", "lineinfile", "cron", "unarchive"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
			var calls atomic.Int32
			server, global, _ := reviewSSHWithExit(t, false, func(cmd string) (string, int) {
				if calls.Add(1) == 1 {
					if name != "docker" && name != "shell" {
						return "", -1
					}
					return "", 1
				}
				if name == "docker" {
					return "false:fixture", 0
				}
				if name == "apt" {
					return "Status: install ok installed", 0
				}
				if name == "lineinfile" {
					return "", 1
				}
				if name == "file" || name == "cron" || name == "unarchive" {
					return "", 0
				}
				return "ready", 0
			})
			task := config.Task{Type: name, Args: map[string]any{"command": "probe"}, Register: "res", Until: "true", Retries: 2, Delay: 1}
			switch name {
			case "lineinfile":
				task.Args = map[string]any{"path": "/tmp/demo.conf", "line": "demo", "create": true, "state": "absent"}
			case "cron":
				task.Args = map[string]any{"name": "demo", "state": "absent"}
			case "unarchive":
				task.Args = map[string]any{"src": "/tmp/demo.tar.gz", "dest": "/tmp/out", "creates": "/tmp/out/ready", "remote_src": true}
			case "docker":
				task.Args = map[string]any{"name": "demo", "state": "stopped"}
			case "apt":
				task.Args = map[string]any{"name": "demo"}
			case "file":
				task.Args = map[string]any{"path": "/tmp/demo", "state": "touch"}
			}
			tr := NewTaskRunner(&config.Config{Global: global}, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			result, err := tr.executeTaskContext(t.Context(), retryClient(t, server), server, task, vs, nil)
			if err != nil || result == nil || result.Status == plugin.StatusFailed || vs.Get("res.status") != result.Status || calls.Load() != 2 {
				t.Fatalf("calls=%d result=%+v err=%v register=%v", calls.Load(), result, err, vs.Get("res"))
			}
		})
	}
}

func TestPrivilegedWriteBeforeDispatch(t *testing.T) {
	store := testPrivilegedStore(&stubDirectoryConn{})
	const dest = "/opt/app/output"
	if _, writes, err := store.ManageWithOutcome(t.Context(), dest, "directory", FileAttributes{}); err == nil || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("manage: %+v %v", writes, err)
	}
	if writes, err := store.WriteWithOutcome(t.Context(), dest, FileSnapshot{}, FileAttributes{}, nil); err == nil || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("write: %+v %v", writes, err)
	}
}

func TestTemplateWriteRejectedAfterCommit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "src"), []byte("updated"), 0600); err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(&config.Config{BaseDir: dir}, time.Second, logger.NewDiscardLogger(), 1, nil)
	task := config.Task{Type: "template", Connection: "local", Register: "result", Until: "false", Retries: 3, Delay: 1, FailedWhen: "true", IgnoreErrors: true, Args: map[string]any{"src": "src", "dest": "out"}}
	vs := plugin.NewVariableStore()
	result, err := tr.executeTaskContext(t.Context(), nil, config.Server{}, task, vs, nil)
	var stopped *actionWriteError
	if !errors.As(err, &stopped) || result == nil || !strings.Contains(result.Msg, "changes were applied") || vs.Get("result.status") != plugin.StatusFailed {
		t.Fatalf("result=%+v err=%v register=%v", result, err, vs.Get("result"))
	}
	if got, err := os.ReadFile(filepath.Join(dir, "out")); err != nil || string(got) != "updated" {
		t.Fatalf("file=%q err=%v", got, err)
	}
	// A new, independent call sees the existing content and reports no write.
	task.Until, task.FailedWhen = "", ""
	next := tr.executeBuiltinPlugin(t.Context(), nil, config.Server{}, task, vs)
	if next.result.Status != plugin.StatusOk || next.writes != (plugin.WriteOutcome{}) {
		t.Fatalf("unexpected second result: %+v", next)
	}
}

func TestPrivilegedDirectoryInvalidReceipt(t *testing.T) {
	conn, _ := newStubDirectorySSH(t, func(string, []byte) stubDirectoryExecResult { return stubDirectoryExecResult{stdout: "truncated"} })
	if _, writes, err := testPrivilegedStore(conn).ManageWithOutcome(t.Context(), "/opt/app/dir", "directory", FileAttributes{}); err == nil || writes != (plugin.WriteOutcome{Unconfirmed: true}) {
		t.Fatalf("invalid receipt: %+v %v", writes, err)
	}
}

func TestBuiltinWriteRetryAfterConfirmedStep(t *testing.T) {
	for _, tc := range []struct {
		name            string
		args            map[string]any
		mutation, probe string
	}{
		{"systemd", map[string]any{"daemon_reload": true, "name": "demo", "state": "started"}, "systemctl daemon-reload", "systemctl is-active"},
		{"git", map[string]any{"repo": "demo.git", "dest": "/tmp/demo"}, "git fetch", "git symbolic-ref"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes, probes atomic.Int32
			server, global, _ := reviewSSHWithExit(t, false, func(cmd string) (string, int) {
				switch {
				case strings.Contains(cmd, tc.mutation):
					writes.Add(1)
					return "", 0
				case strings.Contains(cmd, tc.probe):
					probes.Add(1)
					return "", 127
				case strings.HasPrefix(cmd, "test -d "):
					return "exists", 0
				case strings.Contains(cmd, "git remote get-url"):
					return "demo.git", 0
				default:
					t.Errorf("unexpected command %q", cmd)
					return "", 1
				}
			})
			task := config.Task{Type: tc.name, Args: tc.args, Register: "res", Until: "false", Retries: 3, Delay: 1}
			tr := NewTaskRunner(&config.Config{Global: global}, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			result, err := tr.executeTaskContext(t.Context(), retryClient(t, server), server, task, vs, nil)
			var stopped *actionWriteError
			if !errors.As(err, &stopped) || writes.Load() != 1 || probes.Load() != 1 || result == nil || vs.Get("res.status") != plugin.StatusFailed || !strings.Contains(result.Msg, "changes were applied") || strings.Contains(result.Msg, "write outcome is unknown") {
				t.Fatalf("writes=%d probes=%d result=%+v err=%v", writes.Load(), probes.Load(), result, err)
			}
		})
	}
}
