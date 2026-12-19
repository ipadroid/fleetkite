package plugins

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

type countingExpectConn struct {
	sessions atomic.Int32
}

func (c *countingExpectConn) NewSession() (*ssh.Session, error) {
	c.sessions.Add(1)
	return nil, errors.New("unexpected NewSession call")
}

func (c *countingExpectConn) IsAlive() bool { return true }
func (c *countingExpectConn) Address() string {
	return "127.0.0.1:0"
}
func (c *countingExpectConn) GetClient() *ssh.Client { return nil }

func TestExpectPlugin_Name(t *testing.T) {
	p := &ExpectPlugin{}
	if p.Name() != "expect" {
		t.Errorf("Expected name 'expect', got '%s'", p.Name())
	}
	var _ plugin.WriteAwarePlugin = p
	var _ plugin.RenderedValidator = p
	if plugin.SupportsCheckMode(p) {
		t.Error("expect plugin must not declare SupportsCheckMode")
	}
}

func TestExpectPlugin_Validate(t *testing.T) {
	p := &ExpectPlugin{}

	validCases := []map[string]any{
		{
			"command":   "sudo whoami",
			"responses": map[string]any{},
		},
		{
			"command": "sudo whoami",
			"responses": map[string]any{
				"\\[Pp\\]assword:": "mypassword",
			},
		},
		{
			"command":    "sudo whoami",
			"responses":  map[string]any{"password:": "pass"},
			"timeout":    30,
			"end_prompt": "#\\s*$",
			"chdir":      "/tmp",
			"output_var": "output",
		},
		{
			"command":   "sudo whoami",
			"responses": map[string]any{"password:": "pass"},
			"timeout":   "45",
		},
	}
	for _, tc := range validCases {
		if err := p.Validate(tc); err != nil {
			t.Errorf("Validate(%v) unexpected error: %v", tc, err)
		}
		if err := p.ValidateRendered(tc); err != nil {
			t.Errorf("ValidateRendered(%v) unexpected error: %v", tc, err)
		}
	}
}

func TestExpectPlugin_Validate_WithOptionalParams(t *testing.T) {
	p := &ExpectPlugin{}

	err := p.Validate(map[string]interface{}{
		"command":    "sudo whoami",
		"responses":  map[string]interface{}{"password:": "pass"},
		"timeout":    30,
		"end_prompt": "#\\s*$",
		"chdir":      "/tmp",
		"output_var": "output",
	})

	if err != nil {
		t.Errorf("All valid params should pass, got error: %v", err)
	}
}

func TestExpectPlugin_InvalidArgsZeroIOAndNoLeak(t *testing.T) {
	p := &ExpectPlugin{}
	const secret = "super-secret-value-xyz"
	var typedNilResponses map[string]any

	cases := []struct {
		name  string
		args  map[string]any
		field string
	}{
		{
			name:  "missing command",
			args:  map[string]any{"responses": map[string]any{}},
			field: "command",
		},
		{
			name:  "empty command",
			args:  map[string]any{"command": "", "responses": map[string]any{}},
			field: "command",
		},
		{
			name:  "non-string command",
			args:  map[string]any{"command": 12345, "responses": map[string]any{}},
			field: "command",
		},
		{
			name:  "missing responses",
			args:  map[string]any{"command": "echo ok"},
			field: "responses",
		},
		{
			name:  "non-map responses",
			args:  map[string]any{"command": "echo ok", "responses": secret},
			field: "responses",
		},
		{
			name:  "nil responses",
			args:  map[string]any{"command": "echo ok", "responses": nil},
			field: "responses",
		},
		{
			name:  "typed nil responses",
			args:  map[string]any{"command": "echo ok", "responses": typedNilResponses},
			field: "responses",
		},
		{
			name:  "non-string response value",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{"prompt:": 42}},
			field: "responses",
		},
		{
			name:  "invalid static prompt regex",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{"[unclosed-" + secret: "val"}},
			field: "responses",
		},
		{
			name:  "non-string end_prompt",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "end_prompt": true},
			field: "end_prompt",
		},
		{
			name:  "invalid static end_prompt regex",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "end_prompt": "[unclosed-" + secret},
			field: "end_prompt",
		},
		{
			name:  "non-string chdir",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "chdir": 99},
			field: "chdir",
		},
		{
			name:  "non-string output_var",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "output_var": []string{secret}},
			field: "output_var",
		},
		{
			name:  "timeout zero",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": 0},
			field: "timeout",
		},
		{
			name:  "timeout negative",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": -5},
			field: "timeout",
		},
		{
			name:  "timeout float fraction",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": 1.5},
			field: "timeout",
		},
		{
			name:  "timeout bool",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": true},
			field: "timeout",
		},
		{
			name:  "timeout non-numeric string",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": secret},
			field: "timeout",
		},
		{
			name:  "timeout overflows duration",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": "9223372037"},
			field: "timeout",
		},
		{
			name:  "timeout overflows uint64",
			args:  map[string]any{"command": "echo ok", "responses": map[string]any{}, "timeout": "99999999999999999999999"},
			field: "timeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, check := range []struct {
				label string
				err   error
			}{
				{"Validate", p.Validate(tc.args)},
				{"ValidateRendered", p.ValidateRendered(tc.args)},
			} {
				if check.err == nil {
					t.Fatalf("%s expected error for field %q, got nil", check.label, tc.field)
				}
				if !strings.Contains(check.err.Error(), tc.field) {
					t.Errorf("%s error %q does not mention field %q", check.label, check.err.Error(), tc.field)
				}
				if strings.Contains(check.err.Error(), secret) {
					t.Errorf("%s error leaked value: %q", check.label, check.err.Error())
				}
			}

			conn := &countingExpectConn{}
			res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, tc.args)
			if err == nil || res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("ExecuteWithWriteOutcome got res=%+v writes=%+v err=%v, want failed with zero writes", res, writes, err)
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Errorf("ExecuteWithWriteOutcome error %q does not mention field %q", err.Error(), tc.field)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("ExecuteWithWriteOutcome error leaked value: %q", err.Error())
			}
			if got := conn.sessions.Load(); got != 0 {
				t.Errorf("expected 0 session calls, got %d", got)
			}
		})
	}
}

