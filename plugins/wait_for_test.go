package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

// waitForNoIOConn 用于断言参数校验失败时不会发生任何 SSH 连接或会话 I/O。
type waitForNoIOConn struct {
	t *testing.T
}

func (c *waitForNoIOConn) Address() string {
	c.t.Helper()
	c.t.Fatal("unexpected Address() call during argument validation")
	return ""
}
func (c *waitForNoIOConn) NewSession() (*ssh.Session, error) {
	c.t.Helper()
	c.t.Fatal("unexpected NewSession() call during argument validation")
	return nil, errors.New("unexpected NewSession")
}
func (c *waitForNoIOConn) GetClient() *ssh.Client {
	c.t.Helper()
	c.t.Fatal("unexpected GetClient() call during argument validation")
	return nil
}
func (c *waitForNoIOConn) IsAlive() bool {
	c.t.Helper()
	c.t.Fatal("unexpected IsAlive() call during argument validation")
	return false
}

func TestWaitForPlugin_Name(t *testing.T) {
	p := &WaitForPlugin{}
	if p.Name() != "wait_for" {
		t.Errorf("Expected name 'wait_for', got '%s'", p.Name())
	}
}

func TestWaitForPlugin_Validate(t *testing.T) {
	p := &WaitForPlugin{}

	// Test with no required parameters
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Error("Should require at least one of port, path, or host")
	}

	// Test with port
	err = p.Validate(map[string]interface{}{"port": 8080})
	if err != nil {
		t.Errorf("Valid port should pass, got error: %v", err)
	}

	// Test with path
	err = p.Validate(map[string]interface{}{"path": "/tmp/test"})
	if err != nil {
		t.Errorf("Valid path should pass, got error: %v", err)
	}

	// Test with host
	err = p.Validate(map[string]interface{}{"host": "example.com"})
	if err != nil {
		t.Errorf("Valid host should pass, got error: %v", err)
	}

	// Test with negative timeout
	err = p.Validate(map[string]interface{}{"port": 8080, "timeout": -1})
	if err == nil {
		t.Error("Negative timeout should fail validation")
	}

	// Test with zero timeout (should be valid)
	err = p.Validate(map[string]interface{}{"port": 8080, "timeout": 0})
	if err != nil {
		t.Errorf("Zero timeout should be valid, got error: %v", err)
	}
}

func TestWaitForPlugin_Validate_WithVariables(t *testing.T) {
	p := &WaitForPlugin{}

	// Test with variable in path
	err := p.Validate(map[string]interface{}{
		"path":    "{{.log_path}}",
		"timeout": 60,
	})
	if err != nil {
		t.Errorf("Path with variable should be valid, got error: %v", err)
	}
}

func TestWaitForPlugin_ValidateValidBoundaries(t *testing.T) {
	p := &WaitForPlugin{}

	cases := []struct {
		name string
		args map[string]any
	}{
		{"host_only_without_port", map[string]any{"host": "127.0.0.1"}},
		{"path_only_without_port", map[string]any{"path": "/tmp/ready"}},
		{"port_min", map[string]any{"port": 1}},
		{"port_max", map[string]any{"port": 65535}},
		{"port_string", map[string]any{"port": "8080"}},
		{"port_json_number", map[string]any{"port": json.Number("443")}},
		{"port_float_integer", map[string]any{"port": float64(22)}},
		{"timeout_zero_int", map[string]any{"port": 80, "timeout": 0}},
		{"timeout_zero_string", map[string]any{"port": 80, "timeout": "0"}},
		{"timeout_max", map[string]any{"port": 80, "timeout": maxArgumentSeconds}},
		{"delay_zero_int", map[string]any{"port": 80, "delay": 0}},
		{"delay_zero_string", map[string]any{"port": 80, "delay": "0"}},
		{"delay_max", map[string]any{"port": 80, "delay": maxArgumentSeconds}},
		{"state_started", map[string]any{"port": 80, "state": "started"}},
		{"state_stopped", map[string]any{"port": 80, "state": "stopped"}},
		{"state_present", map[string]any{"path": "/tmp/a", "state": "present"}},
		{"state_absent", map[string]any{"path": "/tmp/a", "state": "absent"}},
		{"valid_regexes", map[string]any{"path": "/tmp/a", "search_regex": "^ok$", "exclude_regex": "err[0-9]+"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate(%v) unexpected error: %v", tc.args, err)
			}
			if err := p.ValidateRendered(tc.args); err != nil {
				t.Fatalf("ValidateRendered(%v) unexpected error: %v", tc.args, err)
			}
		})
	}
}

