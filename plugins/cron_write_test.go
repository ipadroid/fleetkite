package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

var _ plugin.WriteAwarePlugin = (*CronPlugin)(nil)

func TestCronWriteOutcomes(t *testing.T) {
	const secret = "super-secret-cron-token"

	baseArgs := map[string]any{
		"name":   "backup",
		"job":    "/opt/backup.sh",
		"minute": "0",
		"hour":   "2",
	}
	userArgs := map[string]any{
		"name":   "backup",
		"job":    "/opt/backup.sh",
		"minute": "0",
		"hour":   "2",
		"user":   "alice",
	}

	cases := []struct {
		name       string
		ctx        context.Context
		args       map[string]any
		readOut    string
		readErr    string
		readExit   int
		writeOut   string
		writeErr   string
		writeExit  int
		wantStatus string
		wantWrite  plugin.WriteOutcome
		wantCmds   int
		wantSubstr string // 若非空，校验写入内容包含该子串
	}{
		{
			name:       "check mode skips write",
			ctx:        withCheckMode(context.Background(), true),
			args:       baseArgs,
			readExit:   0,
			wantStatus: plugin.StatusChanged,
			wantCmds:   1,
		},
		{
			name:       "unchanged crontab skips write",
			ctx:        context.Background(),
			args:       baseArgs,
			readOut:    "# FleetKite: backup\n0 2 * * * /opt/backup.sh\n",
			readErr:    "warning: " + secret + "\n",
			readExit:   0,
			wantStatus: plugin.StatusOk,
			wantCmds:   1,
		},
		{
			name:       "strict no crontab for explicit user applies write",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for alice\n",
			readExit:   1,
			writeExit:  0,
			wantStatus: plugin.StatusChanged,
			wantWrite:  plugin.WriteOutcome{Applied: true},
			wantCmds:   2,
			wantSubstr: "# FleetKite: backup",
		},
		{
			name:       "strict no crontab for ssh user applies write",
			ctx:        context.WithValue(context.Background(), plugin.ContextKeySSHUser, "ops"),
			args:       baseArgs,
			readErr:    "no crontab for ops\n",
			readExit:   1,
			writeExit:  0,
			wantStatus: plugin.StatusChanged,
			wantWrite:  plugin.WriteOutcome{Applied: true},
			wantCmds:   2,
		},
		{
			name: "strict no crontab for become user applies write",
			ctx:  context.Background(),
			args: map[string]any{
				"name":           "backup",
				"job":            "/opt/backup.sh",
				"_become_enabled": true,
				"_become_user":   "deploy",
			},
			readErr:    "no crontab for deploy\n",
			readExit:   1,
			writeExit:  0,
			wantStatus: plugin.StatusChanged,
			wantWrite:  plugin.WriteOutcome{Applied: true},
			wantCmds:   2,
		},
		{
			name:       "existing job containing no crontab substring is preserved",
			ctx:        context.Background(),
			args:       userArgs,
			readOut:    "0 1 * * * echo no crontab for alice\n",
			readExit:   0,
			writeExit:  0,
			wantStatus: plugin.StatusChanged,
			wantWrite:  plugin.WriteOutcome{Applied: true},
			wantCmds:   2,
			wantSubstr: "echo no crontab for alice",
		},
		{
			name:       "read exit 1 wrong user stops without write",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for bob\n",
			readExit:   1,
			wantStatus: plugin.StatusFailed,
			wantCmds:   1,
		},
		{
			name:       "read exit 1 multiline stderr stops without write",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for alice\n" + secret + "\n",
			readExit:   1,
			wantStatus: plugin.StatusFailed,
			wantCmds:   1,
		},
		{
			name:       "read exit 1 non-empty stdout stops without write",
			ctx:        context.Background(),
			args:       userArgs,
			readOut:    "0 1 * * * " + secret + "\n",
			readErr:    "no crontab for alice\n",
			readExit:   1,
			wantStatus: plugin.StatusFailed,
			wantCmds:   1,
		},
		{
			name:       "read exit 1 prefix mismatch stops without write",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "permission denied: " + secret + "\n",
			readExit:   1,
			wantStatus: plugin.StatusFailed,
			wantCmds:   1,
		},
		{
			name:       "read exit 2 with no crontab text stops without write",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for alice\n",
			readExit:   2,
			wantStatus: plugin.StatusFailed,
			wantCmds:   1,
		},
		{
			name:       "read dropped receipt stops without write",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for alice\n",
			readExit:   -1,
			wantStatus: plugin.StatusFailed,
			wantCmds:   1,
		},
		{
			name:       "write exit nonzero marks unconfirmed and redacts stderr",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for alice\n",
			readExit:   1,
			writeErr:   "syntax error near " + secret + "\n",
			writeExit:  1,
			wantStatus: plugin.StatusFailed,
			wantWrite:  plugin.WriteOutcome{Unconfirmed: true},
			wantCmds:   2,
		},
		{
			name:       "write dropped receipt marks unconfirmed",
			ctx:        context.Background(),
			args:       userArgs,
			readErr:    "no crontab for alice\n",
			readExit:   1,
			writeExit:  -1,
			wantStatus: plugin.StatusFailed,
			wantWrite:  plugin.WriteOutcome{Unconfirmed: true},
			wantCmds:   2,
		},
	}

	p := &CronPlugin{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var cmds []string
			var written string

			conn := newShellMockSSH(t, shellTestBehavior{
				rejectPty:   true,
				rejectShell: true,
				onExec: func(ch ssh.Channel, cmd string) {
					mu.Lock()
					cmds = append(cmds, cmd)
					step := len(cmds)
					mu.Unlock()

					if step == 1 {
						if !strings.Contains(cmd, "LC_ALL=C crontab") || !strings.Contains(cmd, "-l") {
							t.Errorf("expected LC_ALL=C read command, got %q", cmd)
						}
						if tc.readOut != "" {
							_, _ = ch.Write([]byte(tc.readOut))
						}
						if tc.readErr != "" {
							_, _ = ch.Stderr().Write([]byte(tc.readErr))
						}
						if tc.readExit >= 0 {
							sendSSHExitStatus(ch, uint32(tc.readExit))
						}
						return
					}

					if !strings.Contains(cmd, "LC_ALL=C crontab") || !strings.Contains(cmd, "crontab -") || strings.Contains(cmd, " -l") {
						t.Errorf("expected LC_ALL=C write command, got %q", cmd)
					}
					data, _ := io.ReadAll(ch)
					mu.Lock()
					written = string(data)
					mu.Unlock()
					if tc.writeOut != "" {
						_, _ = ch.Write([]byte(tc.writeOut))
					}
					if tc.writeErr != "" {
						_, _ = ch.Stderr().Write([]byte(tc.writeErr))
					}
					if tc.writeExit >= 0 {
						sendSSHExitStatus(ch, uint32(tc.writeExit))
					}
				},
			})

			res, writes, err := p.ExecuteWithWriteOutcome(tc.ctx, conn, tc.args)
			if res.Status != tc.wantStatus || (err != nil) != (tc.wantStatus == plugin.StatusFailed) || writes != tc.wantWrite {
				t.Fatalf("status=%q writes=%+v err=%v, want status=%q writes=%+v", res.Status, writes, err, tc.wantStatus, tc.wantWrite)
			}
			mu.Lock()
			gotCmds := len(cmds)
			gotWritten := written
			mu.Unlock()
			if gotCmds != tc.wantCmds {
				t.Errorf("ran %d commands, want %d: %v", gotCmds, tc.wantCmds, cmds)
			}
			if tc.wantSubstr != "" && !strings.Contains(gotWritten, tc.wantSubstr) {
				t.Errorf("written crontab missing %q: %q", tc.wantSubstr, gotWritten)
			}
			if strings.Contains(fmt.Sprint(err, res), secret) {
				t.Errorf("sensitive content leaked in result or error: res=%+v err=%v", res, err)
			}
			if tc.writeExit == -1 {
				var missingErr *ssh.ExitMissingError
				if !errors.As(err, &missingErr) {
					t.Errorf("expected ssh.ExitMissingError on write drop, got %v", err)
				}
			}
		})
	}
}

