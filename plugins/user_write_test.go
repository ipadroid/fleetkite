package plugins

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

func TestUserWriteOutcomeContractAndCheckMode(t *testing.T) {
	p := &UserPlugin{}
	var _ plugin.WriteAwarePlugin = p
	if plugin.SupportsCheckMode(p) {
		t.Fatal("user plugin must not declare SupportsCheckMode")
	}

	t.Run("ExecuteWithWriteOutcome skips in check mode", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			return "", "", 0
		})
		ctx := context.WithValue(context.Background(), plugin.ContextKeyCheckMode, true)
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{"name": "alice", "state": "present"})
		if err != nil || res.Status != plugin.StatusSkipped {
			t.Fatalf("got res=%+v err=%v; want skipped", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("writes=%+v; want zero", writes)
		}
		if len(*cmds) != 0 {
			t.Fatalf("check mode ran commands: %v", *cmds)
		}
	})

	t.Run("Execute wrapper skips in check mode", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			return "", "", 0
		})
		ctx := context.WithValue(context.Background(), plugin.ContextKeyCheckMode, true)
		res, err := p.Execute(ctx, conn, map[string]any{"name": "alice", "state": "absent"})
		if err != nil || res.Status != plugin.StatusSkipped {
			t.Fatalf("got res=%+v err=%v; want skipped", res, err)
		}
		if len(*cmds) != 0 {
			t.Fatalf("check mode ran commands: %v", *cmds)
		}
	})
}

func TestUserWriteOutcomePreWriteFailures(t *testing.T) {
	p := &UserPlugin{}

	t.Run("validate error", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "bad user"})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{}) || len(*cmds) != 0 {
			t.Fatalf("writes=%+v cmds=%v; want zero", writes, *cmds)
		}
	})

	t.Run("invalid uid", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "alice", "uid": "not-a-number"})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{}) || len(*cmds) != 0 {
			t.Fatalf("writes=%+v cmds=%v; want zero", writes, *cmds)
		}
	})

	t.Run("canceled context before probe", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			return "", "", 0
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, map[string]any{"name": "alice", "state": "present"})
		if !errors.Is(err, context.Canceled) || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want context.Canceled", res, err)
		}
		if writes != (plugin.WriteOutcome{}) || len(*cmds) != 0 {
			t.Fatalf("writes=%+v cmds=%v; want zero", writes, *cmds)
		}
	})

	t.Run("read-only idempotent absent", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(string) (string, string, int) {
			return "not_exists\n", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "ghost", "state": "absent"})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("got res=%+v err=%v; want ok", res, err)
		}
		if writes != (plugin.WriteOutcome{}) || len(*cmds) != 1 {
			t.Fatalf("writes=%+v cmds=%v; want zero writes and single probe", writes, *cmds)
		}
	})

	t.Run("read-only idempotent present", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			if strings.Contains(cmd, "getent passwd") {
				return "1001:1001:/bin/bash:/home/alice:Alice:alice,wheel:alice\n", "", 0
			}
			if strings.HasPrefix(cmd, "getent group ") {
				return "1001\n", "", 0
			}
			t.Fatalf("unexpected write command: %s", cmd)
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"name":    "alice",
			"uid":     1001,
			"group":   "alice",
			"groups":  []string{"wheel"},
			"shell":   "/bin/bash",
			"home":    "/home/alice",
			"comment": "Alice",
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("got res=%+v err=%v; want ok", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("writes=%+v; want zero", writes)
		}
		for _, cmd := range *cmds {
			if strings.HasPrefix(cmd, "usermod") || strings.HasPrefix(cmd, "useradd") {
				t.Fatalf("unexpected mutation command: %s", cmd)
			}
		}
	})
}

