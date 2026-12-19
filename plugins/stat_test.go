package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type statGuardConn struct {
	plugin.ServerConnection
	sessions int
	clients  int
}

func (c *statGuardConn) NewSession() (*ssh.Session, error) {
	c.sessions++
	return nil, os.ErrPermission
}

func (c *statGuardConn) GetClient() *ssh.Client {
	c.clients++
	return nil
}

func TestStatPlugin_Name(t *testing.T) {
	p := &StatPlugin{}
	if p.Name() != "stat" {
		t.Errorf("Expected name 'stat', got '%s'", p.Name())
	}
}

func TestStatPlugin_Validate(t *testing.T) {
	p := &StatPlugin{}

	// Test without path
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Error("Should require path parameter")
	}

	// Test with empty path
	err = p.Validate(map[string]interface{}{"path": ""})
	if err == nil {
		t.Error("Should reject empty path")
	}

	// Test with relative path
	err = p.Validate(map[string]interface{}{"path": "relative/path"})
	if err == nil {
		t.Error("Should reject relative path")
	} else if strings.Contains(err.Error(), "relative/path") {
		t.Errorf("Error should not leak path value, got: %v", err)
	}

	// Test with absolute path
	err = p.Validate(map[string]interface{}{"path": "/absolute/path"})
	if err != nil {
		t.Errorf("Absolute path should be valid, got error: %v", err)
	}

	// Test with home directory path
	err = p.Validate(map[string]interface{}{"path": "~/home/path"})
	if err != nil {
		t.Errorf("Home directory path should be valid, got error: %v", err)
	}

	// Test with variable in path
	for _, tpl := range []string{"{{.log_path}}", "${LOG_PATH}"} {
		if err := p.Validate(map[string]interface{}{"path": tpl}); err != nil {
			t.Errorf("Path with variable %q should be valid, got error: %v", tpl, err)
		}
	}
}

func TestStatPlugin_Validate_WithOptionalParams(t *testing.T) {
	p := &StatPlugin{}

	// Test with all optional parameters
	err := p.Validate(map[string]interface{}{
		"path":         "/tmp/test",
		"get_checksum": true,
		"get_md5":      true,
		"follow":       true,
	})

	if err != nil {
		t.Errorf("Valid with all params should pass, got error: %v", err)
	}
}

func TestStatPlugin_ValidBoolValues(t *testing.T) {
	p := &StatPlugin{}
	validValues := []any{true, false, "true", "false", "TRUE", "FALSE", "yes", "no", "YES", "NO", "1", "0"}

	for _, key := range []string{"get_checksum", "get_md5", "follow"} {
		for _, val := range validValues {
			args := map[string]any{
				"path": "/tmp/test",
				key:    val,
			}
			if err := p.Validate(args); err != nil {
				t.Errorf("Validate(%s=%#v) unexpected error: %v", key, val, err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Errorf("ValidateRendered(%s=%#v) unexpected error: %v", key, val, err)
			}
		}
	}
}

func TestStatPlugin_TemplatesAndStrictValidation(t *testing.T) {
	p := &StatPlugin{}

	// path 模板在 Validate 与 ValidateRendered 中均允许（Execute 会使用 VariableStore 渲染）。
	for _, tpl := range []string{"{{.log_path}}", "${LOG_PATH}"} {
		args := map[string]any{"path": tpl}
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate(path=%q) unexpected error: %v", tpl, err)
		}
		if err := p.ValidateRendered(args); err != nil {
			t.Fatalf("ValidateRendered(path=%q) unexpected error: %v", tpl, err)
		}
	}

	// 布尔模板仅在 Validate 阶段允许，ValidateRendered 与 Execute 必须严格拒绝且零 I/O。
	for _, key := range []string{"get_checksum", "get_md5", "follow"} {
		tpl := "{{ .secret_flag }}"
		args := map[string]any{
			"path": "/tmp/test",
			key:    tpl,
		}
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate(%s template) unexpected error: %v", key, err)
		}
		if err := p.ValidateRendered(args); err == nil {
			t.Fatalf("ValidateRendered(%s template) expected error", key)
		} else {
			if !strings.Contains(err.Error(), key) {
				t.Errorf("ValidateRendered(%s template) error should mention %q, got: %v", key, key, err)
			}
			if strings.Contains(err.Error(), "secret_flag") {
				t.Errorf("ValidateRendered(%s template) error leaked value: %v", key, err)
			}
		}

		conn := &statGuardConn{}
		res, err := p.Execute(context.Background(), conn, args)
		if err == nil {
			t.Fatalf("Execute(%s template) expected error", key)
		}
		if res.Status != plugin.StatusFailed {
			t.Errorf("Execute(%s template) status=%v, want %v", key, res.Status, plugin.StatusFailed)
		}
		if !strings.Contains(err.Error(), key) {
			t.Errorf("Execute(%s template) error should mention %q, got: %v", key, key, err)
		}
		if strings.Contains(err.Error(), "secret_flag") {
			t.Errorf("Execute(%s template) error leaked value: %v", key, err)
		}
		if conn.sessions != 0 || conn.clients != 0 {
			t.Errorf("Execute(%s template) triggered I/O: sessions=%d clients=%d", key, conn.sessions, conn.clients)
		}
	}
}

