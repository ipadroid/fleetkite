package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestFilePlugin_ArgsValidation(t *testing.T) {
	var _ plugin.RenderedValidator = (*FilePlugin)(nil)
	var _ plugin.WriteAwarePlugin = (*FilePlugin)(nil)
	p := &FilePlugin{}

	// 1. 合法静态参数与默认 state、attrs 解析结果。
	validCases := []struct {
		name      string
		args      map[string]any
		wantState string
		wantAttrs executor.FileAttributes
	}{
		{
			name:      "default state",
			args:      map[string]any{"path": "/tmp/a"},
			wantState: "file",
		},
		{
			name:      "file with attrs",
			args:      map[string]any{"path": "/tmp/a", "state": "file", "mode": "0640", "owner": "app", "group": "app"},
			wantState: "file",
			wantAttrs: executor.FileAttributes{Mode: "0640", Owner: "app", Group: "app"},
		},
		{
			name:      "directory",
			args:      map[string]any{"path": "/tmp/dir", "state": "directory", "mode": "0755"},
			wantState: "directory",
			wantAttrs: executor.FileAttributes{Mode: "0755"},
		},
		{
			name:      "touch",
			args:      map[string]any{"path": "/tmp/touch", "state": "touch"},
			wantState: "touch",
		},
		{
			name:      "absent",
			args:      map[string]any{"path": "/tmp/gone", "state": "absent"},
			wantState: "absent",
		},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
			if err := p.ValidateRendered(tc.args); err != nil {
				t.Fatalf("ValidateRendered() unexpected error: %v", err)
			}
			opts, err := parseFileOptions(tc.args, false)
			if err != nil {
				t.Fatalf("parseFileOptions() unexpected error: %v", err)
			}
			if opts.state != tc.wantState || opts.attrs != tc.wantAttrs {
				t.Fatalf("parseFileOptions() = %+v, want state=%q attrs=%+v", opts, tc.wantState, tc.wantAttrs)
			}
		})
	}

	// 2. state 模板仅在 Validate 允许；ValidateRendered 与 ExecuteWithWriteOutcome 严格拒绝且零 I/O。
	t.Run("state template", func(t *testing.T) {
		tplValue := "{{ .secret_state_tpl }}"
		args := map[string]any{"path": "/tmp/demo", "state": tplValue}
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate() should allow state template, got: %v", err)
		}
		assertFileArgRejected(t, p.ValidateRendered(args), "state", tplValue)

		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			t.Error("unexpected remote command for unresolved state template")
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		assertFileArgRejected(t, err, "state", tplValue)
		if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) || len(*cmds) != 0 {
			t.Fatalf("res=%+v writes=%+v cmds=%v, want failed with zero writes and zero I/O", res, writes, *cmds)
		}
	})

	// 3. 非法参数（缺失/空值/nil/错类型/非法枚举）在各入口均被拒绝，错误信息含字段名不含值，且零写零 I/O。
	invalidCases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{name: "missing path", args: map[string]any{}, wantField: "path"},
		{name: "empty path", args: map[string]any{"path": ""}, wantField: "path"},
		{name: "nil path", args: map[string]any{"path": nil}, wantField: "path"},
		{name: "non-string path", args: map[string]any{"path": 98765}, wantField: "path", forbidden: "98765"},
		{name: "empty state", args: map[string]any{"path": "/tmp/a", "state": ""}, wantField: "state"},
		{name: "nil state", args: map[string]any{"path": "/tmp/a", "state": nil}, wantField: "state"},
		{name: "non-string state", args: map[string]any{"path": "/tmp/a", "state": true}, wantField: "state", forbidden: "true"},
		{name: "invalid state enum", args: map[string]any{"path": "/tmp/a", "state": "secret_symlink"}, wantField: "state", forbidden: "secret_symlink"},
		{name: "nil mode", args: map[string]any{"path": "/tmp/a", "mode": nil}, wantField: "mode"},
		{name: "non-string mode", args: map[string]any{"path": "/tmp/a", "mode": 644}, wantField: "mode", forbidden: "644"},
		{name: "nil owner", args: map[string]any{"path": "/tmp/a", "owner": nil}, wantField: "owner"},
		{name: "non-string owner", args: map[string]any{"path": "/tmp/a", "owner": 1001}, wantField: "owner", forbidden: "1001"},
		{name: "nil group", args: map[string]any{"path": "/tmp/a", "group": nil}, wantField: "group"},
		{name: "non-string group", args: map[string]any{"path": "/tmp/a", "group": []string{"wheel"}}, wantField: "group", forbidden: "wheel"},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			assertFileArgRejected(t, p.Validate(tc.args), tc.wantField, tc.forbidden)
			assertFileArgRejected(t, p.ValidateRendered(tc.args), tc.wantField, tc.forbidden)

			// 远端模式：零写、零命令。
			conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
				t.Error("unexpected remote command for invalid args")
				return "", "", 1
			})
			res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, tc.args)
			assertFileArgRejected(t, err, tc.wantField, tc.forbidden)
			if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) || len(*cmds) != 0 {
				t.Fatalf("remote res=%+v writes=%+v cmds=%v, want failed with zero writes and zero I/O", res, writes, *cmds)
			}

			// 本地模式：零写、无文件系统改动。
			dir := t.TempDir()
			localCtx := plugin.WithLocalConnection(t.Context(), dir)
			localRes, localWrites, localErr := p.ExecuteWithWriteOutcome(localCtx, nil, tc.args)
			assertFileArgRejected(t, localErr, tc.wantField, tc.forbidden)
			if localRes.Status != plugin.StatusFailed || localWrites != (plugin.WriteOutcome{}) {
				t.Fatalf("local res=%+v writes=%+v, want failed with zero writes", localRes, localWrites)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("ReadDir() unexpected error: %v", err)
			}
			if len(entries) != 0 {
				t.Fatalf("local dir modified on invalid args: %v", entries)
			}
		})
	}

	// 4. 远端非法参数在特权存储路径同样早于 I/O 被拒绝。
	t.Run("invalid privileged skips IO", func(t *testing.T) {
		ctx := context.WithValue(t.Context(), plugin.ContextKeyTransferSecurity, &config.TransferSecurityConfig{AllowedDirectories: []string{"/opt/app"}})
		args := map[string]any{
			"path":            "/opt/app/demo",
			"state":           "secret_bad_state",
			"_become_enabled": true,
			"_become_method":  "sudo",
			"_become_user":    "root",
		}
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			t.Error("unexpected privileged remote command for invalid args")
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
		assertFileArgRejected(t, err, "state", "secret_bad_state")
		if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) || len(*cmds) != 0 {
			t.Fatalf("privileged res=%+v writes=%+v cmds=%v, want failed with zero writes and zero I/O", res, writes, *cmds)
		}
	})

	// 5. 合法远端调用保留 attrs（chmod/chown/chgrp）命令语义。
	t.Run("valid remote preserves attrs commands", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "[ ") {
				return "", "", 1
			}
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"path":  "/tmp/demo",
			"state": "touch",
			"mode":  "0640",
			"owner": "alice",
			"group": "staff",
		})
		if err != nil || res.Status != plugin.StatusChanged || writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("res=%+v writes=%+v err=%v", res, writes, err)
		}
		joined := strings.Join(*cmds, "\n")
		for _, want := range []string{"touch --", "chmod --", "0640", "chown --", "alice", "chgrp --", "staff"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("expected command to contain %q, got:\n%s", want, joined)
			}
		}
	})

	// 6. manageRemotePath 遇到非法 state 也不回显值。
	t.Run("manageRemotePath omits invalid state value", func(t *testing.T) {
		res, writes, err := manageRemotePath(t.Context(), nil, "/tmp/demo", "secret_internal_state", executor.FileAttributes{})
		assertFileArgRejected(t, err, "state", "secret_internal_state")
		if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("res=%+v writes=%+v, want failed with zero writes", res, writes)
		}
	})

	// 7. 保留危险路径保护与本地模式正常操作。
	t.Run("dangerous path protection and local dir", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "[ ") {
				return "", "", 0
			}
			t.Errorf("unexpected mutation command: %s", cmd)
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"path":  "/etc/passwd",
			"state": "absent",
		})
		if err == nil || !strings.Contains(err.Error(), "dangerous path") || res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("res=%+v writes=%+v err=%v, want dangerous path error", res, writes, err)
		}
		if len(*cmds) != 1 || !strings.HasPrefix((*cmds)[0], "[ ") {
			t.Fatalf("expected only probe command, got: %v", *cmds)
		}

		dir := t.TempDir()
		localRes, localWrites, localErr := p.ExecuteWithWriteOutcome(plugin.WithLocalConnection(t.Context(), dir), nil, map[string]any{
			"path":  "sub",
			"state": "directory",
		})
		if localErr != nil || localRes.Status != plugin.StatusChanged || localWrites != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("local res=%+v writes=%+v err=%v", localRes, localWrites, localErr)
		}
		if _, err := os.Stat(filepath.Join(dir, "sub")); err != nil {
			t.Fatalf("expected local dir created: %v", err)
		}
	})
}

func assertFileArgRejected(t *testing.T, err error, wantField, forbidden string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error mentioning %q, got nil", wantField)
	}
	if !strings.Contains(err.Error(), wantField) {
		t.Fatalf("error %q should mention field %q", err.Error(), wantField)
	}
	if forbidden != "" && strings.Contains(err.Error(), forbidden) {
		t.Fatalf("error %q should not echo value %q", err.Error(), forbidden)
	}
}
