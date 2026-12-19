package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestFileWriteOutcome(t *testing.T) {
	applied, unknown := plugin.WriteOutcome{Applied: true}, plugin.WriteOutcome{Unconfirmed: true}
	for _, tc := range []struct {
		name, state, mode   string
		probe               int
		stat                string
		statExit, writeExit int
		failAt              int32
		want                plugin.WriteOutcome
		status              string
	}{
		{name: "probe session", state: "touch", failAt: 1, status: plugin.StatusFailed},
		{name: "probe lost", state: "directory", probe: -1, status: plugin.StatusFailed},
		{name: "probe error", state: "absent", probe: 2, status: plugin.StatusFailed},
		{name: "absent ignores attributes", state: "absent", probe: 1, mode: "0640", status: plugin.StatusOk},
		{name: "missing required file", state: "file", probe: 1, status: plugin.StatusFailed},
		{name: "failed stat", state: "file", mode: "0640", statExit: 1, status: plugin.StatusFailed},
		{name: "invalid stat", state: "file", mode: "0640", stat: "bad:root:root", status: plugin.StatusFailed},
		{name: "unchanged", state: "file", mode: "0000", stat: "0:root:root", status: plugin.StatusOk},
		{name: "chmod", state: "file", mode: "0640", stat: "644:root:root", status: plugin.StatusChanged, want: applied},
		{name: "write session", state: "directory", probe: 1, failAt: 2, status: plugin.StatusFailed},
		{name: "remove lost", state: "absent", writeExit: -1, status: plugin.StatusFailed, want: unknown},
		{name: "touch and chmod failed", state: "touch", probe: 1, mode: "0640", writeExit: 1, status: plugin.StatusFailed, want: unknown},
		{name: "mkdir", state: "directory", probe: 1, status: plugin.StatusChanged, want: applied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
				switch {
				case strings.HasPrefix(cmd, "[ "):
					return "", "", tc.probe
				case strings.HasPrefix(cmd, "stat "):
					return tc.stat, "", tc.statExit
				default:
					return "", "", tc.writeExit
				}
			})
			if tc.failAt > 0 {
				conn = &failNthSessionConn{ServerConnection: conn, failAt: tc.failAt}
			}
			res, writes, err := (&FilePlugin{}).ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{"path": "/tmp/demo", "state": tc.state, "mode": tc.mode})
			if writes != tc.want || res.Status != tc.status || (err != nil) != (tc.status == plugin.StatusFailed) {
				t.Fatalf("result=%+v writes=%+v err=%v cmds=%v", res, writes, err, *commands)
			}
			for _, cmd := range *commands {
				if tc.want == (plugin.WriteOutcome{}) && !strings.HasPrefix(cmd, "[ ") && !strings.HasPrefix(cmd, "stat ") {
					t.Fatalf("unexpected mutation %q", cmd)
				}
			}
		})
	}
}

func TestFileWritePrivilegedReceipt(t *testing.T) {
	ctx := context.WithValue(t.Context(), plugin.ContextKeyTransferSecurity, &config.TransferSecurityConfig{AllowedDirectories: []string{"/opt/app"}})
	args := map[string]any{"path": "/opt/app/demo", "state": "directory", "_become_enabled": true, "_become_method": "sudo", "_become_user": "root"}
	for _, tc := range []struct {
		response      string
		check, failed bool
		want          plugin.WriteOutcome
	}{
		{"changed\n", false, false, plugin.WriteOutcome{Applied: true}},
		{"changed\n", true, false, plugin.WriteOutcome{}},
		{"unchanged\n", false, false, plugin.WriteOutcome{}},
		{"truncated", false, true, plugin.WriteOutcome{Unconfirmed: true}},
		{"truncated", true, true, plugin.WriteOutcome{}},
	} {
		conn, _ := newMockSSHServer(t, func(string) (string, string, int) { return tc.response, "", 0 })
		_, writes, err := (&FilePlugin{}).ExecuteWithWriteOutcome(withCheckMode(ctx, tc.check), conn, args)
		if writes != tc.want || (err != nil) != tc.failed {
			t.Errorf("%+v writes=%+v err=%v", tc, writes, err)
		}
	}
}

func TestFileWriteLocal(t *testing.T) {
	dir := t.TempDir()
	ctx := plugin.WithLocalConnection(t.Context(), dir)
	args := map[string]any{"path": "demo", "state": "touch"}
	run := func(ctx context.Context, applied, failed bool) {
		t.Helper()
		res, writes, err := (&FilePlugin{}).ExecuteWithWriteOutcome(ctx, nil, args)
		if writes != (plugin.WriteOutcome{Applied: applied}) || (err != nil) != failed {
			t.Fatalf("result=%+v writes=%+v err=%v", res, writes, err)
		}
	}
	run(withCheckMode(ctx, true), false, false)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	run(canceled, false, true)
	run(ctx, true, false)
	run(ctx, false, false)
	args["mode"] = "0644"
	run(ctx, true, false)
	args["state"] = "absent"
	run(ctx, true, false)
	if _, err := os.Stat(filepath.Join(dir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("remove: %v", err)
	}
	run(ctx, false, false)
	args["state"] = "directory"
	run(ctx, true, false)
}