func TestUserWriteOutcomeQueryFailuresBlockWrites(t *testing.T) {
	p := &UserPlugin{}

	cases := []struct {
		name        string
		args        map[string]any
		handler     func(cmd string) (string, string, int)
		wantMissing bool
		wantExit    bool
	}{
		{
			name: "present id probe exit error",
			args: map[string]any{"name": "alice", "state": "present"},
			handler: func(string) (string, string, int) {
				return "probe failed", "", 2
			},
			wantExit: true,
		},
		{
			name: "present id probe dropped reply",
			args: map[string]any{"name": "alice", "state": "present"},
			handler: func(string) (string, string, int) {
				return "", "", -1
			},
			wantMissing: true,
		},
		{
			name: "present id probe invalid output",
			args: map[string]any{"name": "alice", "state": "present"},
			handler: func(string) (string, string, int) {
				return "maybe_exists\n", "", 0
			},
		},
		{
			name: "absent id probe invalid output",
			args: map[string]any{"name": "alice", "state": "absent"},
			handler: func(string) (string, string, int) {
				return "\n", "", 0
			},
		},
		{
			name: "userinfo query dropped reply",
			args: map[string]any{"name": "alice", "shell": "/bin/sh"},
			handler: func(cmd string) (string, string, int) {
				if strings.HasPrefix(cmd, "id ") {
					return "exists\n", "", 0
				}
				return "", "", -1
			},
			wantMissing: true,
		},
		{
			name: "userinfo query malformed fields",
			args: map[string]any{"name": "alice", "shell": "/bin/sh"},
			handler: func(cmd string) (string, string, int) {
				if strings.HasPrefix(cmd, "id ") {
					return "exists\n", "", 0
				}
				return "1001:1001:only-three\n", "", 0
			},
		},
		{
			name: "userinfo query empty uid",
			args: map[string]any{"name": "alice", "shell": "/bin/sh"},
			handler: func(cmd string) (string, string, int) {
				if strings.HasPrefix(cmd, "id ") {
					return "exists\n", "", 0
				}
				return ":1001:/bin/bash:/home/alice::alice:alice\n", "", 0
			},
		},
		{
			name: "group query dropped reply",
			args: map[string]any{"name": "alice", "group": "devs"},
			handler: func(cmd string) (string, string, int) {
				if strings.HasPrefix(cmd, "id ") {
					return "exists\n", "", 0
				}
				if strings.Contains(cmd, "getent passwd") {
					return "1001:1001:/bin/bash:/home/alice:Alice:alice:alice\n", "", 0
				}
				return "", "", -1
			},
			wantMissing: true,
		},
		{
			name: "group query empty output",
			args: map[string]any{"name": "alice", "group": "devs"},
			handler: func(cmd string) (string, string, int) {
				if strings.HasPrefix(cmd, "id ") {
					return "exists\n", "", 0
				}
				if strings.Contains(cmd, "getent passwd") {
					return "1001:1001:/bin/bash:/home/alice:Alice:alice:alice\n", "", 0
				}
				return "\n", "", 0
			},
		},
		{
			name: "group query invalid gid",
			args: map[string]any{"name": "alice", "group": "devs"},
			handler: func(cmd string) (string, string, int) {
				if strings.HasPrefix(cmd, "id ") {
					return "exists\n", "", 0
				}
				if strings.Contains(cmd, "getent passwd") {
					return "1001:1001:/bin/bash:/home/alice:Alice:alice:alice\n", "", 0
				}
				return "not-a-gid\n", "", 0
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, cmds := newMockSSHServer(t, tc.handler)
			res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, tc.args)
			if err == nil || res.Status != plugin.StatusFailed {
				t.Fatalf("got res=%+v err=%v; want failed", res, err)
			}
			if writes != (plugin.WriteOutcome{}) {
				t.Fatalf("writes=%+v; want zero", writes)
			}
			for _, cmd := range *cmds {
				if strings.HasPrefix(cmd, "useradd") || strings.HasPrefix(cmd, "usermod") || strings.HasPrefix(cmd, "userdel") {
					t.Fatalf("query failure must not proceed to write: %s", cmd)
				}
			}
			if tc.wantMissing {
				var missing *ssh.ExitMissingError
				if !errors.As(err, &missing) {
					t.Fatalf("err=%v; want ssh.ExitMissingError", err)
				}
			}
			if tc.wantExit {
				var exitErr *ssh.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("err=%v; want ssh.ExitError", err)
				}
			}
		})
	}
}

