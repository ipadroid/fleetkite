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
