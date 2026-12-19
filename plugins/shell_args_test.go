package plugins

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type countingShellConn struct {
	sessions int
}

func (c *countingShellConn) NewSession() (*ssh.Session, error) {
	c.sessions++
	return nil, errors.New("unexpected NewSession call")
}

func (c *countingShellConn) IsAlive() bool          { return true }
func (c *countingShellConn) Address() string        { return "127.0.0.1:22" }
func (c *countingShellConn) GetClient() *ssh.Client { return nil }

func TestShellArgs_ValidStaticAndTemplate(t *testing.T) {
	p := &ShellPlugin{}

	validCases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "basic command",
			args: map[string]any{"command": "echo hello"},
		},
		{
			name: "command with literal template syntax",
			args: map[string]any{"command": "echo '{{ literal }}'"},
		},
		{
			name: "empty expect_pairs as []any",
			args: map[string]any{"command": "true", "expect_pairs": []any{}},
		},
		{
			name: "empty expect_pairs as []map[string]any",
			args: map[string]any{"command": "true", "expect_pairs": []map[string]any{}},
		},
		{
			name: "expect_pairs as []any with empty answer",
			args: map[string]any{
				"command": "passwd",
				"expect_pairs": []any{
					map[string]any{"prompt": `(?i)password:`, "answer": ""},
				},
			},
		},
		{
			name: "expect_pairs as []map[string]any with empty answer and end_prompt",
			args: map[string]any{
				"command": "passwd",
				"expect_pairs": []map[string]any{
					{"prompt": `Enter:`, "answer": "yes"},
					{"prompt": `Confirm:`, "answer": ""},
				},
				"end_prompt": `[$#]\s*$`,
			},
		},
		{
			name: "explicit empty end_prompt",
			args: map[string]any{"command": "true", "end_prompt": ""},
		},
		{
			name: "unrelated boolean field ignored",
			args: map[string]any{"command": "true", "custom_flag": true},
		},
		{
			name: "valid literal braces in regex",
			args: map[string]any{
				"command": "true",
				"expect_pairs": []map[string]any{
					{"prompt": `{{.literal}}`, "answer": ""},
				},
				"end_prompt": `{{.end}}`,
			},
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
			if err := p.ValidateRendered(tc.args); err != nil {
				t.Fatalf("ValidateRendered() unexpected error: %v", err)
			}
		})
	}

	// Validate 阶段允许含模板占位且非合法正则的 prompt / end_prompt；ValidateRendered 与执行阶段必须拒绝且零 I/O。
	templateCases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{
			name: "template prompt invalid regex",
			args: map[string]any{
				"command": "passwd",
				"expect_pairs": []any{
					map[string]any{"prompt": `[{{ secret_prompt }}`, "answer": "secret_ans"},
				},
			},
			wantField: "expect_pairs[0].prompt",
			forbidden: "secret_prompt",
		},
		{
			name: "template end_prompt invalid regex",
			args: map[string]any{
				"command":    "passwd",
				"end_prompt": `[{{ secret_end }}`,
			},
			wantField: "end_prompt",
			forbidden: "secret_end",
		},
	}

	for _, tc := range templateCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate() should allow template placeholder, got: %v", err)
			}
			conn := &countingShellConn{}
			res, writes, execErr := p.ExecuteWithWriteOutcome(t.Context(), conn, tc.args)
			if conn.sessions != 0 {
				t.Fatalf("expected zero SSH sessions, got %d", conn.sessions)
			}
			if res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("unexpected res=%+v writes=%+v", res, writes)
			}
			for name, err := range map[string]error{
				"ValidateRendered":        p.ValidateRendered(tc.args),
				"ExecuteWithWriteOutcome": execErr,
			} {
				if err == nil {
					t.Fatalf("%s expected error for %s", name, tc.wantField)
				}
				if !strings.Contains(err.Error(), tc.wantField) {
					t.Fatalf("%s err=%q missing field %q", name, err.Error(), tc.wantField)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Fatalf("%s err leaked value %q: %v", name, tc.forbidden, err)
				}
			}
		})
	}
}

