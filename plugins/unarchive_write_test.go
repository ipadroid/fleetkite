package plugins

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

var _ plugin.WriteAwarePlugin = (*UnarchivePlugin)(nil)

type nilClientConn struct {
	plugin.ServerConnection
}

func (nilClientConn) GetClient() *ssh.Client { return nil }

func makeTestTar(t *testing.T, members []struct {
	name string
	dir  bool
	body string
}) string {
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
	localArchive := makeTestTar(t, []struct {
		name string
		dir  bool
		body string
	}{{name: "hello.txt", body: "hi"}})

	var (
		none        plugin.WriteOutcome
		applied     = plugin.WriteOutcome{Applied: true}
		unconfirmed = plugin.WriteOutcome{Unconfirmed: true}
	)

	cases := []struct {
		name        string
		args        map[string]any
		checkMode   bool
		probeOut    string
		probeExit   int
		failSession int32
		extractExit int
		nilClient   bool
		wantStatus  string
		wantWrites  plugin.WriteOutcome
		wantErr     bool
		wantExtract bool
	}{
		{
			name:        "creates exists",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   0,
			wantStatus:  plugin.StatusOk,
			wantWrites:  none,
			wantExtract: false,
		},
		{
			name:        "creates probe exit 2 stops",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   2,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "creates probe unexpected output on 0 stops",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeOut:    "noise",
			probeExit:   0,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "creates probe unexpected output on 1 stops",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeOut:    "noise",
			probeExit:   1,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "creates probe drop receipt stops",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   -1,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "creates probe session error stops",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			failSession: 1,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "check mode",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			checkMode:   true,
			probeExit:   1,
			wantStatus:  plugin.StatusChanged,
			wantWrites:  none,
			wantExtract: false,
		},
		{
			name:        "missing upload client rejects local src",
			args:        map[string]any{"src": localArchive, "dest": "/opt/app", "remote_src": false},
			nilClient:   true,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "staging upload failure is not target write",
			args:        map[string]any{"src": localArchive, "dest": "/opt/app", "remote_src": false},
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "extract session open error stays zero",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   1,
			failSession: 2,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  none,
			wantErr:     true,
			wantExtract: false,
		},
		{
			name:        "extract exit error is unconfirmed",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   1,
			extractExit: 1,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  unconfirmed,
			wantErr:     true,
			wantExtract: true,
		},
		{
			name:        "extract drop receipt is unconfirmed",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   1,
			extractExit: -1,
			wantStatus:  plugin.StatusFailed,
			wantWrites:  unconfirmed,
			wantErr:     true,
			wantExtract: true,
		},
		{
			name:        "extract success is applied",
			args:        map[string]any{"src": "/remote/app.tar", "dest": "/opt/app", "creates": "/opt/app/ok", "remote_src": true},
			probeExit:   1,
			extractExit: 0,
			wantStatus:  plugin.StatusChanged,
			wantWrites:  applied,
			wantExtract: true,
		},
	}

	p := &UnarchivePlugin{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "[ -e ") {
					return tc.probeOut, "", tc.probeExit
				}
				return "", "", tc.extractExit
			})
			if tc.failSession > 0 {
				conn = &failNthSessionConn{ServerConnection: conn, failAt: tc.failSession}
			}
			if tc.nilClient {
				conn = nilClientConn{ServerConnection: conn}
			}
			ctx := context.Background()
			if tc.checkMode {
				ctx = withCheckMode(ctx, true)
			}
			res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, tc.wantErr)
			}
			if res.Status != tc.wantStatus {
				t.Fatalf("status=%q, want %q", res.Status, tc.wantStatus)
			}
			if writes != tc.wantWrites {
				t.Fatalf("writes=%+v, want %+v", writes, tc.wantWrites)
			}
			sawExtract := false
			for _, cmd := range *recorded {
				if strings.Contains(cmd, "tar -") || strings.Contains(cmd, "unzip ") {
					sawExtract = true
					break
				}
			}
			if sawExtract != tc.wantExtract {
				t.Fatalf("sawExtract=%v, want %v (cmds=%v)", sawExtract, tc.wantExtract, *recorded)
			}
		})
	}
}

