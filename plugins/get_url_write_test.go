package plugins

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type failingSessionConn struct{}

func (failingSessionConn) NewSession() (*ssh.Session, error) {
	return nil, errors.New("session open failed")
}
func (failingSessionConn) IsAlive() bool          { return false }
func (failingSessionConn) Address() string        { return "127.0.0.1:0" }
func (failingSessionConn) GetClient() *ssh.Client { return nil }

func TestGetUrlPlugin_WriteOutcome_PreflightAndIdempotent(t *testing.T) {
	p := &GetUrlPlugin{}

	// 校验接口实现
	var _ plugin.WriteAwarePlugin = p

	t.Run("invalid url", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), failingSessionConn{}, map[string]any{
			"url":  "ftp://example.com/file.bin",
			"dest": "/opt/file.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("invalid checksum", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), failingSessionConn{}, map[string]any{
			"url":      "https://example.com/file.bin",
			"dest":     "/opt/file.bin",
			"checksum": "sha256:not-hex",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("exec session creation failed", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), failingSessionConn{}, map[string]any{
			"url":  "https://example.com/file.bin",
			"dest": "/opt/file.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("unchanged with matching checksum", func(t *testing.T) {
		sum := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -f") {
				return "", "", 0
			}
			if strings.Contains(cmd, "sha256sum") {
				return sum + "  /opt/app.tar.gz\n", "", 0
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"url":      "https://example.com/app.tar.gz",
			"dest":     "/opt/app.tar.gz",
			"checksum": "sha256:" + sum,
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected StatusOk, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("unchanged without checksum", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -f") {
				return "", "", 0
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"url":  "https://example.com/app.tar.gz",
			"dest": "/opt/app.tar.gz",
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected StatusOk, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("check mode", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(withCheckMode(context.Background(), true), conn, map[string]any{
			"url":  "https://example.com/tool.bin",
			"dest": "/usr/local/bin/tool",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome in check mode, got %+v", writes)
		}
	})
}

func TestGetUrlPlugin_WriteOutcome_RemoteShellPhases(t *testing.T) {
	payload := []byte("hello-fleetkite")
	validSum := fmt.Sprintf("%x", sha256.Sum256(payload))
	wrongSum := strings.Repeat("0", 64)

	writeStub := func(binDir, name, script string) {
		t.Helper()
		full := filepath.Join(binDir, name)
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
			t.Fatalf("write stub %s: %v", name, err)
		}
	}

	runCase := func(t *testing.T, name string, args map[string]any, setup func(binDir string), wantErr bool, wantStatus string, wantWrites plugin.WriteOutcome) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			tmpDir := t.TempDir()
			binDir := filepath.Join(tmpDir, "bin")
			if err := os.MkdirAll(binDir, 0755); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(tmpDir, "sub", "target.bin")

			// 默认桩命令
			writeStub(binDir, "curl", fmt.Sprintf(`out=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then out="$2"; shift 2; continue; fi
  shift
done
printf '%%s' %q > "$out"`, string(payload)))
			writeStub(binDir, "sha256sum", fmt.Sprintf(`printf '%%s  %%s\n' %q "$1"`, validSum))
			writeStub(binDir, "chown", "exit 0")
			writeStub(binDir, "chmod", "exit 0")
			if setup != nil {
				setup(binDir)
			}

			conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
					return "", "", 1
				}
				if strings.HasPrefix(cmd, "rm -f ") {
					return "", "", 0
				}
				c := exec.Command("sh", "-c", cmd)
				c.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
				out, err := c.CombinedOutput()
				if err != nil {
					var exitErr *exec.ExitError
					if errors.As(err, &exitErr) {
						return string(out), "", exitErr.ExitCode()
					}
					return string(out), "", 1
				}
				return string(out), "", 0
			})

			callArgs := map[string]any{
				"url":  "https://example.com/target.bin",
				"dest": dest,
			}
			for k, v := range args {
				callArgs[k] = v
			}

			p := &GetUrlPlugin{}
			res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, callArgs)
			if (err != nil) != wantErr {
				t.Fatalf("wantErr=%v, got err=%v (res=%+v)", wantErr, err, res)
			}
			if res.Status != wantStatus {
				t.Fatalf("want status=%s, got %s", wantStatus, res.Status)
			}
			if writes != wantWrites {
				t.Fatalf("want writes=%+v, got %+v", wantWrites, writes)
			}
		})
	}

	runCase(t, "download and attrs succeed", map[string]any{
		"checksum": "sha256:" + validSum,
		"owner":    "root",
		"group":    "root",
		"mode":     "0644",
	}, nil, false, plugin.StatusChanged, plugin.WriteOutcome{Applied: true})

	runCase(t, "curl fails with exit 22", nil, func(binDir string) {
		writeStub(binDir, "curl", "echo 'http 404' >&2; exit 22")
	}, true, plugin.StatusFailed, plugin.WriteOutcome{})

	runCase(t, "checksum mismatch before mv", map[string]any{
		"checksum": "sha256:" + wrongSum,
	}, nil, true, plugin.StatusFailed, plugin.WriteOutcome{})

	runCase(t, "mv fails with same code as pre-write", nil, func(binDir string) {
		writeStub(binDir, "mv", fmt.Sprintf("echo 'mv failed'; exit %d", getURLPreWriteExitCode))
	}, true, plugin.StatusFailed, plugin.WriteOutcome{Unconfirmed: true})

	runCase(t, "chown fails after mv", map[string]any{
		"owner": "nobody",
	}, func(binDir string) {
		writeStub(binDir, "chown", "echo 'chown failed'; exit 1")
	}, true, plugin.StatusFailed, plugin.WriteOutcome{Applied: true})

	runCase(t, "chmod fails after mv with same code as pre-write", map[string]any{
		"mode": "0755",
	}, func(binDir string) {
		writeStub(binDir, "chmod", fmt.Sprintf("echo 'chmod failed'; exit %d", getURLPreWriteExitCode))
	}, true, plugin.StatusFailed, plugin.WriteOutcome{Applied: true})
}