func TestWaitForPlugin_RejectsInvalidFieldsWithoutIO(t *testing.T) {
	p := &WaitForPlugin{}
	overflow := uint64(maxArgumentSeconds) + 1

	cases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{"missing_target", map[string]any{}, "port, path, or host", ""},
		{"empty_host_and_path", map[string]any{"host": "", "path": ""}, "port, path, or host", ""},
		{"path_non_string", map[string]any{"path": 123}, "path", ""},
		{"path_nil", map[string]any{"path": nil}, "path", ""},
		{"host_non_string", map[string]any{"host": true}, "host", ""},
		{"host_nil", map[string]any{"host": nil}, "host", ""},
		{"port_zero_int", map[string]any{"port": 0, "host": "127.0.0.1"}, "port", ""},
		{"port_zero_string", map[string]any{"port": "0"}, "port", ""},
		{"port_zero_json", map[string]any{"port": json.Number("0")}, "port", ""},
		{"port_too_large", map[string]any{"port": 65536}, "port", "65536"},
		{"port_too_large_string", map[string]any{"port": "70000"}, "port", "70000"},
		{"port_negative", map[string]any{"port": -1}, "port", ""},
		{"port_float_fraction", map[string]any{"port": 80.5}, "port", "80.5"},
		{"port_json_fraction", map[string]any{"port": json.Number("80.5")}, "port", "80.5"},
		{"port_bool", map[string]any{"port": true}, "port", ""},
		{"port_nil", map[string]any{"port": nil, "host": "127.0.0.1"}, "port", ""},
		{"port_non_numeric_string", map[string]any{"port": "http_secret"}, "port", "http_secret"},
		{"port_empty_string", map[string]any{"port": ""}, "port", ""},
		{"timeout_negative", map[string]any{"port": 80, "timeout": -1}, "timeout", ""},
		{"timeout_negative_string", map[string]any{"port": 80, "timeout": "-5"}, "timeout", "-5"},
		{"timeout_float_fraction", map[string]any{"port": 80, "timeout": 1.5}, "timeout", "1.5"},
		{"timeout_json_fraction", map[string]any{"port": 80, "timeout": json.Number("1.5")}, "timeout", "1.5"},
		{"timeout_bool", map[string]any{"port": 80, "timeout": true}, "timeout", ""},
		{"timeout_nil", map[string]any{"port": 80, "timeout": nil}, "timeout", ""},
		{"timeout_text", map[string]any{"port": 80, "timeout": "ten_secret"}, "timeout", "ten_secret"},
		{"timeout_overflow_uint", map[string]any{"port": 80, "timeout": overflow}, "timeout", ""},
		{"timeout_overflow_text", map[string]any{"port": 80, "timeout": "99999999999999999999999999"}, "timeout", "99999999999999999999999999"},
		{"delay_negative", map[string]any{"port": 80, "delay": -1}, "delay", ""},
		{"delay_negative_string", map[string]any{"port": 80, "delay": "-5"}, "delay", "-5"},
		{"delay_float_fraction", map[string]any{"port": 80, "delay": 2.5}, "delay", "2.5"},
		{"delay_json_fraction", map[string]any{"port": 80, "delay": json.Number("2.5")}, "delay", "2.5"},
		{"delay_bool", map[string]any{"port": 80, "delay": false}, "delay", ""},
		{"delay_nil", map[string]any{"port": 80, "delay": nil}, "delay", ""},
		{"delay_text", map[string]any{"port": 80, "delay": "slow_secret"}, "delay", "slow_secret"},
		{"delay_overflow_uint", map[string]any{"port": 80, "delay": overflow}, "delay", ""},
		{"state_non_string", map[string]any{"port": 80, "state": 123}, "state", ""},
		{"state_nil", map[string]any{"port": 80, "state": nil}, "state", ""},
		{"state_invalid_enum", map[string]any{"port": 80, "state": "running_secret_value"}, "state", "running_secret_value"},
		{"search_regex_non_string", map[string]any{"path": "/tmp/a", "search_regex": 42}, "search_regex", ""},
		{"search_regex_invalid", map[string]any{"path": "/tmp/a", "search_regex": "[unclosed_secret"}, "search_regex", "unclosed_secret"},
		{"exclude_regex_non_string", map[string]any{"path": "/tmp/a", "exclude_regex": false}, "exclude_regex", ""},
		{"exclude_regex_invalid", map[string]any{"path": "/tmp/a", "exclude_regex": "(unclosed_secret"}, "exclude_regex", "unclosed_secret"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := &waitForNoIOConn{t: t}
			res, execErr := p.Execute(t.Context(), conn, tc.args)
			if res.Status != plugin.StatusFailed {
				t.Fatalf("Execute status=%v, want %v", res.Status, plugin.StatusFailed)
			}
			checks := []struct {
				stage string
				err   error
			}{
				{"Validate", p.Validate(tc.args)},
				{"ValidateRendered", p.ValidateRendered(tc.args)},
				{"Execute", execErr},
			}
			for _, check := range checks {
				if check.err == nil {
					t.Fatalf("%s expected error for %v", check.stage, tc.args)
				}
				msg := check.err.Error()
				if tc.wantField != "" && !strings.Contains(msg, tc.wantField) {
					t.Fatalf("%s err=%q missing field %q", check.stage, msg, tc.wantField)
				}
				if tc.forbidden != "" && strings.Contains(msg, tc.forbidden) {
					t.Fatalf("%s err=%q leaked value %q", check.stage, msg, tc.forbidden)
				}
			}
		})
	}
}