func TestUnarchiveWriteOutcomeLocal(t *testing.T) {
	var (
		none    plugin.WriteOutcome
		applied = plugin.WriteOutcome{Applied: true}
	)

	goodArchive := makeTestTar(t, []struct {
		name string
		dir  bool
		body string
	}{
		{name: "dir", dir: true},
		{name: "dir/file.txt", body: "ok"},
	})
	unsafeArchive := makeTestTar(t, []struct {
		name string
		dir  bool
		body string
	}{{name: "../escape.txt", body: "bad"}})
	partialFileArchive := makeTestTar(t, []struct {
		name string
		dir  bool
		body string
	}{
		{name: "a.txt", body: "landed"},
		{name: "b.txt", body: "blocked-by-dir"},
	})
	partialDirArchive := makeTestTar(t, []struct {
		name string
		dir  bool
		body string
	}{
		{name: "createdir", dir: true},
		{name: "zblocked", body: "blocked-by-dir"},
	})

	cases := []struct {
		name       string
		src        string
		extraOpts  string
		checkMode  bool
		setupDest  func(t *testing.T, dest string) map[string]any
		wantStatus string
		wantWrites plugin.WriteOutcome
		wantErr    bool
		verify     func(t *testing.T, dest string)
	}{
		{
			name:       "extra_opts rejected before write",
			src:        goodArchive,
			extraOpts:  "--strip-components=1",
			wantStatus: plugin.StatusFailed,
			wantWrites: none,
			wantErr:    true,
		},
		{
			name:       "unsafe member rejected before write",
			src:        unsafeArchive,
			wantStatus: plugin.StatusFailed,
			wantWrites: none,
			wantErr:    true,
		},
		{
			name: "creates exists",
			src:  goodArchive,
			setupDest: func(t *testing.T, dest string) map[string]any {
				marker := filepath.Join(dest, "exists")
				if err := os.MkdirAll(dest, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(marker, []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
				return map[string]any{"creates": marker}
			},
			wantStatus: plugin.StatusOk,
			wantWrites: none,
		},
		{
			name:       "dest is regular file rejected before write",
			src:        goodArchive,
			setupDest: func(t *testing.T, dest string) map[string]any {
				if err := os.WriteFile(dest, []byte("not-dir"), 0600); err != nil {
					t.Fatal(err)
				}
				return nil
			},
			wantStatus: plugin.StatusFailed,
			wantWrites: none,
			wantErr:    true,
		},
		{
			name:       "check mode leaves target untouched",
			src:        goodArchive,
			checkMode:  true,
			wantStatus: plugin.StatusChanged,
			wantWrites: none,
			verify: func(t *testing.T, dest string) {
				if _, err := os.Stat(dest); !os.IsNotExist(err) {
					t.Fatalf("expected dest not created in check mode, err=%v", err)
				}
			},
		},
		{
			name:       "success creates dir and file",
			src:        goodArchive,
			wantStatus: plugin.StatusChanged,
			wantWrites: applied,
			verify: func(t *testing.T, dest string) {
				data, err := os.ReadFile(filepath.Join(dest, "dir", "file.txt"))
				if err != nil || string(data) != "ok" {
					t.Fatalf("extracted file mismatch: data=%q err=%v", data, err)
				}
			},
		},
		{
			name: "partial file landing preserves applied",
			src:  partialFileArchive,
			setupDest: func(t *testing.T, dest string) map[string]any {
				if err := os.MkdirAll(filepath.Join(dest, "b.txt"), 0700); err != nil {
					t.Fatal(err)
				}
				return nil
			},
			wantStatus: plugin.StatusFailed,
			wantWrites: applied,
			wantErr:    true,
			verify: func(t *testing.T, dest string) {
				if _, err := os.Stat(filepath.Join(dest, "a.txt")); err != nil {
					t.Fatalf("expected a.txt landed: %v", err)
				}
			},
		},
		{
			name: "partial dir landing preserves applied",
			src:  partialDirArchive,
			setupDest: func(t *testing.T, dest string) map[string]any {
				if err := os.MkdirAll(filepath.Join(dest, "zblocked"), 0700); err != nil {
					t.Fatal(err)
				}
				return nil
			},
			wantStatus: plugin.StatusFailed,
			wantWrites: applied,
			wantErr:    true,
			verify: func(t *testing.T, dest string) {
				if info, err := os.Stat(filepath.Join(dest, "createdir")); err != nil || !info.IsDir() {
					t.Fatalf("expected createdir landed: info=%v err=%v", info, err)
				}
			},
		},
	}

	p := &UnarchivePlugin{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dest := filepath.Join(root, "out")
			args := map[string]any{"src": tc.src, "dest": dest}
			if tc.extraOpts != "" {
				args["extra_opts"] = tc.extraOpts
			}
			if tc.setupDest != nil {
				for k, v := range tc.setupDest(t, dest) {
					args[k] = v
				}
			}
			ctx := plugin.WithLocalConnection(context.Background(), root)
			if tc.checkMode {
				ctx = withCheckMode(ctx, true)
			}
			res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, tc.wantErr)
			}
			if res.Status != tc.wantStatus {
				t.Fatalf("status=%q, want %q", res.Status, tc.wantStatus)
			}
			if writes != tc.wantWrites {
				t.Fatalf("writes=%+v, want %+v", writes, tc.wantWrites)
			}
			if tc.verify != nil {
				tc.verify(t, dest)
			}
		})
	}
}
