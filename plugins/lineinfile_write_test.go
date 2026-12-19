package plugins

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

func TestLineInFileWriteOutcome(t *testing.T) {
	applied, unknown := plugin.WriteOutcome{Applied: true}, plugin.WriteOutcome{Unconfirmed: true}
	var _ plugin.WriteAwarePlugin = (*LineInFilePlugin)(nil)

	for _, tc := range []struct {
		name      string
		path      string
		create    bool
		backup    bool
		mode      string
		check     bool
		diff      bool
		probeOut  string
		probeExit int
		readOut   string
		readErr   string
		readExit  int
		stageExit int
		applyExit int
		failAt    int32
		want      plugin.WriteOutcome
		status    string
		wantDiff  bool
		wantMkdir string
	}{
		{name: "probe session", failAt: 1, status: plugin.StatusFailed},
		{name: "probe lost", probeExit: -1, status: plugin.StatusFailed},
		{name: "probe exit 2", probeExit: 2, status: plugin.StatusFailed},
		{name: "probe output", probeOut: "unexpected\n", status: plugin.StatusFailed},
		{name: "missing without create", probeExit: 1, status: plugin.StatusFailed},
		{name: "read session", failAt: 2, status: plugin.StatusFailed},
		{name: "read error", readExit: 1, status: plugin.StatusFailed},
		{name: "stage session", readOut: "a=1\n", failAt: 3, status: plugin.StatusFailed},
		{name: "stage failed", readOut: "a=1\n", stageExit: 1, status: plugin.StatusFailed},
		{name: "apply session", readOut: "a=1\n", failAt: 4, status: plugin.StatusFailed},
		{name: "apply lost", readOut: "a=1\n", applyExit: -1, status: plugin.StatusFailed, want: unknown},
		{name: "apply failed after backup", readOut: "a=1\n", backup: true, applyExit: 1, status: plugin.StatusFailed, want: unknown},
		{name: "unchanged", readOut: "a=2\n", status: plugin.StatusOk},
		{name: "check and diff ignores stderr", readOut: "a=1\n", readErr: "warn\n", check: true, diff: true, status: plugin.StatusChanged, wantDiff: true},
		{name: "success backup and escaped parent", path: "/etc/my app/demo.conf", readOut: "a=1\n", readErr: "warn\n", backup: true, mode: "0640", diff: true, status: plugin.StatusChanged, want: applied, wantDiff: true, wantMkdir: "mkdir -p '/etc/my app'"},
		{name: "success create relative path", path: "demo.conf", create: true, probeExit: 1, status: plugin.StatusChanged, want: applied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = "/etc/demo.conf"
			}
			var mu sync.Mutex
			var commands []string
			var staged string
			conn := newShellMockSSH(t, shellTestBehavior{rejectPty: true, rejectShell: true, onExec: func(ch ssh.Channel, cmd string) {
				mu.Lock()
				commands = append(commands, cmd)
				mu.Unlock()
				var stdout, stderr string
				status := tc.applyExit
				switch {
				case strings.HasPrefix(cmd, "[ -f "):
					stdout, status = tc.probeOut, tc.probeExit
				case strings.HasPrefix(cmd, "set -C; cat > "):
					body, _ := io.ReadAll(ch)
					mu.Lock()
					staged = string(body)
					mu.Unlock()
					status = tc.stageExit
				case strings.HasPrefix(cmd, "cat "):
					stdout, stderr, status = tc.readOut, tc.readErr, tc.readExit
				}
				if stdout != "" {
					_, _ = ch.Write([]byte(stdout))
				}
				if stderr != "" {
					_, _ = ch.Stderr().Write([]byte(stderr))
				}
				if status >= 0 {
					sendSSHExitStatus(ch, uint32(status))
				}
			}})
			if tc.failAt > 0 {
				conn = &failNthSessionConn{ServerConnection: conn, failAt: tc.failAt}
			}
			ctx := withDiffMode(withCheckMode(t.Context(), tc.check), tc.diff)
			args := map[string]any{
				"path":   path,
				"regexp": "^a=",
				"line":   "a=2",
				"create": tc.create,
				"backup": tc.backup,
				"mode":   tc.mode,
			}
			p := &LineInFilePlugin{}
			res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
			if writes != tc.want || res.Status != tc.status || (err != nil) != (tc.status == plugin.StatusFailed) {
				t.Fatalf("result=%+v writes=%+v err=%v cmds=%v", res, writes, err, commands)
			}
			if tc.readErr != "" && strings.Contains(staged, tc.readErr) {
				t.Fatalf("stderr leaked into staged content: %q", staged)
			}
			if tc.wantDiff {
				diff, _ := res.Data["diff"].(string)
				if !strings.Contains(diff, "-a=1") || !strings.Contains(diff, "+a=2") || strings.Contains(diff, "warn") {
					t.Fatalf("unexpected diff:\n%s", diff)
				}
			}
			for _, cmd := range commands {
				if (tc.check || tc.status == plugin.StatusOk) && (strings.Contains(cmd, "cat >") || strings.Contains(cmd, "mv -f")) {
					t.Fatalf("unexpected mutation command: %q", cmd)
				}
				if tc.wantMkdir != "" && strings.Contains(cmd, "mkdir -p") && !strings.Contains(cmd, tc.wantMkdir) {
					t.Fatalf("parent dir command mismatch: %q, want %q", cmd, tc.wantMkdir)
				}
				if tc.path == "demo.conf" && strings.Contains(cmd, "mkdir -p") {
					t.Fatalf("unexpected mkdir for relative path without slash: %q", cmd)
				}
			}
		})
	}
}

