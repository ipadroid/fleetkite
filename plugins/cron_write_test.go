package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

func TestCronWriteOutcomes(t *testing.T) {
	const existing = "0 1 * * * echo no crontab for alice\n"
	const secret = "fixture-credential"
	const missing = "no crontab for alice\n"
	none, applied, unknown := plugin.WriteOutcome{}, plugin.WriteOutcome{Applied: true}, plugin.WriteOutcome{Unconfirmed: true}
	for _, tc := range []struct {
		name, stdout, stderr string
		read, write          int
		status               string
		want                 plugin.WriteOutcome
	}{
		{"check", "", "", 0, 0, plugin.StatusChanged, none},
		{"unchanged", "# FleetKite: backup\n* * * * * /opt/backup.sh\n", secret, 0, 0, plugin.StatusOk, none},
		{"preserve body", existing, secret, 0, 0, plugin.StatusChanged, applied},
		{"explicit user", "", missing, 1, 0, plugin.StatusChanged, applied},
		{"SSH user", "", missing, 1, 0, plugin.StatusChanged, applied},
		{"become user", "", missing, 1, 0, plugin.StatusChanged, applied},
		{"different user", "", "no crontab for bob\n", 1, 0, plugin.StatusFailed, none},
		{"extra lines", "", missing + secret, 1, 0, plugin.StatusFailed, none},
		{"extra newline", "", missing + "\n", 1, 0, plugin.StatusFailed, none},
		{"partial read", existing, missing, 1, 0, plugin.StatusFailed, none},
		{"wrong prefix", "", "warning: " + missing, 1, 0, plugin.StatusFailed, none},
		{"bad status", "", missing, 2, 0, plugin.StatusFailed, none},
		{"read lost", secret, "", -1, 0, plugin.StatusFailed, none},
		{"write failed", existing, "", 0, 1, plugin.StatusFailed, unknown},
		{"write lost", existing, "", 0, -1, plugin.StatusFailed, unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withCheckMode(t.Context(), tc.name == "check")
			args := map[string]any{"name": "backup", "job": "/opt/backup.sh"}
			switch tc.name {
			case "SSH user":
				ctx = context.WithValue(ctx, plugin.ContextKeySSHUser, "alice")
			case "become user":
				args["_become_enabled"], args["_become_user"] = true, "alice"
			default:
				args["user"] = "alice"
			}
			var reads, writes atomic.Int32
			conn := newShellMockSSH(t, shellTestBehavior{onExec: func(ch ssh.Channel, cmd string) {
				if !strings.Contains(cmd, "LC_ALL=C crontab") {
					t.Error("unexpected command")
				}
				exit := tc.read
				if strings.Contains(cmd, " -l") {
					reads.Add(1)
					_, _ = io.WriteString(ch, tc.stdout)
					_, _ = io.WriteString(ch.Stderr(), tc.stderr)
				} else {
					writes.Add(1)
					body, err := io.ReadAll(ch)
					if err != nil || string(body) != tc.stdout+"# FleetKite: backup\n* * * * * /opt/backup.sh\n" {
						t.Errorf("unexpected crontab %q, err=%v", body, err)
					}
					_, _ = io.WriteString(ch.Stderr(), secret)
					exit = tc.write
				}
				if exit >= 0 {
					sendSSHExitStatus(ch, uint32(exit))
				}
			}})
			res, w, err := (&CronPlugin{}).ExecuteWithWriteOutcome(ctx, conn, args)
			wantWrites := int32(0)
			if tc.want != none {
				wantWrites = 1
			}
			if res.Status != tc.status || (err != nil) != (tc.status == plugin.StatusFailed) || w != tc.want || reads.Load() != 1 || writes.Load() != wantWrites || strings.Contains(fmt.Sprint(res, err), secret) {
				t.Fatalf("res=%+v writes=%+v err=%v commands=%d/%d", res, w, err, reads.Load(), writes.Load())
			}
			var lost *ssh.ExitMissingError
			if (tc.read < 0 || tc.write < 0) && !errors.As(err, &lost) {
				t.Fatalf("missing exit error: %v", err)
			}
		})
	}
}