func TestWaitForPlugin_TemplatesAllowedStaticRejectedRendered(t *testing.T) {
	p := &WaitForPlugin{}

	cases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{"templated_port_only", map[string]any{"port": "{{.svc_port}}"}, "port", "svc_port"},
		{"templated_timeout", map[string]any{"port": 80, "timeout": "{{.wait_timeout}}"}, "timeout", "wait_timeout"},
		{"templated_delay", map[string]any{"port": 80, "delay": "{{.wait_delay}}"}, "delay", "wait_delay"},
		{"templated_state", map[string]any{"port": 80, "state": "{{.wait_state}}"}, "state", "wait_state"},
		{"templated_invalid_search_regex", map[string]any{"path": "/tmp/a", "search_regex": "{{.search_expr}[bad"}, "search_regex", "search_expr"},
		{"templated_invalid_exclude_regex", map[string]any{"path": "/tmp/a", "exclude_regex": "{{.exclude_expr}[bad"}, "exclude_regex", "exclude_expr"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := &waitForNoIOConn{t: t}
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate(%v) should allow template, got: %v", tc.args, err)
			}
			renErr := p.ValidateRendered(tc.args)
			res, execErr := p.Execute(context.Background(), conn, tc.args)
			if res.Status != plugin.StatusFailed {
				t.Fatalf("Execute status=%v, want %v", res.Status, plugin.StatusFailed)
			}
			for _, check := range []struct {
				stage string
				err   error
			}{
				{"ValidateRendered", renErr},
				{"Execute", execErr},
			} {
				if check.err == nil {
					t.Fatalf("%s expected error for unresolved template %v", check.stage, tc.args)
				}
				msg := check.err.Error()
				if !strings.Contains(msg, tc.wantField) {
					t.Fatalf("%s err=%q missing field %q", check.stage, msg, tc.wantField)
				}
				if strings.Contains(msg, tc.forbidden) {
					t.Fatalf("%s err=%q leaked template value %q", check.stage, msg, tc.forbidden)
				}
			}
		})
	}

	// 合法的字面正则表达式包含花括号时，ValidateRendered 不应误杀。
	if err := p.ValidateRendered(map[string]any{"path": "/tmp/a", "search_regex": "{{.literal}}"}); err != nil {
		t.Fatalf("ValidateRendered should allow syntactically valid literal regex, got: %v", err)
	}

	// 即使 port 是模板，其他非法字段在 Validate 阶段也必须被拒绝。
	if err := p.Validate(map[string]any{"port": "{{.svc_port}}", "state": "invalid"}); err == nil {
		t.Fatal("Validate should still reject invalid state when port is templated")
	}
}

