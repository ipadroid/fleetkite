package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"reflect"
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

func TestUserValidationModesAndInvalidArgs(t *testing.T) {
	p := &UserPlugin{}

	// 1. Validate 允许未渲染模板；ValidateRendered 与 ExecuteWithWriteOutcome 严格拒绝。
	templateCases := []struct {
		name  string
		args  map[string]any
		field string
	}{
		{"name", map[string]any{"name": "{{ user_name }}"}, "name"},
		{"state", map[string]any{"name": "alice", "state": "{{ user_state }}"}, "state"},
		{"uid", map[string]any{"name": "alice", "uid": "{{ user_uid }}"}, "uid"},
		{"groups", map[string]any{"name": "alice", "groups": "{{ user_groups }}"}, "groups"},
		{"create_home", map[string]any{"name": "alice", "create_home": "{{ make_home }}"}, "create_home"},
		{"remove", map[string]any{"name": "alice", "state": "absent", "remove": "{{ rm_home }}"}, "remove"},
	}
	for _, tc := range templateCases {
		t.Run("template/"+tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err != nil {
				t.Fatalf("Validate should allow template for %s: %v", tc.field, err)
			}
			if err := p.ValidateRendered(tc.args); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("ValidateRendered should reject template for %s, got: %v", tc.field, err)
			}
			res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), failOnIOConn(t), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.field) || res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("ExecuteWithWriteOutcome should fail without I/O for %s: res=%+v writes=%+v err=%v", tc.field, res, writes, err)
			}
		})
	}

	// 2. 合法 uid 输入：uint32 范围十进制字符串及 YAML/JSON 整数输入。
	validUIDs := []struct {
		name string
		uid  any
		want string
	}{
		{"string zero", "0", "0"},
		{"string normal", "1001", "1001"},
		{"string max", "4294967295", "4294967295"},
		{"int", int(1001), "1001"},
		{"int8", int8(42), "42"},
		{"int16", int16(1001), "1001"},
		{"int32", int32(1001), "1001"},
		{"int64", int64(4294967295), "4294967295"},
		{"uint", uint(1001), "1001"},
		{"uint8", uint8(7), "7"},
		{"uint16", uint16(1001), "1001"},
		{"uint32", uint32(4294967295), "4294967295"},
		{"uint64", uint64(4294967295), "4294967295"},
		{"json number", json.Number("1001"), "1001"},
		{"json float64 integer", float64(1001), "1001"},
	}
	for _, tc := range validUIDs {
		t.Run("valid_uid/"+tc.name, func(t *testing.T) {
			args := map[string]any{"name": "alice", "uid": tc.uid}
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Fatalf("ValidateRendered failed: %v", err)
			}
			opts, err := parseUserOptions(args, false)
			if err != nil || opts.uid != tc.want {
				t.Fatalf("parseUserOptions uid=%q err=%v, want %q", opts.uid, err, tc.want)
			}
		})
	}

	// 3. 非法参数在 Validate / ValidateRendered / ExecuteWithWriteOutcome 均被拒绝，且错误信息包含字段名、不回显原始值、不触发 I/O。
	const secret = "sentinel-raw-value"
	invalidCases := []struct {
		name  string
		args  map[string]any
		field string
		leak  string
	}{
		{"name non-string", map[string]any{"name": 123}, "name", "123"},
		{"name empty", map[string]any{"name": ""}, "name", ""},
		{"name invalid", map[string]any{"name": secret + "!"}, "name", secret},
		{"state non-string", map[string]any{"name": "alice", "state": true}, "state", "true"},
		{"state invalid", map[string]any{"name": "alice", "state": secret}, "state", secret},
		{"uid empty", map[string]any{"name": "alice", "uid": ""}, "uid", ""},
		{"uid non-numeric", map[string]any{"name": "alice", "uid": secret}, "uid", secret},
		{"uid negative string", map[string]any{"name": "alice", "uid": "-1"}, "uid", "-1"},
		{"uid plus string", map[string]any{"name": "alice", "uid": "+1001"}, "uid", "+1001"},
		{"uid space string", map[string]any{"name": "alice", "uid": " 1001 "}, "uid", " 1001 "},
		{"uid overflow string", map[string]any{"name": "alice", "uid": "4294967296"}, "uid", "4294967296"},
		{"uid negative int", map[string]any{"name": "alice", "uid": -5}, "uid", "-5"},
		{"uid overflow int64", map[string]any{"name": "alice", "uid": int64(math.MaxUint32) + 1}, "uid", "4294967296"},
		{"uid overflow uint64", map[string]any{"name": "alice", "uid": uint64(math.MaxUint32) + 1}, "uid", "4294967296"},
		{"uid float fraction", map[string]any{"name": "alice", "uid": float64(1001.5)}, "uid", "1001.5"},
		{"uid float negative", map[string]any{"name": "alice", "uid": float64(-1)}, "uid", "-1"},
		{"uid float overflow", map[string]any{"name": "alice", "uid": float64(math.MaxUint32) + 1}, "uid", "4294967296"},
		{"uid float NaN", map[string]any{"name": "alice", "uid": math.NaN()}, "uid", "NaN"},
		{"uid float Inf", map[string]any{"name": "alice", "uid": math.Inf(1)}, "uid", "Inf"},
		{"uid json number fraction", map[string]any{"name": "alice", "uid": json.Number("1001.5")}, "uid", "1001.5"},
		{"uid json number sci", map[string]any{"name": "alice", "uid": json.Number("1e3")}, "uid", "1e3"},
		{"uid float32", map[string]any{"name": "alice", "uid": float32(1001)}, "uid", "1001"},
		{"uid bool", map[string]any{"name": "alice", "uid": true}, "uid", "true"},
		{"uid nil", map[string]any{"name": "alice", "uid": nil}, "uid", "nil"},
		{"group non-string", map[string]any{"name": "alice", "group": 123}, "group", "123"},
		{"groups non-slice", map[string]any{"name": "alice", "groups": secret}, "groups", secret},
		{"groups nil", map[string]any{"name": "alice", "groups": nil}, "groups", "nil"},
		{"shell non-string", map[string]any{"name": "alice", "shell": 42}, "shell", "42"},
		{"home non-string", map[string]any{"name": "alice", "home": false}, "home", "false"},
		{"comment non-string", map[string]any{"name": "alice", "comment": 99}, "comment", "99"},
		{"password non-string", map[string]any{"name": "alice", "password": 88}, "password", "88"},
		{"create_home invalid", map[string]any{"name": "alice", "create_home": secret}, "create_home", secret},
		{"remove invalid", map[string]any{"name": "alice", "remove": secret}, "remove", secret},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			for _, err := range []error{p.Validate(tc.args), p.ValidateRendered(tc.args)} {
				if err == nil || !strings.Contains(err.Error(), tc.field) {
					t.Fatalf("expected error mentioning %q, got: %v", tc.field, err)
				}
				if tc.leak != "" && strings.Contains(err.Error(), tc.leak) {
					t.Fatalf("error echoed raw value %q: %v", tc.leak, err)
				}
			}
			res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), failOnIOConn(t), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.field) || res.Status != plugin.StatusFailed || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("ExecuteWithWriteOutcome should fail without I/O for %s: res=%+v writes=%+v err=%v", tc.field, res, writes, err)
			}
			if tc.leak != "" && strings.Contains(err.Error(), tc.leak) {
				t.Fatalf("ExecuteWithWriteOutcome echoed raw value %q: %v", tc.leak, err)
			}
		})
	}
}