func TestGetUrlPlugin_WriteOutcome_UnknownAndMissingExit(t *testing.T) {
	p := &GetUrlPlugin{}

	t.Run("unknown exit code becomes unconfirmed", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
				return "", "", 1
			}
			if strings.HasPrefix(cmd, "rm -f ") {
				return "", "", 0
			}
			return "sudo failed", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"url":             "https://example.com/a.bin",
			"dest":            "/opt/a.bin",
			"_become_enabled": true,
			"_become_method":  "sudo",
			"_become_user":    "root",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed, got %+v", writes)
		}
	})

	t.Run("missing exit status becomes unconfirmed", func(t *testing.T) {
		privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(privateKey)
		if err != nil {
			t.Fatal(err)
		}
		cfg := &ssh.ServerConfig{NoClientAuth: true}
		cfg.AddHostKey(signer)
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				tc, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
					if err != nil {
						return
					}
					defer sc.Close()
					go ssh.DiscardRequests(reqs)
					for nc := range chans {
						ch, in, err := nc.Accept()
						if err != nil {
							return
						}
						go func(ch ssh.Channel, in <-chan *ssh.Request) {
							defer ch.Close()
							for req := range in {
								if req.Type == "exec" {
									var p struct{ Command string }
									_ = ssh.Unmarshal(req.Payload, &p)
									_ = req.Reply(true, nil)
									if strings.Contains(p.Command, "[ -d") || strings.Contains(p.Command, "[ -f") {
										var status struct{ Status uint32 }
										status.Status = 1
										_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(&status))
									}
									// 执行下载命令时不发送 exit-status 直接关闭通道
									return
								}
								_ = req.Reply(false, nil)
							}
						}(ch, in)
					}
				}(tc)
			}
		}()

		client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
			User:            "test",
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         3 * time.Second,
		})
		if err != nil {
			ln.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() {
			client.Close()
			ln.Close()
		})

		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), &testServerConn{client: client}, map[string]any{
			"url":  "https://example.com/a.bin",
			"dest": "/opt/a.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed, got %+v", writes)
		}
	})
}

func TestGetUrlPlugin_WriteOutcome_BecomeWrap(t *testing.T) {
	p := &GetUrlPlugin{}
	conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
			return "", "", 1
		}
		return "", "", 0
	})
	res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
		"url":             "https://example.com/a.bin",
		"dest":            "/opt/a.bin",
		"mode":            "0755",
		"_become_enabled": true,
		"_become_method":  "sudo",
		"_become_user":    "root",
	})
	if err != nil || res.Status != plugin.StatusChanged {
		t.Fatalf("expected success, got res=%+v err=%v", res, err)
	}
	if writes != (plugin.WriteOutcome{Applied: true}) {
		t.Fatalf("expected Applied, got %+v", writes)
	}
	found := false
	for _, c := range *cmds {
		if strings.HasPrefix(c, "sudo -u 'root' sh -c ") &&
			strings.Contains(c, fmt.Sprintf("exit %d", getURLPreWriteExitCode)) &&
			strings.Contains(c, fmt.Sprintf("exit %d", getURLMoveFailExitCode)) &&
			strings.Contains(c, fmt.Sprintf("exit %d", getURLPostMoveExitCode)) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected wrapped become command with phase exit codes, got %v", *cmds)
	}
}

func TestGetUrlPlugin_WriteOutcome_LocalMode(t *testing.T) {
	body := []byte("local-body-data")
	sum := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	ctx := plugin.WithLocalConnection(context.Background(), dir)
	p := &GetUrlPlugin{}

	t.Run("check mode", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(withCheckMode(ctx, true), nil, map[string]any{
			"url":  srv.URL + "/ok",
			"dest": "check.bin",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("preflight permission error", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":   srv.URL + "/ok",
			"dest":  "perm.bin",
			"owner": "root",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("http 404 failure", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":  srv.URL + "/missing",
			"dest": "missing.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("checksum mismatch", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     "badsum.bin",
			"checksum": "sha256:" + strings.Repeat("a", 64),
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	dest := "downloaded.bin"
	t.Run("initial download applied", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     dest,
			"checksum": sum,
			"mode":     "0600",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied, got %+v", writes)
		}
	})

	t.Run("unchanged zero", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     dest,
			"checksum": sum,
			"mode":     "0600",
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected StatusOk, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("mode change applied", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     dest,
			"checksum": sum,
			"mode":     "0644",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied, got %+v", writes)
		}
	})
}
