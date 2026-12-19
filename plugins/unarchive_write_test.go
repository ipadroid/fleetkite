package plugins

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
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