func TestUserDefaultsGroupsAndNoInputMutation(t *testing.T) {
	p, ctx := &UserPlugin{}, t.Context()
	missing := remoteStep{"getent passwd", "", 2}
	exists := remoteStep{"getent passwd", "exists", 0}
	infoWithWheel := remoteStep{"id -Gn", "1001:1001:/bin/bash:/home/alice:Alice:alice,wheel:alice", 0}

	// create_home 默认 true (-m)，显式 false 为 -M。
	createDefault := map[string]any{"name": "alice", "uid": 1001}
	snapshot := map[string]any{"name": "alice", "uid": 1001}
	conn, _ := newMockSSHServer(t, func(command string) (string, string, int) {
		switch {
		case strings.HasPrefix(command, "getent passwd "):
			return "", "", 2
		case command == "useradd -m -u '1001' -- 'alice'":
			return "", "", 0
		default:
			t.Errorf("unexpected command: %q", command)
			return "", "", 127
		}
	})
	res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, createDefault)
	if err != nil || res.Status != plugin.StatusChanged || writes != (plugin.WriteOutcome{Applied: true}) {
		t.Fatalf("default create failed: res=%+v writes=%+v err=%v", res, writes, err)
	}
	if !reflect.DeepEqual(createDefault, snapshot) {
		t.Fatalf("args mutated: got %#v, want %#v", createDefault, snapshot)
	}

	// remove 默认 false (userdel -f)，显式 true 为 userdel -r -f。
	checkMutation(t, ctx, p, map[string]any{"name": "alice", "state": "absent"}, plugin.StatusChanged, plugin.WriteOutcome{Applied: true}, exists, remoteStep{"userdel -f -- 'alice'", "", 0})
	checkMutation(t, ctx, p, map[string]any{"name": "alice", "state": "absent", "remove": true}, plugin.StatusChanged, plugin.WriteOutcome{Applied: true}, exists, remoteStep{"userdel -r -f -- 'alice'", "", 0})
	checkMutation(t, ctx, p, map[string]any{"name": "alice", "create_home": false}, plugin.StatusChanged, plugin.WriteOutcome{Applied: true}, missing, remoteStep{"useradd -M -- 'alice'", "", 0})

	// groups 省略不修改附加组；显式空列表清空附加组。
	checkMutation(t, ctx, p, map[string]any{"name": "alice"}, plugin.StatusOk, plugin.WriteOutcome{}, exists, infoWithWheel)
	checkMutation(t, ctx, p, map[string]any{"name": "alice", "groups": []string{}}, plugin.StatusChanged, plugin.WriteOutcome{Applied: true}, exists, infoWithWheel, remoteStep{"usermod -G '' 'alice'", "", 0})
}

func failOnIOConn(t *testing.T) plugin.ServerConnection {
	t.Helper()
	conn, _ := newMockSSHServer(t, func(command string) (string, string, int) {
		t.Errorf("unexpected remote command on invalid args: %q", command)
		return "", "", 127
	})
	return conn
}