func TestExpectPlugin_TemplatesAndRenderedValidation(t *testing.T) {
	p := &ExpectPlugin{}

	templatedArgs := map[string]any{
		"command":    "echo {{ .cmd }}",
		"responses":  map[string]any{"{{ .prompt }}": "{{ .secret_answer }}"},
		"end_prompt": "{{ .end_re }}",
		"timeout":    "{{ .wait_sec }}",
		"chdir":      "{{ .work_dir }}",
		"output_var": "expect_out",
	}

	// 静态 Validate 允许包含模板的字段。
	if err := p.Validate(templatedArgs); err != nil {
		t.Fatalf("Validate should allow templates, got: %v", err)
	}
	// ValidateRendered 必须拒绝未解析的 timeout 模板。
	if err := p.ValidateRendered(templatedArgs); err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("ValidateRendered expected timeout error, got: %v", err)
	}

	// 直接调用 Execute 且模板未解析时，必须在建连前失败且零 I/O。
	conn := &countingExpectConn{}
	res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, templatedArgs)
	if err == nil || res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("unresolved Execute got res=%+v writes=%+v err=%v", res, writes, err)
	}
	if conn.sessions.Load() != 0 {
		t.Fatalf("expected 0 session calls for unresolved template, got %d", conn.sessions.Load())
	}

	// 模板渲染成非法正则时必须在建连前失败，且不泄露渲染后的值。
	badPromptSecret := "[bad-regex-secret"
	vsBad := plugin.NewVariableStore()
	vsBad.Set("bad_re", badPromptSecret)
	ctxBad := context.WithValue(t.Context(), plugin.ContextKeyVars, vsBad)
	badPromptArgs := map[string]any{
		"command":   "echo ok",
		"responses": map[string]any{"{{ .bad_re }}": "pw"},
	}
	if err := p.Validate(badPromptArgs); err != nil {
		t.Fatalf("Validate should allow templated prompt key, got: %v", err)
	}
	connBad := &countingExpectConn{}
	_, writes, err = p.ExecuteWithWriteOutcome(ctxBad, connBad, badPromptArgs)
	if err == nil || !strings.Contains(err.Error(), "responses") || strings.Contains(err.Error(), badPromptSecret) {
		t.Fatalf("expected field-only responses regex error without leak, got: %v", err)
	}
	if writes != (plugin.WriteOutcome{}) || connBad.sessions.Load() != 0 {
		t.Fatalf("expected zero writes and zero sessions, got writes=%+v sessions=%d", writes, connBad.sessions.Load())
	}
}

