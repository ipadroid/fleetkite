package executor

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Fail between the read-only snapshot and dispatch of the write.
type unavailableFileWriter struct {
	plugin.ServerConnection
	sessions int
}

func (c *unavailableFileWriter) NewSession() (*ssh.Session, error) {
	c.sessions++
	if c.sessions == 2 {
		return nil, errors.New("session refused")
	}
	return c.ServerConnection.NewSession()
}

func TestExtensionFileDispatch(t *testing.T) {
	for _, name := range []string{"fs.write", "text.ensure", "archive.extract"} {
		for _, tc := range []struct {
			stage string
			want  plugin.WriteOutcome
		}{
			{"before_dispatch", plugin.WriteOutcome{}},
			{"preview", plugin.WriteOutcome{}},
			{"committed", plugin.WriteOutcome{Applied: true}},
			{"lost_exit", plugin.WriteOutcome{Unconfirmed: true}},
		} {
			t.Run(name+"/"+tc.stage, func(t *testing.T) {
				var sent atomic.Int32
				server, _, _ := reviewSSHWithExit(t, false, func(cmd string) (string, int) {
					switch classifyPrivilegedCommand(cmd) {
					case "read":
						return "missing\n", 0
					case "write":
						sent.Add(1)
						if tc.stage == "lost_exit" {
							return "", -1
						}
						return "", 0
					}
					t.Error("unexpected file command")
					return "", 1
				})
				host := &extensionHost{
					conn:     plugin.NewSSHAdapter(retryClient(t, server)),
					check:    tc.stage == "preview",
					roots:    map[string]string{"dir": "/opt/app"},
					security: &config.TransferSecurityConfig{AllowedDirectories: []string{"/opt/app"}},
				}
				if tc.stage == "before_dispatch" {
					host.conn = &unavailableFileWriter{ServerConnection: host.conn}
				}
				var err error
				payload := "new"
				switch name {
				case "fs.write":
					_, err = host.ManageFile(t.Context(), "write", extension.FileRequest{Root: "dir", Path: "target", Content: &payload})
				case "text.ensure":
					host.grants = []string{extension.TextEnsureBecome}
					host.become = plugin.BecomeConfig{Enabled: true, Method: "sudo", User: "root"}
					_, err = host.EnsureText(t.Context(), extension.TextRequest{Root: "dir", Path: "target", Content: payload})
				case "archive.extract":
					host.artifacts = map[string][]byte{"tool": []byte(payload)}
					host.resources.ArtifactSources = map[string]extension.ArtifactSource{"tool": {Format: "raw"}}
					_, err = host.ExtractArtifact(t.Context(), extension.ExtractRequest{Root: "dir", Path: "target", Alias: "tool"})
				}
				failed := tc.stage == "before_dispatch" || tc.stage == "lost_exit"
				wantSent := int32(0)
				if tc.want.Applied || tc.want.Unconfirmed {
					wantSent = 1
				}
				if (err != nil) != failed || host.writes != tc.want || sent.Load() != wantSent || host.changed == failed {
					t.Fatalf("err=%v writes=%+v sent=%d changed=%v", err, host.writes, sent.Load(), host.changed)
				}
				if !failed && (len(host.operations) != 1 || host.operations[0].Capability != name) {
					t.Fatalf("unexpected operations: %+v", host.operations)
				}
			})
		}
	}
}

func TestExtensionTextSFTPCommit(t *testing.T) {
	conn, posix, rename := startLocalSFTPServer(t, true)
	client, err := sftp.NewClient(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	dir := t.TempDir()
	if w, err := writeText(t.Context(), client, filepath.Join(dir, "missing", "file"), "a", nil); err == nil || w != (plugin.WriteOutcome{}) {
		t.Fatalf("staging failure: %+v %v", w, err)
	}
	dest := filepath.Join(dir, "file")
	if w, err := writeText(t.Context(), client, dest, "a", nil); err != nil || w != (plugin.WriteOutcome{Applied: true}) {
		t.Fatalf("create: %+v %v", w, err)
	}
	prior, err := client.Lstat(dest)
	if err != nil {
		t.Fatal(err)
	}
	w, err := writeText(t.Context(), client, dest, "b", prior)
	data, readErr := os.ReadFile(dest)
	if err == nil || w != (plugin.WriteOutcome{Unconfirmed: true}) || readErr != nil || string(data) != "b" || rename.Load() != 1 || posix.Load() != 1 {
		t.Fatalf("lost reply: %+v %v, file=%q %v, rename=%d posix=%d", w, err, data, readErr, rename.Load(), posix.Load())
	}
}