func TestLineInFilePrivilegedWriteOutcome(t *testing.T) {
	ctx := context.WithValue(t.Context(), plugin.ContextKeyTransferSecurity, &config.TransferSecurityConfig{AllowedDirectories: []string{"/opt/app"}})
	args := map[string]any{
		"path":            "/opt/app/demo.conf",
		"line":            "a=2",
		"create":          true,
		"_become_enabled": true,
		"_become_method":  "sudo",
		"_become_user":    "root",
	}
	for _, tc := range []struct {
		name          string
		exit          int
		check, failed bool
		want          plugin.WriteOutcome
	}{
		{name: "changed", exit: 0, want: plugin.WriteOutcome{Applied: true}},
		{name: "check", exit: 0, check: true},
		{name: "lost receipt", exit: -1, failed: true, want: plugin.WriteOutcome{Unconfirmed: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			conn := newShellMockSSH(t, shellTestBehavior{rejectPty: true, rejectShell: true, onExec: func(ch ssh.Channel, _ string) {
				if calls.Add(1) == 1 {
					_, _ = ch.Write([]byte("missing\n"))
					sendSSHExitStatus(ch, 0)
					return
				}
				_, _ = io.ReadAll(ch)
				if tc.exit >= 0 {
					sendSSHExitStatus(ch, uint32(tc.exit))
				}
			}})
			_, writes, err := (&LineInFilePlugin{}).ExecuteWithWriteOutcome(withCheckMode(ctx, tc.check), conn, args)
			if writes != tc.want || (err != nil) != tc.failed {
				t.Fatalf("writes=%+v err=%v, want %+v failed=%v", writes, err, tc.want, tc.failed)
			}
		})
	}
}

func TestLineInFileLocalWriteOutcome(t *testing.T) {
	dir := t.TempDir()
	ctx := plugin.WithLocalConnection(t.Context(), dir)
	args := map[string]any{"path": "demo.conf", "line": "a=2", "create": true}
	p := &LineInFilePlugin{}

	// check 模式不写文件
	res, writes, err := p.ExecuteWithWriteOutcome(withCheckMode(ctx, true), nil, args)
	if err != nil || res.Status != plugin.StatusChanged || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("check: res=%+v writes=%+v err=%v", res, writes, err)
	}
	// 成功创建
	res, writes, err = p.ExecuteWithWriteOutcome(ctx, nil, args)
	if err != nil || res.Status != plugin.StatusChanged || writes != (plugin.WriteOutcome{Applied: true}) {
		t.Fatalf("create: res=%+v writes=%+v err=%v", res, writes, err)
	}
	// 幂等
	res, writes, err = p.ExecuteWithWriteOutcome(ctx, nil, args)
	if err != nil || res.Status != plugin.StatusOk || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("idempotent: res=%+v writes=%+v err=%v", res, writes, err)
	}
	// 备份成功后目标替换失败仍返回 Applied=true
	targetDir := filepath.Join(dir, "as-dir")
	if err := os.Mkdir(targetDir, 0700); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed.conf")
	if err := os.WriteFile(seed, []byte("old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	seedInfo, err := os.Stat(seed)
	if err != nil {
		t.Fatal(err)
	}
	res, writes, err = localFileChangeWithOutcome(ctx, targetDir, map[string]any{}, []byte("old\n"), []byte("new\n"), seedInfo, true)
	if err == nil || res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{Applied: true}) {
		t.Fatalf("backup-then-fail: res=%+v writes=%+v err=%v", res, writes, err)
	}
	matches, _ := filepath.Glob(targetDir + ".*.bak")
	if len(matches) != 1 {
		t.Fatalf("expected 1 backup file, got %v", matches)
	}
}
