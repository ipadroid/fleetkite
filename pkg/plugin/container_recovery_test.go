package plugin

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestContainerReplacementRecovery(t *testing.T) {
	old, next, other := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	token := rand.Text()
	temp, backup := "fk-new-"+token, "fk-old-"+token
	orig := old + ":demo:false:running"
	saved := old + ":" + backup + ":false:exited"
	staged := next + ":" + temp + ":false:created"
	promoted := next + ":demo:false:running"
	for _, engine := range []string{"docker", "podman"} {
		for _, tc := range []struct {
			label, original, candidate, target, ops string
			intent, commit, fail                    bool
		}{
			{label: "before create", original: orig, target: orig, intent: true},
			{label: "create reply lost", original: orig, target: orig, candidate: staged, intent: true, ops: "discard"},
			{label: "before cutover", original: orig, target: orig, candidate: staged, ops: "discard"},
			{label: "after backup", original: old + ":" + backup + ":false:running", candidate: staged, ops: "discard restore"},
			{label: "after stop", original: saved, candidate: staged, ops: "discard restore restart verify"},
			{label: "after promotion", original: saved, candidate: promoted, target: promoted, ops: "discard restore restart verify"},
			{label: "mid rollback", original: saved, ops: "restore restart verify"},
			{label: "restart pending", original: old + ":demo:false:exited", target: old + ":demo:false:exited", ops: "restart verify"},
			{label: "cleanup pending", original: saved, candidate: promoted, target: promoted, commit: true, ops: "health commit"},
			{label: "removed backup", candidate: promoted, target: promoted, commit: true, ops: "health"},
			{label: "health probe failed", original: saved, candidate: promoted, target: promoted, commit: true, ops: "health", fail: true},
			{label: "foreign owner", original: saved, candidate: staged, target: other + ":demo:false:running", fail: true},
			{label: "candidate mismatch", original: saved, candidate: other + ":" + temp + ":false:created", fail: true},
			{label: "missing backup", candidate: promoted, target: promoted, fail: true},
			{label: "backup renamed", original: old + ":unexpected:false:exited", candidate: promoted, target: promoted, fail: true},
		} {
			t.Run(engine+"/"+tc.label, func(t *testing.T) {
				t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
				refs := map[string]string{old: tc.original, next: tc.candidate, temp: tc.candidate, "demo": tc.target}
				actions := map[string]string{
					"rm -f -- '" + next + "'": "discard", "rename -- '" + old + "' 'demo'": "restore",
					"start -- '" + old + "'": "restart", "rm -- '" + old + "'": "commit",
				}
				var ops []string
				conn, _, cleanup := newPipeSSHConn(t, func(raw string, _ ssh.Channel) (mockExecResult, bool) {
					cmd := strings.TrimPrefix(raw, engine+" ")
					switch {
					case strings.Contains(cmd, "AutoRemove"):
						ref := strings.Trim(strings.Split(cmd, " -- ")[1], "'")
						if out := refs[ref]; out != "" {
							return mockExecResult{stdout: out}, false
						}
						missing := "Error: No such container: " + ref
						if engine == "podman" {
							missing = "Error: no such container \"" + ref + "\""
						}
						return mockExecResult{stderr: missing, exitCode: 1}, false
					case strings.Contains(cmd, "json .State"):
						ops = append(ops, "health")
						if tc.fail {
							return mockExecResult{exitCode: 1}, false
						}
						return mockExecResult{stdout: "\"demo\"\n" + `{"Status":"running","Health":{"Status":"healthy"}}`}, false
					case strings.Contains(cmd, "{{.Name}}:{{.State.Status}}"):
						ops = append(ops, "verify")
						return mockExecResult{stdout: "demo:running"}, false
					case strings.Contains(cmd, "{{.State.Running}}"):
						return mockExecResult{stdout: "true:desired"}, false
					}
					action, ok := actions[cmd]
					if !ok {
						t.Errorf("unexpected command %s", cmd)
						return mockExecResult{exitCode: 1}, false
					}
					ops = append(ops, action)
					return mockExecResult{}, false
				})
				defer cleanup()
				r := containerReplacement{conn: conn, binary: engine, name: "demo", original: old, candidate: next, running: true, token: token}
				if tc.intent {
					r.candidate = ""
				}
				unlock, err := r.lock(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				err = r.record(tc.commit)
				unlock()
				if err != nil {
					t.Fatal(err)
				}
				args := map[string]any{"name": "demo", "image": "desired"}
				res, err := CommonContainerExecute(t.Context(), conn, engine, args)
				if (err != nil) != tc.fail || strings.Join(ops, " ") != tc.ops {
					t.Fatalf("got %v, %v; want %q", ops, err, tc.ops)
				}
				_, statErr := os.Stat(r.journal)
				if tc.fail {
					if statErr != nil || res.Status != StatusFailed {
						t.Fatalf("lost journal or wrong status: %v %v", statErr, res)
					}
					return
				}
				if !errors.Is(statErr, os.ErrNotExist) || res.Status != StatusChanged {
					t.Fatalf("pending journal or wrong status: %v %v", statErr, res)
				}
				again, err := CommonContainerExecute(t.Context(), conn, engine, args)
				if err != nil || again.Status != StatusOk || strings.Join(ops, " ") != tc.ops {
					t.Fatalf("replayed recovery: %v %v %v", again, err, ops)
				}
			})
		}
	}
}

func TestContainerRecoveryLockAndCorruption(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	conn, cmds, cleanup := newPipeSSHConn(t, func(string, ssh.Channel) (mockExecResult, bool) { return mockExecResult{exitCode: 1}, false })
	defer cleanup()
	r := containerReplacement{conn: conn, binary: "docker", name: "demo"}
	unlock, err := r.lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	args := map[string]any{"name": "demo", "state": "absent"}
	_, err = CommonContainerExecute(ctx, conn, "docker", args)
	unlock()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.journal, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = CommonContainerExecute(t.Context(), conn, "docker", args); err == nil || len(*cmds) != 0 {
		t.Fatalf("unsafe recovery: %v %v", err, *cmds)
	}
}
