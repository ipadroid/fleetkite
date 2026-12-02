package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func withDiffMode(ctx context.Context, diff bool) context.Context {
	return context.WithValue(ctx, plugin.ContextKeyDiffMode, diff)
}

func TestLineInFilePlugin_Validate(t *testing.T) {
	p := &LineInFilePlugin{}

	// 缺少 path
	if err := p.Validate(map[string]interface{}{"line": "foo"}); err == nil {
		t.Error("expected error for missing path")
	}

	// present 缺少 line
	if err := p.Validate(map[string]interface{}{"path": "/etc/sysctl.conf"}); err == nil {
		t.Error("expected error for missing line in present state")
	}

	// absent 无需 line
	if err := p.Validate(map[string]interface{}{"path": "/etc/sysctl.conf", "state": "absent"}); err != nil {
		t.Errorf("expected no error for absent state: %v", err)
	}

	// 非法 state
	if err := p.Validate(map[string]interface{}{"path": "/etc/sysctl.conf", "state": "unknown"}); err == nil {
		t.Error("expected error for invalid state")
	}
}

func TestLineInFile_Process(t *testing.T) {
	sample := "server_name example.com;\nport = 80;\nworker_processes 4;\n"

	t.Run("Line already present returns changed=false", func(t *testing.T) {
		_, changed, msg, err := processLineInFile(sample, "port = 80;", `^port\s*=`, "", "", "present")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if changed {
			t.Error("expected changed=false for existing line")
		}
		if !strings.Contains(msg, "already present") {
			t.Errorf("unexpected message: %s", msg)
		}
	})

	t.Run("Replace matching line with regexp", func(t *testing.T) {
		newContent, changed, msg, err := processLineInFile(sample, "port = 8080;", `^port\s*=.*`, "", "", "present")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !changed {
			t.Error("expected changed=true")
		}
		if !strings.Contains(newContent, "port = 8080;") {
			t.Errorf("new line not found in: %s", newContent)
		}
		if strings.Contains(newContent, "port = 80;") {
			t.Errorf("old line should be replaced: %s", newContent)
		}
		if !strings.Contains(msg, "Replaced line") {
			t.Errorf("unexpected message: %s", msg)
		}
	})

	t.Run("Append to end when regexp not matched", func(t *testing.T) {
		newContent, changed, _, err := processLineInFile(sample, "keepalive_timeout 65;", `^keepalive`, "", "", "present")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !changed {
			t.Error("expected changed=true")
		}
		lines := strings.Split(strings.TrimSpace(newContent), "\n")
		if lines[len(lines)-1] != "keepalive_timeout 65;" {
			t.Errorf("expected appended to end, got last line: %s", lines[len(lines)-1])
		}
	})

	t.Run("Insert at BOF", func(t *testing.T) {
		newContent, changed, _, err := processLineInFile(sample, "# Global Config Header", "", "", "BOF", "present")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !changed {
			t.Error("expected changed=true")
		}
		lines := strings.Split(strings.TrimSpace(newContent), "\n")
		if lines[0] != "# Global Config Header" {
			t.Errorf("expected first line to be header, got: %s", lines[0])
		}
	})

	t.Run("Insert after regex", func(t *testing.T) {
		newContent, changed, _, err := processLineInFile(sample, "ssl_protocols TLSv1.2 TLSv1.3;", "", `^server_name`, "", "present")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !changed {
			t.Error("expected changed=true")
		}
		lines := strings.Split(strings.TrimSpace(newContent), "\n")
		if len(lines) < 2 || lines[1] != "ssl_protocols TLSv1.2 TLSv1.3;" {
			t.Errorf("expected line inserted after server_name, got lines: %v", lines)
		}
	})

	t.Run("State absent removes matching line", func(t *testing.T) {
		newContent, changed, msg, err := processLineInFile(sample, "", `^port\s*=.*`, "", "", "absent")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !changed {
			t.Error("expected changed=true")
		}
		if strings.Contains(newContent, "port = 80;") {
			t.Errorf("port line should be removed from: %s", newContent)
		}
		if !strings.Contains(msg, "Removed 1 matching line") {
			t.Errorf("unexpected message: %s", msg)
		}
	})

	t.Run("State absent with no match returns changed=false", func(t *testing.T) {
		_, changed, msg, err := processLineInFile(sample, "", `^non_existent_key`, "", "", "absent")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if changed {
			t.Error("expected changed=false")
		}
		if !strings.Contains(msg, "already absent") {
			t.Errorf("unexpected message: %s", msg)
		}
	})
}

func TestLineInFile_CheckModeAndDiff(t *testing.T) {
	p := &LineInFilePlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -f") {
			return "", "", 0 // 文件存在
		}
		if strings.Contains(cmd, "cat") {
			return "vm.max_map_count = 65530\n", "", 0
		}
		return "", "", 0
	})

	ctx := withCheckMode(context.Background(), true)
	ctx = withDiffMode(ctx, true)

	res, err := p.Execute(ctx, conn, map[string]interface{}{
		"path":   "/etc/sysctl.conf",
		"regexp": `^vm\.max_map_count`,
		"line":   "vm.max_map_count = 262144",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusChanged {
		t.Errorf("expected StatusChanged, got: %v", res.Status)
	}

	if !strings.Contains(res.Msg, "[check mode]") {
		t.Errorf("expected [check mode] message, got: %s", res.Msg)
	}

	// 确认 diff 输出存在且格式正确
	diff, ok := res.Data["diff"].(string)
	if !ok || diff == "" {
		t.Fatalf("expected diff data in result, got: %v", res.Data)
	}

	if !strings.Contains(diff, "-vm.max_map_count = 65530") || !strings.Contains(diff, "+vm.max_map_count = 262144") {
		t.Errorf("diff content unexpected:\n%s", diff)
	}

	// 确认 check mode 没有写回文件
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "cat >") || strings.Contains(cmd, "mv -f") {
			t.Errorf("check mode must not write file: %s", cmd)
		}
	}
}
