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

func TestLineInFileArgumentValidation(t *testing.T) {
	p := &LineInFilePlugin{}
	withBase := func(overrides map[string]any) map[string]any {
		args := map[string]any{"path": "/etc/demo.conf", "line": "a=2"}
		for k, v := range overrides {
			if v == deleteArgSentinel {
				delete(args, k)
				continue
			}
			args[k] = v
		}
		return args
	}

	// 静态校验与执行都必须拒绝的参数错误，且不泄露参数值、不发起连接、零写入。
	invalidCases := []struct {
		name      string
		overrides map[string]any
		wantField string
		forbidden string
	}{
		{name: "missing path", overrides: map[string]any{"path": deleteArgSentinel}, wantField: "path"},
		{name: "empty path", overrides: map[string]any{"path": ""}, wantField: "path"},
		{name: "missing line for default present", overrides: map[string]any{"line": deleteArgSentinel}, wantField: "line"},
		{name: "empty line for present", overrides: map[string]any{"state": "present", "line": ""}, wantField: "line"},
		{name: "invalid state", overrides: map[string]any{"state": "secret-state"}, wantField: "state", forbidden: "secret-state"},
		{name: "create invalid string", overrides: map[string]any{"create": "maybe-secret"}, wantField: "create", forbidden: "maybe-secret"},
		{name: "backup invalid string", overrides: map[string]any{"backup": "nope-secret"}, wantField: "backup", forbidden: "nope-secret"},
	}
	for _, field := range []string{"path", "line", "regexp", "state", "insertafter", "insertbefore", "owner", "group", "mode"} {
		invalidCases = append(invalidCases,
			struct {
				name      string
				overrides map[string]any
				wantField string
				forbidden string
			}{name: field + " wrong type", overrides: map[string]any{field: 12345}, wantField: field, forbidden: "12345"},
			struct {
				name      string
				overrides map[string]any
				wantField string
				forbidden string
			}{name: field + " null", overrides: map[string]any{field: nil}, wantField: field},
		)
	}
	for _, field := range []string{"create", "backup"} {
		invalidCases = append(invalidCases,
			struct {
				name      string
				overrides map[string]any
				wantField string
				forbidden string
			}{name: field + " wrong type", overrides: map[string]any{field: 12345}, wantField: field, forbidden: "12345"},
			struct {
				name      string
				overrides map[string]any
				wantField string
				forbidden string
			}{name: field + " null", overrides: map[string]any{field: nil}, wantField: field},
		)
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			args := withBase(tc.overrides)
			valErr := p.Validate(args)
			if valErr == nil || !strings.Contains(valErr.Error(), tc.wantField) {
				t.Fatalf("Validate err=%v, want field %q", valErr, tc.wantField)
			}
			if tc.forbidden != "" && strings.Contains(valErr.Error(), tc.forbidden) {
				t.Fatalf("Validate error leaked value %q: %v", tc.forbidden, valErr)
			}

			res, writes, execErr := p.ExecuteWithWriteOutcome(t.Context(), nil, args)
			if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("Execute status=%s writes=%+v, want failed with zero writes", res.Status, writes)
			}
			if execErr == nil || !strings.Contains(execErr.Error(), tc.wantField) {
				t.Fatalf("Execute err=%v, want field %q", execErr, tc.wantField)
			}
			if tc.forbidden != "" && strings.Contains(execErr.Error(), tc.forbidden) {
				t.Fatalf("Execute error leaked value %q: %v", tc.forbidden, execErr)
			}
		})
	}

	// 静态校验允许未解析模板，实际执行必须拒绝且零写入、无连接。
	templateCases := []struct {
		name      string
		overrides map[string]any
		wantField string
		forbidden string
	}{
		{name: "templated state", overrides: map[string]any{"state": "{{ target_state }}", "line": deleteArgSentinel}, wantField: "state", forbidden: "{{ target_state }}"},
		{name: "templated create", overrides: map[string]any{"create": "{{ should_create }}"}, wantField: "create", forbidden: "{{ should_create }}"},
		{name: "templated backup", overrides: map[string]any{"backup": "{{ should_backup }}"}, wantField: "backup", forbidden: "{{ should_backup }}"},
	}
	for _, tc := range templateCases {
		t.Run(tc.name, func(t *testing.T) {
			args := withBase(tc.overrides)
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate rejected template: %v", err)
			}
			res, writes, execErr := p.ExecuteWithWriteOutcome(t.Context(), nil, args)
			if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("Execute status=%s writes=%+v, want failed with zero writes", res.Status, writes)
			}
			if execErr == nil || !strings.Contains(execErr.Error(), tc.wantField) {
				t.Fatalf("Execute err=%v, want field %q", execErr, tc.wantField)
			}
			if strings.Contains(execErr.Error(), tc.forbidden) {
				t.Fatalf("Execute error leaked template %q: %v", tc.forbidden, execErr)
			}
		})
	}

	// 合法布尔字符串与省略 line 的 absent 保持兼容。
	for _, tc := range []struct {
		name      string
		overrides map[string]any
	}{
		{name: "absent without line", overrides: map[string]any{"state": "absent", "line": deleteArgSentinel}},
		{name: "bool strings yes/no", overrides: map[string]any{"create": "YES", "backup": "no"}},
		{name: "bool strings true/false", overrides: map[string]any{"create": "True", "backup": "FALSE"}},
		{name: "bool strings 1/0", overrides: map[string]any{"create": "1", "backup": "0"}},
		{name: "native bools", overrides: map[string]any{"create": true, "backup": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := p.Validate(withBase(tc.overrides)); err != nil {
				t.Fatalf("Validate unexpected error: %v", err)
			}
		})
	}
}

var deleteArgSentinel = new(struct{})