func TestExpectPlugin_CheckMode(t *testing.T) {
	p := &ExpectPlugin{}
	conn := &countingExpectConn{}
	ctx := context.WithValue(t.Context(), plugin.ContextKeyCheckMode, true)

	res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{
		"command":   "sudo whoami",
		"responses": map[string]any{"password:": "pw"},
	})
	if err != nil {
		t.Fatalf("check mode unexpected error: %v", err)
	}
	if res.Status != plugin.StatusSkipped {
		t.Fatalf("check mode status = %q, want %q", res.Status, plugin.StatusSkipped)
	}
	if writes != (plugin.WriteOutcome{}) {
		t.Fatalf("check mode writes = %+v, want zero", writes)
	}
	if conn.sessions.Load() != 0 {
		t.Fatalf("check mode opened %d sessions, want 0", conn.sessions.Load())
	}
}

func TestExpectPlugin_ExecuteWithWriteOutcome(t *testing.T) {
	p := &ExpectPlugin{}

	t.Run("setup failure returns empty write outcome", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{rejectPty: true})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"command":   "echo hi",
			"responses": map[string]any{},
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("setup failure writes = %+v, want zero", writes)
		}
	})

	t.Run("success renders templates escapes chdir sets output_var and passes write outcome", func(t *testing.T) {
		var mu sync.Mutex
		var lines []string
		conn := newShellMockSSH(t, shellTestBehavior{
			onShell: func(ch ssh.Channel) {
				reader := bufio.NewReader(ch)
				cmdLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				mu.Lock()
				lines = append(lines, strings.TrimSpace(cmdLine))
				mu.Unlock()

				_, _ = io.WriteString(ch, "Enter token:\n")
				ansLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				mu.Lock()
				lines = append(lines, strings.TrimSpace(ansLine))
				mu.Unlock()

				_, _ = io.WriteString(ch, "DONE>\n")
				// 读取 exit 并关闭会话。
				_, _ = reader.ReadString('\n')
			},
		})

		vs := plugin.NewVariableStore()
		vs.Set("cmd", "run-job")
		vs.Set("prompt", "Enter token:")
		vs.SetSensitive("secret_tok", "s3cr3t-val")
		vs.Set("dir", "/tmp/dir with 'quote'")
		vs.Set("wait_sec", "5")
		ctx := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)

		args := map[string]any{
			"command":    "{{ .cmd }}",
			"responses":  map[string]any{"{{ .prompt }}": "{{ .secret_tok }}"},
			"end_prompt": "DONE>",
			"chdir":      "{{ .dir }}",
			"timeout":    "{{ .wait_sec }}",
			"output_var": "job_out",
		}

		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk {
			t.Fatalf("status = %q, want %q", res.Status, plugin.StatusOk)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("writes = %+v, want {Unconfirmed:true}", writes)
		}
		wantCmd := fmt.Sprintf("cd %s && run-job", util.ShellEscape("/tmp/dir with 'quote'"))
		if res.Data["command"] != wantCmd {
			t.Errorf("command = %v, want %q", res.Data["command"], wantCmd)
		}
		output, _ := res.Data["output"].(string)
		if !strings.Contains(output, "DONE>") {
			t.Errorf("output = %q, want to contain DONE>", output)
		}
		saved := vs.Get("job_out")
		if saved != output {
			t.Errorf("output_var = %q, want %q", saved, output)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(lines) < 2 || lines[0] != wantCmd || lines[1] != "s3cr3t-val" {
			t.Errorf("received shell lines = %v, want [%q, %q]", lines, wantCmd, "s3cr3t-val")
		}
	})

	t.Run("failure after dispatch keeps unconfirmed write outcome and Execute matches", func(t *testing.T) {
		newConn := func() plugin.ServerConnection {
			return newShellMockSSH(t, shellTestBehavior{
				onShell: func(ch ssh.Channel) {
					reader := bufio.NewReader(ch)
					_, _ = reader.ReadString('\n')
					// 命令发出后直接关闭通道，模拟未等到预期 prompt。
				},
			})
		}

		args := map[string]any{
			"command":   "echo partial",
			"responses": map[string]any{"never:": "ans"},
			"timeout":   2,
		}
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), newConn(), args)
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("writes = %+v, want {Unconfirmed:true}", writes)
		}

		oldRes, oldErr := p.Execute(t.Context(), newConn(), args)
		if oldRes.Status != res.Status || oldRes.Msg != res.Msg || fmt.Sprint(oldErr) != fmt.Sprint(err) {
			t.Errorf("Execute differs from ExecuteWithWriteOutcome: (%+v, %v) vs (%+v, %v)", oldRes, oldErr, res, err)
		}
	})
}
