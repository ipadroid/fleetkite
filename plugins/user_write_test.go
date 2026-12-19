package plugins

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

func TestUserWriteOutcome(t *testing.T) {
	p, ctx := &UserPlugin{}, t.Context()
	if plugin.SupportsCheckMode(p) {
		t.Fatal("user must skip in check mode")
	}
	var none plugin.WriteOutcome
	applied, unknown := plugin.WriteOutcome{Applied: true}, plugin.WriteOutcome{Unconfirmed: true}
	missing, exists := remoteStep{"getent passwd", "", 2}, remoteStep{"getent passwd", "exists", 0}
	info := remoteStep{"id -Gn", "1001:1001:/bin/bash:/home/alice:Alice:alice,wheel:alice", 0}
	args := map[string]any{"name": "alice", "group": "alice", "groups": []string{"wheel"}, "shell": "/bin/bash", "uid": 1001, "home": "/home/alice", "comment": "Alice"}
	absent := map[string]any{"name": "alice", "state": "absent"}
	create := map[string]any{"name": "alice", "password": "fixture-credential"}
	checkMutation(t, withCheckMode(ctx, true), p, args, plugin.StatusSkipped, none)
	checkMutation(t, ctx, p, map[string]any{"name": "bad name"}, plugin.StatusFailed, none)
	checkMutation(t, ctx, p, map[string]any{"name": "alice", "uid": "bad"}, plugin.StatusFailed, none)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	checkMutation(t, canceled, p, args, plugin.StatusFailed, none)
	checkMutation(t, ctx, p, absent, plugin.StatusOk, none, missing)
	checkMutation(t, ctx, p, args, plugin.StatusOk, none, exists, info, remoteStep{"getent group", "1001", 0})
	checkMutation(t, ctx, p, absent, plugin.StatusFailed, none, remoteStep{"getent passwd", "", 0})
	for _, step := range []remoteStep{{"getent passwd", "", 127}, {"getent passwd", "error", 2}, {"getent passwd", "", -1}, {"getent passwd", "unexpected", 0}} {
		checkMutation(t, ctx, p, args, plugin.StatusFailed, none, step)
	}
	for _, step := range []remoteStep{{"id -Gn", "bad", 0}, {"id -Gn", ":1001:/bin/bash:/home/alice::alice:alice", 0}, {"id -Gn", "", -1}} {
		checkMutation(t, ctx, p, args, plugin.StatusFailed, none, exists, step)
	}
	for _, step := range []remoteStep{{"getent group", "", 0}, {"getent group", "bad", 0}, {"getent group", "", -1}} {
		checkMutation(t, ctx, p, args, plugin.StatusFailed, none, exists, info, step)
	}
	checkMutation(t, ctx, p, create, plugin.StatusChanged, applied, missing, remoteStep{"useradd", "", 0})
	checkMutation(t, ctx, p, absent, plugin.StatusChanged, applied, exists, remoteStep{"userdel", "", 0})
	for _, code := range []int{1, -1} {
		checkMutation(t, ctx, p, create, plugin.StatusFailed, unknown, missing, remoteStep{"useradd", "fixture-credential", code})
		checkMutation(t, ctx, p, absent, plugin.StatusFailed, unknown, exists, remoteStep{"userdel", "fixture-credential", code})
	}
}

func TestUserWriteOutcomePartial(t *testing.T) {
	const password = "fixture-credential"
	args := map[string]any{"name": "alice", "shell": "/bin/sh", "password": password}
	for _, tc := range []struct {
		name    string
		session int32
		exit    int
	}{
		{"first session failed", 3, 0}, {"second session failed", 4, 0}, {"password failed", 0, 1}, {"lost reply", 0, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []remoteStep{{"getent passwd", "exists", 0}, {"id -Gn", "1001:1001:/bin/bash:/home/alice:Alice:alice:alice", 0}}
			if tc.session != 3 {
				steps = append(steps, remoteStep{"usermod -s", "first applied", 0})
			}
			if tc.session == 0 {
				steps = append(steps, remoteStep{"usermod -p", "private output", tc.exit})
			}
			conn := &failNthSessionConn{ServerConnection: scriptedRemote(t, steps...), failAt: tc.session}
			res, writes, err := (&UserPlugin{}).ExecuteWithWriteOutcome(t.Context(), conn, args)
			want := plugin.WriteOutcome{Applied: tc.session != 3, Unconfirmed: tc.session == 0}
			if err == nil || res.Status != plugin.StatusFailed || writes != want || !strings.Contains(err.Error(), "usermod command failed") {
				t.Fatalf("result=%+v writes=%+v err=%v", res, writes, err)
			}
			if msg := fmt.Sprint(err, res); strings.Contains(msg, password) || strings.Contains(msg, "private output") || strings.Contains(msg, "first applied") != want.Applied {
				t.Error("unexpected output disclosure or loss")
			}
			var missing *ssh.ExitMissingError
			var exit *ssh.ExitError
			if errors.As(err, &missing) != (tc.exit < 0) || errors.As(err, &exit) != (tc.exit > 0) {
				t.Fatalf("lost SSH error identity: %v", err)
			}
		})
	}
}

func TestUserReadOnlyLookupScript(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("POSIX shell unavailable")
	}
	for _, tc := range []struct{ name, fail string }{
		{"ok", ""}, {"account lookup unavailable", "passwd"}, {"group lookup failed", "group"}, {"id failed", "-Gn"}, {"primary group failed", "-gn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, _ := newMockSSHServer(t, func(command string) (string, string, int) {
				if !strings.HasPrefix(command, "getent passwd ") && !strings.HasPrefix(command, "name=") && !strings.HasPrefix(command, "entry=$(getent group ") {
					t.Errorf("unexpected command outside lookups")
					return "", "", 127
				}
				const stubs = `getent() {
 [ "$1" != "$fail" ] || return 127
 case $1 in
 passwd) echo 'alice:x:1001:1001:Alice:/home/alice:/bin/bash' ;;
 group) echo 'alice:x:1001:' ;;
 esac
}
id() {
 [ "$1" != "$fail" ] || return 1
 case $1 in
 -Gn) echo 'alice wheel' ;;
 -gn) echo 'alice' ;;
 esac
}
`
				cmd := exec.Command(shell, "-c", stubs+command)
				cmd.Env = append(cmd.Environ(), "fail="+tc.fail)
				out, err := cmd.CombinedOutput()
				if err != nil {
					return string(out), "", cmd.ProcessState.ExitCode()
				}
				return string(out), "", 0
			})
			args := map[string]any{"name": "alice", "group": "alice", "groups": []string{"wheel"}, "shell": "/bin/bash", "uid": 1001, "home": "/home/alice", "comment": "Alice"}
			res, writes, err := (&UserPlugin{}).ExecuteWithWriteOutcome(t.Context(), conn, args)
			if (err == nil) != (tc.fail == "") || writes != (plugin.WriteOutcome{}) || (err == nil && res.Status != plugin.StatusOk) {
				t.Fatalf("result=%+v writes=%+v err=%v", res, writes, err)
			}
		})
	}
}
