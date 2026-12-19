package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestTransferArgumentValidation(t *testing.T) {
	p := &TransferPlugin{}
	var none plugin.WriteOutcome

	base := func(overrides map[string]any) map[string]any {
		args := map[string]any{
			"local_path":  "/tmp/local.txt",
			"remote_path": "/tmp/remote.txt",
		}
		for k, v := range overrides {
			args[k] = v
		}
		return args
	}

	// 合法静态参数在 Validate 和 ValidateRendered 中都应通过。
	validCases := []struct {
		name string
		args map[string]any
	}{
		{"minimal upload default", base(nil)},
		{"explicit upload", base(map[string]any{"direction": "upload"})},
		{"explicit download", base(map[string]any{"direction": "download"})},
		{"recursive upload gzip exclude", base(map[string]any{
			"direction":   "upload",
			"recursive":   true,
			"compression": "gzip",
			"exclude":     []string{"*.tmp"},
		})},
		{"recursive upload interface slice exclude", base(map[string]any{
			"direction":   "upload",
			"recursive":   true,
			"compression": "none",
			"exclude":     []any{"*.log"},
		})},
		{"recursive string true", base(map[string]any{"recursive": "yes"})},
		{"recursive string false", base(map[string]any{"recursive": "0"})},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate unexpected error: %v", err)
			}
			if err := p.ValidateRendered(tc.args); err != nil {
				t.Fatalf("ValidateRendered unexpected error: %v", err)
			}
		})
	}

	// 必填、类型、枚举、组合错误在 Validate、ValidateRendered 和 ExecuteWithWriteOutcome 都应拒绝，
	// 错误必须包含字段名且不回显敏感值，并在连接和文件 I/O 之前返回。
	invalidCases := []struct {
		name        string
		args        map[string]any
		field       string
		strictField string
		forbidden   string
		allowVal    bool
	}{
		{name: "nil args", args: nil, field: "local_path"},
		{name: "local_path missing", args: map[string]any{"remote_path": "/tmp/r"}, field: "local_path"},
		{name: "local_path empty", args: base(map[string]any{"local_path": ""}), field: "local_path"},
		{name: "local_path null", args: base(map[string]any{"local_path": nil}), field: "local_path"},
		{name: "local_path wrong type", args: base(map[string]any{"local_path": 12345}), field: "local_path", forbidden: "12345"},
		{name: "remote_path missing", args: map[string]any{"local_path": "/tmp/l"}, field: "remote_path"},
		{name: "remote_path empty", args: base(map[string]any{"remote_path": ""}), field: "remote_path"},
		{name: "remote_path null", args: base(map[string]any{"remote_path": nil}), field: "remote_path"},
		{name: "remote_path wrong type", args: base(map[string]any{"remote_path": true}), field: "remote_path", forbidden: "true"},
		{name: "invalid mode", args: base(map[string]any{"mode": 644}), field: "mode"},
		{name: "invalid owner", args: base(map[string]any{"owner": nil}), field: "owner"},
		{name: "invalid group", args: base(map[string]any{"group": false}), field: "group"},
		{name: "direction null", args: base(map[string]any{"direction": nil}), field: "direction"},
		{name: "direction wrong type", args: base(map[string]any{"direction": 42}), field: "direction", forbidden: "42"},
		{name: "direction empty", args: base(map[string]any{"direction": ""}), field: "direction"},
		{name: "direction invalid enum", args: base(map[string]any{"direction": "secret-sync"}), field: "direction", forbidden: "secret-sync"},
		{name: "recursive null", args: base(map[string]any{"recursive": nil}), field: "recursive"},
		{name: "recursive wrong type", args: base(map[string]any{"recursive": 99}), field: "recursive", forbidden: "99"},
		{name: "recursive invalid string", args: base(map[string]any{"recursive": "secret-maybe"}), field: "recursive", forbidden: "secret-maybe"},
		{name: "compression null", args: base(map[string]any{"compression": nil}), field: "compression"},
		{name: "compression wrong type", args: base(map[string]any{"compression": 7}), field: "compression", forbidden: "7"},
		{name: "compression empty", args: base(map[string]any{"compression": ""}), field: "compression"},
		{name: "compression invalid enum", args: base(map[string]any{"compression": "secret-zstd"}), field: "compression", forbidden: "secret-zstd"},
		{name: "exclude null", args: base(map[string]any{"recursive": true, "exclude": nil}), field: "exclude"},
		{name: "exclude wrong type string", args: base(map[string]any{"recursive": true, "exclude": "secret-pattern"}), field: "exclude", forbidden: "secret-pattern"},
		{name: "exclude wrong type non-recursive", args: base(map[string]any{"recursive": false, "exclude": "secret-pattern"}), field: "exclude", forbidden: "secret-pattern"},
		{name: "exclude wrong type templated recursive", args: base(map[string]any{"recursive": "{{ is_rec }}", "exclude": "secret-pattern"}), field: "exclude", strictField: "recursive", forbidden: "secret-pattern"},
		{name: "recursive download", args: base(map[string]any{"direction": "download", "recursive": true}), field: "recursive"},
		{name: "exclude without recursive", args: base(map[string]any{"recursive": false, "exclude": []string{"*.tmp"}}), field: "exclude", forbidden: "*.tmp"},
		{name: "empty exclude without recursive", args: base(map[string]any{"recursive": false, "exclude": []string{}}), field: "exclude"},
		{name: "gzip without recursive", args: base(map[string]any{"recursive": false, "compression": "gzip"}), field: "compression"},
		{name: "gzip with recursive download", args: base(map[string]any{"direction": "download", "recursive": true, "compression": "gzip"}), field: "recursive"},
		{name: "exclude with recursive download", args: base(map[string]any{"direction": "download", "recursive": true, "exclude": []string{"*.tmp"}}), field: "recursive", forbidden: "*.tmp"},

		// 静态校验仅延迟真正依赖模板的检查。
		{name: "direction template deferred", args: base(map[string]any{"direction": "{{ dir_secret }}"}), field: "direction", forbidden: "dir_secret", allowVal: true},
		{name: "direction template with recursive gzip exclude", args: base(map[string]any{
			"direction":   "{{ dir_secret }}",
			"recursive":   true,
			"compression": "gzip",
			"exclude":     []string{"*.tmp"},
		}), field: "direction", forbidden: "dir_secret", allowVal: true},
		{name: "direction template still checks exclude without recursive", args: base(map[string]any{
			"direction": "{{ dir_secret }}",
			"recursive": false,
			"exclude":   []string{"*.tmp"},
		}), field: "exclude", strictField: "direction", forbidden: "dir_secret"},
		{name: "direction template still checks gzip without recursive", args: base(map[string]any{
			"direction":   "{{ dir_secret }}",
			"recursive":   false,
			"compression": "gzip",
		}), field: "compression", strictField: "direction", forbidden: "dir_secret"},
		{name: "download gzip despite deferred recursive", args: base(map[string]any{"direction": "download", "compression": "gzip", "recursive": "{{ rec }}"}), field: "compression", strictField: "recursive"},
		{name: "download exclude despite deferred recursive", args: base(map[string]any{"direction": "download", "exclude": []any{"tmp"}, "recursive": "{{ rec }}"}), field: "exclude", strictField: "recursive"},
		{name: "recursive template deferred", args: base(map[string]any{"recursive": "{{ rec_secret }}"}), field: "recursive", forbidden: "rec_secret", allowVal: true},
		{name: "recursive template with download deferred", args: base(map[string]any{"direction": "download", "recursive": "{{ rec_secret }}"}), field: "recursive", forbidden: "rec_secret", allowVal: true},
		{name: "recursive template with gzip deferred", args: base(map[string]any{"recursive": "{{ rec_secret }}", "compression": "gzip"}), field: "compression", strictField: "recursive", forbidden: "rec_secret", allowVal: true},
		{name: "recursive template still checks bad compression", args: base(map[string]any{"recursive": "{{ rec_secret }}", "compression": "bad-secret"}), field: "compression", strictField: "recursive", forbidden: "bad-secret"},
		{name: "recursive template still checks bad direction", args: base(map[string]any{"recursive": "{{ rec_secret }}", "direction": "bad-secret"}), field: "direction", forbidden: "bad-secret"},
		{name: "compression template deferred with recursive", args: base(map[string]any{"recursive": true, "compression": "{{ comp_secret }}"}), field: "compression", forbidden: "comp_secret", allowVal: true},
		{name: "compression template deferred without recursive", args: base(map[string]any{"recursive": false, "compression": "{{ comp_secret }}"}), field: "compression", forbidden: "comp_secret", allowVal: true},
		{name: "compression template still checks exclude without recursive", args: base(map[string]any{
			"recursive":   false,
			"compression": "{{ comp_secret }}",
			"exclude":     []string{"*.tmp"},
		}), field: "exclude", strictField: "compression", forbidden: "comp_secret"},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			valErr := p.Validate(tc.args)
			if tc.allowVal {
				if valErr != nil {
					t.Fatalf("Validate unexpected error: %v", valErr)
				}
			} else {
				if valErr == nil || !strings.Contains(valErr.Error(), tc.field) {
					t.Fatalf("Validate err=%v, want field %q", valErr, tc.field)
				}
				if tc.forbidden != "" && strings.Contains(valErr.Error(), tc.forbidden) {
					t.Fatalf("Validate err leaked value %q: %v", tc.forbidden, valErr)
				}
			}

			strictField := tc.strictField
			if strictField == "" {
				strictField = tc.field
			}

			// ValidateRendered 始终严格拒绝。
			renderedErr := p.ValidateRendered(tc.args)
			if renderedErr == nil || !strings.Contains(renderedErr.Error(), strictField) {
				t.Fatalf("ValidateRendered err=%v, want field %q", renderedErr, strictField)
			}
			if tc.forbidden != "" && strings.Contains(renderedErr.Error(), tc.forbidden) {
				t.Fatalf("ValidateRendered err leaked value %q: %v", tc.forbidden, renderedErr)
			}

			// ExecuteWithWriteOutcome 使用 nil 连接，确认在任何连接与文件 I/O 前失败。
			tmpDir := t.TempDir()
			destPath := filepath.Join(tmpDir, "out.txt")
			execArgs := tc.args
			if tc.args != nil && tc.field != "local_path" {
				execArgs = make(map[string]any, len(tc.args))
				for k, v := range tc.args {
					execArgs[k] = v
				}
				execArgs["local_path"] = destPath
			}
			res, w, err := p.ExecuteWithWriteOutcome(t.Context(), nil, execArgs)
			if res.Status != plugin.StatusFailed || w != none || err == nil || !strings.Contains(err.Error(), strictField) {
				t.Fatalf("ExecuteWithWriteOutcome: res=%+v writes=%+v err=%v, want failed with field %q", res, w, err, strictField)
			}
			if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("ExecuteWithWriteOutcome err leaked value %q: %v", tc.forbidden, err)
			}
			if _, statErr := os.Stat(destPath); !os.IsNotExist(statErr) {
				t.Fatalf("ExecuteWithWriteOutcome created local path: %v", statErr)
			}
		})
	}
}