func TestShellArgs_InvalidRejectedWithoutIO(t *testing.T) {
	p := &ShellPlugin{}
	localDir := t.TempDir()
	marker := filepath.Join(localDir, "should-not-exist")
	localCtx := plugin.WithLocalConnection(t.Context(), localDir)

	var nilAnySlice []any
	var nilMapSlice []map[string]any
	var nilMap map[string]any

	cases := []struct {
		name      string
		args      map[string]any
		wantField string
		forbidden string
	}{
		{
			name:      "missing command",
			args:      map[string]any{},
			wantField: "command",
		},
		{
			name:      "empty command",
			args:      map[string]any{"command": ""},
			wantField: "command",
		},
		{
			name:      "whitespace command",
			args:      map[string]any{"command": "  \t\n  "},
			wantField: "command",
		},
		{
			name:      "int command",
			args:      map[string]any{"command": 12345},
			wantField: "command",
			forbidden: "12345",
		},
		{
			name:      "expect_pairs string",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": "secret_pairs_value"},
			wantField: "expect_pairs",
			forbidden: "secret_pairs_value",
		},
		{
			name:      "expect_pairs null",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": nil},
			wantField: "expect_pairs",
		},
		{
			name:      "expect_pairs typed nil []any",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": nilAnySlice},
			wantField: "expect_pairs",
		},
		{
			name:      "expect_pairs typed nil []map[string]any",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": nilMapSlice},
			wantField: "expect_pairs",
		},
		{
			name:      "expect_pairs []any non-map element",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []any{"bad_elem_secret"}},
			wantField: "expect_pairs",
			forbidden: "bad_elem_secret",
		},
		{
			name:      "expect_pairs []any nil map element",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []any{nilMap}},
			wantField: "index 0",
		},
		{
			name:      "expect_pairs []map[string]any nil map element",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []map[string]any{{"prompt": "ok", "answer": "ok"}, nilMap}},
			wantField: "index 1",
		},
		{
			name:      "password su with interactive prompts",
			args:      map[string]any{"command": "echo", "_become_enabled": true, "_become_method": "su", "_become_password": "private-canary", "expect_pairs": []any{map[string]any{"prompt": "ready", "answer": "ok"}}},
			wantField: "expect_pairs", forbidden: "private-canary",
		},
		{
			name:      "expect_pairs missing prompt",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []any{map[string]any{"answer": "secret_ans"}}},
			wantField: "expect_pairs[0].prompt",
			forbidden: "secret_ans",
		},
		{
			name:      "expect_pairs non-string prompt",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []map[string]any{{"prompt": 98765, "answer": "ok"}}},
			wantField: "expect_pairs[0].prompt",
			forbidden: "98765",
		},
		{
			name:      "expect_pairs missing answer",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []any{map[string]any{"prompt": "secret_prompt:"}}},
			wantField: "expect_pairs[0].answer",
			forbidden: "secret_prompt",
		},
		{
			name:      "expect_pairs non-string answer",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []any{map[string]any{"prompt": "ok", "answer": false}}},
			wantField: "expect_pairs[0].answer",
			forbidden: "false",
		},
		{
			name:      "expect_pairs invalid prompt regex",
			args:      map[string]any{"command": "touch " + marker, "expect_pairs": []map[string]any{{"prompt": "[secret_unclosed", "answer": "ok"}}},
			wantField: "expect_pairs[0].prompt",
			forbidden: "secret_unclosed",
		},
		{
			name:      "end_prompt non-string",
			args:      map[string]any{"command": "touch " + marker, "end_prompt": 4321},
			wantField: "end_prompt",
			forbidden: "4321",
		},
		{
			name:      "end_prompt invalid regex without expect_pairs",
			args:      map[string]any{"command": "touch " + marker, "end_prompt": "(secret_unclosed"},
			wantField: "end_prompt",
			forbidden: "secret_unclosed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sshConn := &countingShellConn{}
			sshRes, sshWrites, sshErr := p.ExecuteWithWriteOutcome(t.Context(), sshConn, tc.args)
			if sshConn.sessions != 0 {
				t.Fatalf("expected zero SSH sessions, got %d", sshConn.sessions)
			}
			if sshRes.Status != plugin.StatusFailed || sshWrites != (plugin.WriteOutcome{}) {
				t.Fatalf("ssh unexpected res=%+v writes=%+v", sshRes, sshWrites)
			}

			localRes, localWrites, localErr := p.ExecuteWithWriteOutcome(localCtx, nil, tc.args)
			if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("local command should not have run, stat err=%v", statErr)
			}
			if localRes.Status != plugin.StatusFailed || localWrites != (plugin.WriteOutcome{}) {
				t.Fatalf("local unexpected res=%+v writes=%+v", localRes, localWrites)
			}

			for stage, err := range map[string]error{
				"Validate":         p.Validate(tc.args),
				"ValidateRendered": p.ValidateRendered(tc.args),
				"ExecuteSSH":       sshErr,
				"ExecuteLocal":     localErr,
			} {
				if err == nil {
					t.Fatalf("%s expected error for %s", stage, tc.wantField)
				}
				if !strings.Contains(err.Error(), tc.wantField) {
					t.Fatalf("%s err=%q missing %q", stage, err.Error(), tc.wantField)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Fatalf("%s err leaked value %q: %v", stage, tc.forbidden, err)
				}
			}
		})
	}
}