func TestCronPreWriteFailuresLeaveNoWriteOutcome(t *testing.T) {
	args := map[string]any{"name": "backup", "job": "true"}
	for _, failAt := range []int32{1, 2} {
		var steps []remoteStep
		if failAt == 2 {
			steps = []remoteStep{{"crontab -l", "", 0}}
		}
		conn := &failNthSessionConn{ServerConnection: scriptedRemote(t, steps...), failAt: failAt}
		r, w, err := (&CronPlugin{}).ExecuteWithWriteOutcome(t.Context(), conn, args)
		if err == nil || r.Status != plugin.StatusFailed || w != (plugin.WriteOutcome{}) {
			t.Fatalf("session %d: %+v %+v %v", failAt, r, w, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	checkMutation(t, ctx, &CronPlugin{}, args, plugin.StatusFailed, plugin.WriteOutcome{})
}

func TestCronArgumentValidation(t *testing.T) {
	const secret = "secret-value"
	base := func(key string, val any) map[string]any {
		args := map[string]any{"name": "backup", "job": "true"}
		args[key] = val
		return args
	}

	// 9 个字符串字段：错类型、nil、换行/回车/NUL 均应拒绝，含字段名且不回显值
	for _, field := range []string{"name", "job", "user", "state", "minute", "hour", "day", "month", "weekday"} {
		for _, tc := range []struct {
			name string
			val  any
		}{
			{"wrong type", 123},
			{"null", nil},
			{"newline", secret + "\nline2"},
			{"cr", secret + "\rline2"},
			{"nul", secret + "\x00tail"},
		} {
			t.Run(field+"/"+tc.name, func(t *testing.T) {
				args := base(field, tc.val)
				p := &CronPlugin{}
				if err := p.Validate(args); err == nil || !strings.Contains(err.Error(), field) || strings.Contains(err.Error(), secret) {
					t.Fatalf("Validate(%s=%v) err=%v", field, tc.val, err)
				}
				// conn 为 nil 以验证失败前不发起连接、零写
				res, w, err := p.ExecuteWithWriteOutcome(t.Context(), nil, args)
				if err == nil || res.Status != plugin.StatusFailed || w != (plugin.WriteOutcome{}) || !strings.Contains(err.Error(), field) || strings.Contains(err.Error(), secret) {
					t.Fatalf("Execute(%s=%v) res=%+v writes=%+v err=%v", field, tc.val, res, w, err)
				}
			})
		}
	}

	// state / disabled / 模板行为
	cases := []struct {
		name        string
		args        map[string]any
		wantField   string
		validateOK  bool
		executeOK   bool
		noEchoValue string
	}{
		{"invalid state no echo", base("state", secret), "state", false, false, secret},
		{"present missing job", map[string]any{"name": "backup"}, "job", false, false, ""},
		{"absent without job", map[string]any{"name": "backup", "state": "absent"}, "", true, true, ""},
		{"disabled wrong type", base("disabled", 1), "disabled", false, false, ""},
		{"disabled null", base("disabled", nil), "disabled", false, false, ""},
		{"disabled invalid string", base("disabled", secret), "disabled", false, false, secret},
		{"disabled valid string", base("disabled", "YES"), "", true, true, ""},
		{"disabled false string", base("disabled", "0"), "", true, true, ""},
		{"templated state", map[string]any{"name": "backup", "state": "{{ state }}"}, "state", true, false, "{{ state }}"},
		{"templated disabled", base("disabled", "{{ disabled }}"), "disabled", true, false, "{{ disabled }}"},
	}

	p := &CronPlugin{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := p.Validate(tc.args)
			if tc.validateOK && err != nil {
				t.Fatalf("Validate unexpected err: %v", err)
			}
			if !tc.validateOK && (err == nil || !strings.Contains(err.Error(), tc.wantField) || (tc.noEchoValue != "" && strings.Contains(err.Error(), tc.noEchoValue))) {
				t.Fatalf("Validate err=%v, want field %q without %q", err, tc.wantField, tc.noEchoValue)
			}
			if tc.executeOK {
				if _, err := parseCronArgs(tc.args, false); err != nil {
					t.Fatalf("parseCronArgs(false) unexpected err: %v", err)
				}
				return
			}
			res, w, err := p.ExecuteWithWriteOutcome(t.Context(), nil, tc.args)
			if err == nil || res.Status != plugin.StatusFailed || w != (plugin.WriteOutcome{}) || !strings.Contains(err.Error(), tc.wantField) || (tc.noEchoValue != "" && strings.Contains(err.Error(), tc.noEchoValue)) {
				t.Fatalf("Execute res=%+v writes=%+v err=%v", res, w, err)
			}
		})
	}
}
