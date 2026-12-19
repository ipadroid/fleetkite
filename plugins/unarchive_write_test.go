package plugins

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type nilClientConn struct {
	plugin.ServerConnection
}

func (nilClientConn) GetClient() *ssh.Client { return nil }

type tarMember struct {
	name string
	dir  bool
	body string
}

func makeTestTar(t *testing.T, members ...tarMember) string {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		hdr := &tar.Header{Name: m.name, Mode: 0644}
		if m.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Mode = 0755
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Size = int64(len(m.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", m.name, err)
		}
		if !m.dir {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatalf("write tar body %s: %v", m.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	archivePath := filepath.Join(t.TempDir(), "bundle.tar")
	if err := os.WriteFile(archivePath, buf.Bytes(), 0600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	return archivePath
}

func TestUnarchiveWriteOutcomeRemote(t *testing.T) {
	p := &UnarchivePlugin{}
	args := map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true}
	var none plugin.WriteOutcome
	probe := remoteStep{"[ -e ", "", 1}
	for _, bad := range []remoteStep{{"[ -e ", "", 2}, {"[ -e ", "unexpected", 0}, {"[ -e ", "unexpected", 1}, {"[ -e ", "", -1}} {
		checkMutation(t, t.Context(), p, args, plugin.StatusFailed, none, bad)
	}
	checkMutation(t, t.Context(), p, args, plugin.StatusOk, none, remoteStep{"[ -e ", "", 0})
	checkMutation(t, withCheckMode(t.Context(), true), p, args, plugin.StatusChanged, none, probe)
	for _, exit := range []int{0, 1, -1} {
		want := plugin.WriteOutcome{Applied: exit == 0, Unconfirmed: exit != 0}
		status := plugin.StatusChanged
		if exit != 0 {
			status = plugin.StatusFailed
		}
		checkMutation(t, t.Context(), p, args, status, want, probe, remoteStep{"tar -xvf ", "", exit})
	}
	verifyPreflight := func(conn plugin.ServerConnection) {
		t.Helper()
		r, w, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		if r.Status != plugin.StatusFailed || err == nil || w != none {
			t.Fatalf("preflight: %+v %+v %v", r, w, err)
		}
	}
	verifyPreflight(&failNthSessionConn{ServerConnection: scriptedRemote(t), failAt: 1})
	verifyPreflight(&failNthSessionConn{ServerConnection: scriptedRemote(t, probe), failAt: 2})
	// Missing SSH client or rejected SFTP subsystem must not trigger extraction.
	args = map[string]any{"src": makeTestTar(t, tarMember{name: "hello", body: "world"}), "dest": "/opt/app"}
	verifyPreflight(nilClientConn{scriptedRemote(t)})
	verifyPreflight(scriptedRemote(t))
}

func TestUnarchiveWriteOutcomeLocal(t *testing.T) {
	good := makeTestTar(t, tarMember{name: "dir", dir: true}, tarMember{name: "dir/file", body: "ok"})
	blocked := tarMember{name: "blocked", body: "cannot overwrite directory"}
	for _, tc := range []struct {
		name, src, status, landed string
	}{
		{"extra_opts", good, plugin.StatusFailed, ""},
		{"unsafe", makeTestTar(t, tarMember{name: "../escape"}), plugin.StatusFailed, ""},
		{"creates", good, plugin.StatusOk, ""},
		{"regular target", good, plugin.StatusFailed, ""},
		{"check", good, plugin.StatusChanged, ""},
		{"success", good, plugin.StatusChanged, "dir/file"},
		{"partial file", makeTestTar(t, tarMember{name: "a", body: "ok"}, blocked), plugin.StatusFailed, "a"},
		{"partial dir", makeTestTar(t, tarMember{name: "a", dir: true}, blocked), plugin.StatusFailed, "a"},
		{"partial nested dir", makeTestTar(t, tarMember{name: "a/b", dir: true}, blocked), plugin.StatusFailed, "a/b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dest := filepath.Join(root, "out")
			args := map[string]any{"src": tc.src, "dest": dest}
			switch tc.name {
			case "extra_opts":
				args["extra_opts"] = "--strip-components=1"
			case "creates":
				args["creates"] = tc.src
			case "regular target":
				if err := os.WriteFile(dest, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "partial file", "partial dir", "partial nested dir":
				if err := os.MkdirAll(filepath.Join(dest, "blocked"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			ctx := plugin.WithLocalConnection(withCheckMode(t.Context(), tc.name == "check"), root)
			res, w, err := (&UnarchivePlugin{}).ExecuteWithWriteOutcome(ctx, nil, args)
			if res.Status != tc.status || (err != nil) != (tc.status == plugin.StatusFailed) || w != (plugin.WriteOutcome{Applied: tc.landed != ""}) {
				t.Fatalf("%+v writes=%+v err=%v", res, w, err)
			}
			if tc.landed == "" {
				if _, err := os.Stat(dest); tc.name != "regular target" && !os.IsNotExist(err) {
					t.Fatalf("unexpected destination: %v", err)
				}
				return
			}
			path := filepath.Join(dest, tc.landed)
			if tc.name == "partial dir" || tc.name == "partial nested dir" {
				if info, err := os.Stat(path); err != nil || !info.IsDir() {
					t.Fatalf("dir: %v %v", info, err)
				}
			} else if data, err := os.ReadFile(path); err != nil || string(data) != "ok" {
				t.Fatalf("file: %q %v", data, err)
			}
		})
	}
}

func TestUnarchiveOptionValidation(t *testing.T) {
	p := &UnarchivePlugin{}
	var none plugin.WriteOutcome
	base := func(k string, v any) map[string]any {
		args := map[string]any{"src": "/remote/app.tar", "dest": "/opt/app"}
		args[k] = v
		return args
	}

	// 错误类型、null 及非法布尔：Validate 和 ExecuteWithWriteOutcome（远程/本地）均须拒绝且不泄露值。
	cases := []struct {
		name      string
		args      map[string]any
		field     string
		forbidden string
		allowVal  bool
	}{
		{"src null", base("src", nil), "src", "", false},
		{"src wrong type", base("src", 12345), "src", "12345", false},
		{"dest null", base("dest", nil), "dest", "", false},
		{"dest wrong type", base("dest", true), "dest", "true", false},
		{"creates null", base("creates", nil), "creates", "", false},
		{"creates wrong type", base("creates", 987), "creates", "987", false},
		{"extra_opts null", base("extra_opts", nil), "extra_opts", "", false},
		{"extra_opts wrong type", base("extra_opts", []string{"-v"}), "extra_opts", "-v", false},
		{"owner null", base("owner", nil), "owner", "", false},
		{"owner wrong type", base("owner", 1001), "owner", "1001", false},
		{"group null", base("group", nil), "group", "", false},
		{"group wrong type", base("group", 1002), "group", "1002", false},
		{"mode null", base("mode", nil), "mode", "", false},
		{"mode wrong type", base("mode", 755), "mode", "755", false},
		{"remote_src null", base("remote_src", nil), "remote_src", "", false},
		{"remote_src wrong type", base("remote_src", 222), "remote_src", "222", false},
		{"remote_src invalid string", base("remote_src", "secret-maybe"), "remote_src", "secret-maybe", false},
		{"remote_src template", base("remote_src", "{{ is_remote }}"), "remote_src", "is_remote", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			valErr := p.Validate(tc.args)
			if tc.allowVal {
				if valErr != nil {
					t.Fatalf("Validate unexpected error: %v", valErr)
				}
			} else {
				if valErr == nil || !strings.Contains(valErr.Error(), tc.field) {
					t.Fatalf("Validate err=%v, want field %q", valErr, tc.field)
				}
				if tc.forbidden != "" && strings.Contains(valErr.Error(), tc.forbidden) {
					t.Fatalf("Validate err leaked value %q: %v", tc.forbidden, valErr)
				}
			}

			// 传入 nil 连接，证明参数错误在任何连接与写入前返回。
			res, w, err := p.ExecuteWithWriteOutcome(t.Context(), nil, tc.args)
			if res.Status != plugin.StatusFailed || w != none || err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("remote Execute: res=%+v writes=%+v err=%v", res, w, err)
			}
			if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("remote Execute err leaked value %q: %v", tc.forbidden, err)
			}

			// 本地模式同样在任何写入前拒绝。
			root := t.TempDir()
			localArgs := make(map[string]any, len(tc.args))
			for k, v := range tc.args {
				localArgs[k] = v
			}
			if tc.field != "dest" {
				localArgs["dest"] = filepath.Join(root, "out")
			}
			res, w, err = p.ExecuteWithWriteOutcome(plugin.WithLocalConnection(t.Context(), root), nil, localArgs)
			if res.Status != plugin.StatusFailed || w != none || err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("local Execute: res=%+v writes=%+v err=%v", res, w, err)
			}
			if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("local Execute err leaked value %q: %v", tc.forbidden, err)
			}
			if _, statErr := os.Stat(filepath.Join(root, "out")); !os.IsNotExist(statErr) {
				t.Fatalf("local Execute created dest: %v", statErr)
			}
		})
	}

	// 支持的布尔值与布尔字符串应保持原有合法行为，并在 check mode 下零写返回 changed。
	for _, val := range []any{true, false, "yes", "YES", "true", "1", "no", "NO", "false", "0"} {
		args := base("remote_src", val)
		if err := p.Validate(args); err != nil {
			t.Fatalf("Validate(%#v) failed: %v", val, err)
		}
		res, w, err := p.ExecuteWithWriteOutcome(withCheckMode(t.Context(), true), nil, args)
		if err != nil || res.Status != plugin.StatusChanged || w != none {
			t.Fatalf("check mode(%#v): res=%+v writes=%+v err=%v", val, res, w, err)
		}
	}
}