func TestCronPreWriteFailuresLeaveNoWriteOutcome(t *testing.T) {
	p := &CronPlugin{}
	args := map[string]any{"name": "backup", "job": "/opt/backup.sh", "user": "alice"}

	t.Run("read session error", func(t *testing.T) {
		base, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		conn := &failNthSessionConn{ServerConnection: base, failAt: 1}
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, args)
		if res.Status != plugin.StatusFailed || err == nil || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got status=%q writes=%+v err=%v", res.Status, writes, err)
		}
	})

	t.Run("write session error", func(t *testing.T) {
		base, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "no crontab for alice\n", 1
		})
		conn := &failNthSessionConn{ServerConnection: base, failAt: 2}
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, args)
		if res.Status != plugin.StatusFailed || err == nil || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got status=%q writes=%+v err=%v", res.Status, writes, err)
		}
		if len(*cmds) != 1 {
			t.Errorf("expected only read command, got %v", *cmds)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		res, writes, err := p.ExecuteWithWriteOutcome(canceled, conn, args)
		if res.Status != plugin.StatusFailed || !errors.Is(err, context.Canceled) || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("canceled ctx got status=%q writes=%+v err=%v", res.Status, writes, err)
		}
		if len(*cmds) != 0 {
			t.Errorf("expected no commands on canceled ctx, got %v", *cmds)
		}
	})
}

func TestCronExecuteMatchesWriteOutcome(t *testing.T) {
	p := &CronPlugin{}
	args := map[string]any{"name": "backup", "job": "/opt/backup.sh", "user": "alice"}

	conn1, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "-l") {
			return "", "no crontab for alice\n", 1
		}
		return "", "", -1
	})
	conn2, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "-l") {
			return "", "no crontab for alice\n", 1
		}
		return "", "", -1
	})

	res1, writes, err1 := p.ExecuteWithWriteOutcome(context.Background(), conn1, args)
	res2, err2 := p.Execute(context.Background(), conn2, args)
	if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
		t.Fatalf("expected Unconfirmed, got %+v", writes)
	}
	if res1.Status != res2.Status || res1.Msg != res2.Msg || fmt.Sprint(err1) != fmt.Sprint(err2) {
		t.Fatalf("Execute differs from ExecuteWithWriteOutcome: (%+v, %v) vs (%+v, %v)", res1, err1, res2, err2)
	}
}