func TestWaitForPlugin_LocalPollingAndCancel(t *testing.T) {
	p := &WaitForPlugin{}
	conn := &waitForNoIOConn{t: t}
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready.txt")
	missingFile := filepath.Join(dir, "missing.txt")
	if err := os.WriteFile(readyFile, []byte("service ready\n"), 0o600); err != nil {
		t.Fatalf("write ready file: %v", err)
	}
	localCtx := plugin.WithLocalConnection(context.Background(), dir)

	res, err := p.Execute(localCtx, conn, map[string]any{
		"path":          readyFile,
		"state":         "present",
		"search_regex":  "ready",
		"exclude_regex": "fatal",
		"timeout":       0,
	})
	if err != nil || res.Status != plugin.StatusOk {
		t.Fatalf("expected present+search match ok, got status=%v err=%v", res.Status, err)
	}

	res, err = p.Execute(localCtx, conn, map[string]any{
		"path":          readyFile,
		"state":         "present",
		"exclude_regex": "ready",
		"timeout":       0,
	})
	if err == nil || res.Status != plugin.StatusFailed {
		t.Fatalf("expected exclude match failure with timeout=0, got status=%v err=%v", res.Status, err)
	}

	res, err = p.Execute(localCtx, conn, map[string]any{
		"path":    missingFile,
		"state":   "absent",
		"timeout": 0,
	})
	if err != nil || res.Status != plugin.StatusOk {
		t.Fatalf("expected absent ok, got status=%v err=%v", res.Status, err)
	}

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		time.AfterFunc(time.Second, cancel)
		result, err := p.Execute(ctx, &waitForNoIOConn{t: t}, map[string]any{"path": missingFile, "delay": 10})
		if !errors.Is(err, context.Canceled) || result.Status != plugin.StatusFailed || time.Since(start) != time.Second {
			t.Fatalf("cancellation during delay: result=%v err=%v elapsed=%v", result, err, time.Since(start))
		}
	})

	// 已取消的上下文在 delay=0 时也应立即返回取消错误且零 I/O。
	doneCtx, doneCancel := context.WithCancel(context.Background())
	doneCancel()
	res, err = p.Execute(doneCtx, conn, map[string]any{
		"port":    8080,
		"timeout": 5,
	})
	if !errors.Is(err, context.Canceled) || res.Status != plugin.StatusFailed {
		t.Fatalf("expected context canceled immediately, got status=%v err=%v", res.Status, err)
	}
}

func TestWaitForPluginMissingForwarder(t *testing.T) {
	for _, conn := range []plugin.ServerConnection{nil, plugin.NewSSHAdapter(nil)} {
		result, err := (&WaitForPlugin{}).Execute(t.Context(), conn, map[string]any{"port": 80, "state": "stopped", "timeout": 0})
		if err == nil || result.Status != plugin.StatusFailed {
			t.Fatalf("missing transport mistaken for a stopped port: %v, %v", result, err)
		}
	}
}

func TestWaitForPluginFileProbe(t *testing.T) {
	for _, tc := range []struct {
		name, stdout           string
		read, present, invalid bool
	}{
		{"missing", "ABSENT\n", false, false, false},
		{"exists", "PRESENT\n", false, true, false},
		{"empty", "", false, false, true},
		{"noise", "ABSENT\nnoise", false, false, true},
		{"unexpected body", "PRESENT\nbody", false, false, true},
		{"content", "PRESENT\nbody", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, cmds := newMockSSHServer(t, func(string) (string, string, int) { return tc.stdout, "diagnostic", 0 })
			present, body, err := waitForFile(t.Context(), conn, "/tmp/example", tc.read)
			if present != tc.present || (err != nil) != tc.invalid || (tc.read && body != "body") {
				t.Fatalf("present=%v body=%q err=%v", present, body, err)
			}
			if len(*cmds) != 1 || strings.Contains((*cmds)[0], "head -c") != tc.read || strings.Contains((*cmds)[0], "test -f") != tc.read {
				t.Fatalf("unexpected probe: %v", *cmds)
			}
		})
	}
}