func TestUserWriteOutcomeMutationsAndRedaction(t *testing.T) {
	p := &UserPlugin{}
	const secretPass = "$6$super-secret-hash-value"
	const secretOutput = "raw-output-must-not-leak"

	t.Run("useradd success", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "not_exists\n", "", 0
			}
			if strings.HasPrefix(cmd, "useradd ") {
				return "created\n", "", 0
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "alice", "password": secretPass})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("got res=%+v err=%v; want changed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: false}) {
			t.Fatalf("writes=%+v; want applied only", writes)
		}
	})

	t.Run("useradd failure redacts command and output", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "not_exists\n", "", 0
			}
			return secretOutput, "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "alice", "password": secretPass})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: false, Unconfirmed: true}) {
			t.Fatalf("writes=%+v; want unconfirmed only", writes)
		}
		if !strings.Contains(err.Error(), "useradd command failed") {
			t.Fatalf("err=%q; want operation name", err.Error())
		}
		if strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), secretOutput) {
			t.Fatalf("err leaked sensitive content: %q", err.Error())
		}
		if stdout, _ := res.Data["stdout"].(string); strings.Contains(stdout, secretOutput) {
			t.Fatalf("stdout leaked failed command output: %q", stdout)
		}
		var exitErr *ssh.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("err=%v; want wrapped ssh.ExitError", err)
		}
	})

	t.Run("useradd dropped reply", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "not_exists\n", "", 0
			}
			return "", "", -1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"name": "alice", "password": secretPass})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: false, Unconfirmed: true}) {
			t.Fatalf("writes=%+v; want unconfirmed only", writes)
		}
		if !strings.Contains(err.Error(), "useradd command failed") {
			t.Fatalf("err=%q; want operation name", err.Error())
		}
		if strings.Contains(err.Error(), secretPass) {
			t.Fatalf("err leaked password: %q", err.Error())
		}
		var missing *ssh.ExitMissingError
		if !errors.As(err, &missing) {
			t.Fatalf("err=%v; want ssh.ExitMissingError", err)
		}
	})

	t.Run("userdel success and dropped reply", func(t *testing.T) {
		connOK, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			return "", "", 0
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), connOK, map[string]any{"name": "alice", "state": "absent", "remove": true})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("got res=%+v err=%v; want changed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: false}) {
			t.Fatalf("writes=%+v; want applied only", writes)
		}

		connDrop, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			return "", "", -1
		})
		res, writes, err = p.ExecuteWithWriteOutcome(context.Background(), connDrop, map[string]any{"name": "alice", "state": "absent"})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: false, Unconfirmed: true}) {
			t.Fatalf("writes=%+v; want unconfirmed only", writes)
		}
		if !strings.Contains(err.Error(), "userdel command failed") {
			t.Fatalf("err=%q; want operation name", err.Error())
		}
		var missing *ssh.ExitMissingError
		if !errors.As(err, &missing) {
			t.Fatalf("err=%v; want ssh.ExitMissingError", err)
		}
	})

	t.Run("usermod aggregates partial success and failure with redaction", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			if strings.Contains(cmd, "getent passwd") {
				return "1001:1001:/bin/bash:/home/alice:Old:alice:alice\n", "", 0
			}
			if strings.HasPrefix(cmd, "usermod -s ") {
				return "shell updated", "", 0
			}
			if strings.HasPrefix(cmd, "usermod -p ") {
				return secretOutput, "", 1
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"name":     "alice",
			"shell":    "/bin/sh",
			"password": secretPass,
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: true}) {
			t.Fatalf("writes=%+v; want applied and unconfirmed", writes)
		}
		if !strings.Contains(err.Error(), "usermod command failed") {
			t.Fatalf("err=%q; want operation name", err.Error())
		}
		if strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), secretOutput) {
			t.Fatalf("err leaked sensitive content: %q", err.Error())
		}
		stdout, _ := res.Data["stdout"].(string)
		if !strings.Contains(stdout, "shell updated") || strings.Contains(stdout, secretOutput) {
			t.Fatalf("stdout=%q; want prior output only", stdout)
		}
	})

	t.Run("usermod aggregates success and dropped reply", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			if strings.Contains(cmd, "getent passwd") {
				return "1001:1001:/bin/bash:/home/alice:Old:alice:alice\n", "", 0
			}
			if strings.HasPrefix(cmd, "usermod -s ") {
				return "", "", 0
			}
			if strings.HasPrefix(cmd, "usermod -c ") {
				return "", "", -1
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"name":    "alice",
			"shell":   "/bin/sh",
			"comment": "New",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: true}) {
			t.Fatalf("writes=%+v; want applied and unconfirmed", writes)
		}
		if !strings.Contains(err.Error(), "usermod command failed") {
			t.Fatalf("err=%q; want operation name", err.Error())
		}
		var missing *ssh.ExitMissingError
		if !errors.As(err, &missing) {
			t.Fatalf("err=%v; want ssh.ExitMissingError", err)
		}
	})

	t.Run("session open failure before write preserves prior outcome", func(t *testing.T) {
		// 第 1 次为 id，第 2 次为 getent passwd，第 3 次为首个 usermod（写前失败 -> 零写）
		base1, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			if strings.Contains(cmd, "getent passwd") {
				return "1001:1001:/bin/bash:/home/alice:Old:alice:alice\n", "", 0
			}
			return "", "", 0
		})
		conn1 := &failNthSessionConn{ServerConnection: base1, failAt: 3}
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn1, map[string]any{"name": "alice", "shell": "/bin/sh"})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("writes=%+v; want zero", writes)
		}

		// 第 4 次为第二个 usermod 写前失败 -> 保留首个已确认写入
		base2, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "id ") {
				return "exists\n", "", 0
			}
			if strings.Contains(cmd, "getent passwd") {
				return "1001:1001:/bin/bash:/home/alice:Old:alice:alice\n", "", 0
			}
			return "", "", 0
		})
		conn2 := &failNthSessionConn{ServerConnection: base2, failAt: 4}
		res, writes, err = p.ExecuteWithWriteOutcome(context.Background(), conn2, map[string]any{"name": "alice", "shell": "/bin/sh", "comment": "New"})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("got res=%+v err=%v; want failed", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: false}) {
			t.Fatalf("writes=%+v; want applied only", writes)
		}
	})
}