func TestShellArgs_ValidExecutionRegressions(t *testing.T) {
	p := &ShellPlugin{}

	t.Run("check mode still skips", func(t *testing.T) {
		ctx := context.WithValue(t.Context(), plugin.ContextKeyCheckMode, true)
		conn := &countingShellConn{}
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{"command": "echo hi"})
		if err != nil || res.Status != plugin.StatusSkipped || writes != (plugin.WriteOutcome{}) || conn.sessions != 0 {
			t.Fatalf("check mode mismatch: res=%+v writes=%+v err=%v sessions=%d", res, writes, err, conn.sessions)
		}
	})

	t.Run("direct ssh with empty []map[string]any expect_pairs", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, _ string) {
				_, _ = ch.Write([]byte("ok\n"))
				sendSSHExitStatus(ch, 0)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"command":      "echo ok",
			"expect_pairs": []map[string]any{},
		})
		if err != nil || res.Status != plugin.StatusChanged || res.Data["stdout"] != "ok\n" || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("unexpected res=%+v writes=%+v err=%v", res, writes, err)
		}
	})

	t.Run("interactive ssh with []map[string]any and empty answer", func(t *testing.T) {
		ctx := context.WithValue(t.Context(), plugin.ContextKeyTimeout, 200*time.Millisecond)
		conn := newShellMockSSH(t, shellTestBehavior{
			onShell: func(ch ssh.Channel) {
				buf := make([]byte, 256)
				_, _ = ch.Read(buf)
				_, _ = ch.Write([]byte("Press Enter:"))
				_, _ = ch.Read(buf)
				_, _ = ch.Write([]byte("done $"))
				_, _ = ch.Read(buf)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{
			"command": "confirm",
			"expect_pairs": []map[string]any{
				{"prompt": `Press Enter:`, "answer": ""},
			},
			"end_prompt": `\$`,
		})
		if err != nil || res.Status != plugin.StatusChanged || !writes.Unconfirmed || writes.Applied {
			t.Fatalf("unexpected res=%+v writes=%+v err=%v", res, writes, err)
		}
	})

	t.Run("password su valid still works", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, cmd string) {
				marker := suMarkerPattern.FindString(cmd)
				_, _ = io.WriteString(ch, "Password:")
				line, err := bufio.NewReader(ch).ReadString('\n')
				if err != nil || line != "test-password\n" {
					t.Errorf("mock su did not receive expected password: %v", err)
					return
				}
				_, _ = io.WriteString(ch, " \r\n"+marker+":uid=0\n")
				sendSSHExitStatus(ch, 0)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"command":          "id",
			"_become_enabled":  true,
			"_become_method":   "su",
			"_become_user":     "root",
			"_become_password": "test-password",
		})
		if err != nil || writes != (plugin.WriteOutcome{}) || !strings.Contains(res.Data["stdout"].(string), "uid=0") {
			t.Fatalf("unexpected res=%+v writes=%+v err=%v", res, writes, err)
		}
	})

	t.Run("password su rejects invalid end_prompt before session", func(t *testing.T) {
		conn := &countingShellConn{}
		_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"command":          "id",
			"end_prompt":       "[invalid_su_end",
			"_become_enabled":  true,
			"_become_method":   "su",
			"_become_user":     "root",
			"_become_password": "test-password",
		})
		if err == nil || !strings.Contains(err.Error(), "end_prompt") || strings.Contains(err.Error(), "invalid_su_end") {
			t.Fatalf("unexpected err: %v", err)
		}
		if writes != (plugin.WriteOutcome{}) || conn.sessions != 0 {
			t.Fatalf("unexpected writes=%+v sessions=%d", writes, conn.sessions)
		}
	})
}