func TestStatPlugin_InvalidArgsNoLeakZeroIO(t *testing.T) {
	p := &StatPlugin{}

	tests := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{
			name:      "missing path",
			args:      map[string]any{},
			wantField: "path",
		},
		{
			name:      "empty path",
			args:      map[string]any{"path": ""},
			wantField: "path",
		},
		{
			name:      "null path",
			args:      map[string]any{"path": nil},
			wantField: "path",
		},
		{
			name:      "non-string path int",
			args:      map[string]any{"path": 987654},
			wantField: "path",
			forbidden: "987654",
		},
		{
			name:      "non-string path bool",
			args:      map[string]any{"path": true},
			wantField: "path",
		},
		{
			name:      "non-string path slice",
			args:      map[string]any{"path": []string{"secret-slice-path"}},
			wantField: "path",
			forbidden: "secret-slice-path",
		},
		{
			name:      "relative path",
			args:      map[string]any{"path": "secret/relative/file"},
			wantField: "path",
			forbidden: "secret/relative/file",
		},
		{
			name:      "null get_checksum",
			args:      map[string]any{"path": "/tmp/a", "get_checksum": nil},
			wantField: "get_checksum",
		},
		{
			name:      "int get_checksum",
			args:      map[string]any{"path": "/tmp/a", "get_checksum": 12345},
			wantField: "get_checksum",
			forbidden: "12345",
		},
		{
			name:      "invalid string get_checksum",
			args:      map[string]any{"path": "/tmp/a", "get_checksum": "maybe_checksum"},
			wantField: "get_checksum",
			forbidden: "maybe_checksum",
		},
		{
			name:      "null get_md5",
			args:      map[string]any{"path": "/tmp/a", "get_md5": nil},
			wantField: "get_md5",
		},
		{
			name:      "int get_md5",
			args:      map[string]any{"path": "/tmp/a", "get_md5": 24680},
			wantField: "get_md5",
			forbidden: "24680",
		},
		{
			name:      "invalid string get_md5",
			args:      map[string]any{"path": "/tmp/a", "get_md5": "maybe_md5"},
			wantField: "get_md5",
			forbidden: "maybe_md5",
		},
		{
			name:      "null follow",
			args:      map[string]any{"path": "/tmp/a", "follow": nil},
			wantField: "follow",
		},
		{
			name:      "slice follow",
			args:      map[string]any{"path": "/tmp/a", "follow": []any{"secret_follow"}},
			wantField: "follow",
			forbidden: "secret_follow",
		},
		{
			name:      "invalid string follow",
			args:      map[string]any{"path": "/tmp/a", "follow": "maybe_follow"},
			wantField: "follow",
			forbidden: "maybe_follow",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := func(label string, err error) {
				t.Helper()
				if err == nil {
					t.Fatalf("%s expected error for %v", label, tc.args)
				}
				if !strings.Contains(err.Error(), tc.wantField) {
					t.Errorf("%s error should contain %q, got: %v", label, tc.wantField, err)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Errorf("%s error leaked value %q: %v", label, tc.forbidden, err)
				}
			}

			checkErr("Validate", p.Validate(tc.args))
			checkErr("ValidateRendered", p.ValidateRendered(tc.args))

			conn := &statGuardConn{}
			res, err := p.Execute(context.Background(), conn, tc.args)
			checkErr("Execute", err)
			if res.Status != plugin.StatusFailed {
				t.Errorf("Execute status=%v, want %v", res.Status, plugin.StatusFailed)
			}
			if conn.sessions != 0 || conn.clients != 0 {
				t.Errorf("Execute triggered I/O: sessions=%d clients=%d", conn.sessions, conn.clients)
			}
		})
	}
}

func TestStatPlugin_Execute_LocalModeAndRenderedPath(t *testing.T) {
	p := &StatPlugin{}
	dir := t.TempDir()
	target := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(target, []byte("hello"), 0644); err != nil {
		t.Fatalf("write sample file: %v", err)
	}

	// 合法的模板路径 + 字符串布尔参数在本地模式应正常执行。
	vs := plugin.NewVariableStore()
	vs.Set("log_path", target)
	ctx := plugin.WithLocalConnection(context.Background(), dir)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)

	res, err := p.Execute(ctx, nil, map[string]any{
		"path":         "{{.log_path}}",
		"get_checksum": "yes",
		"get_md5":      "1",
		"follow":       "false",
	})
	if err != nil {
		t.Fatalf("Execute local mode unexpected error: %v", err)
	}
	if res.Status != plugin.StatusOk {
		t.Fatalf("Execute local mode status=%v, want %v", res.Status, plugin.StatusOk)
	}
	if exists, _ := res.Data["exists"].(bool); !exists {
		t.Fatalf("expected exists=true, got data=%v", res.Data)
	}
	if _, ok := res.Data["checksum"].(string); !ok {
		t.Fatalf("expected checksum in data, got %v", res.Data)
	}
	if _, ok := res.Data["md5"].(string); !ok {
		t.Fatalf("expected md5 in data, got %v", res.Data)
	}

	// 非法参数在本地模式也应在任何文件系统访问前被拒绝。
	res, err = p.Execute(ctx, nil, map[string]any{
		"path":   target,
		"follow": "{{ .unresolved }}",
	})
	if err == nil || !strings.Contains(err.Error(), "follow") || strings.Contains(err.Error(), "unresolved") {
		t.Fatalf("expected strict follow error without value leak, got: %v", err)
	}
	if res.Status != plugin.StatusFailed {
		t.Fatalf("expected failed status, got: %v", res.Status)
	}
}
