package executor

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type stubDirectoryExecResult struct {
	stdout string
	stderr string
	status uint32
}

type stubDirectoryConn struct {
	client *ssh.Client
}

func (c *stubDirectoryConn) NewSession() (*ssh.Session, error) {
	if c.client == nil {
		return nil, errors.New("session unavailable")
	}
	return c.client.NewSession()
}

func (c *stubDirectoryConn) IsAlive() bool          { return c.client != nil }
func (c *stubDirectoryConn) Address() string        { return "127.0.0.1:0" }
func (c *stubDirectoryConn) GetClient() *ssh.Client { return c.client }

// newStubDirectorySSH 创建仅用于单元测试的本地回环 SSH 服务。
func newStubDirectorySSH(t *testing.T, handle func(command string, stdin []byte) stubDirectoryExecResult) (*stubDirectoryConn, *[]string) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{NoClientAuth: true}
	serverCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var (
		mu       sync.Mutex
		commands []string
	)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(raw net.Conn) {
				defer raw.Close()
				sshConn, chans, reqs, err := ssh.NewServerConn(raw, serverCfg)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func(channel ssh.Channel, reqs <-chan *ssh.Request) {
						defer channel.Close()
						for req := range reqs {
							if req.Type != "exec" {
								_ = req.Reply(false, nil)
								continue
							}
							if len(req.Payload) < 4 {
								_ = req.Reply(false, nil)
								continue
							}
							n := binary.BigEndian.Uint32(req.Payload[:4])
							if int(n)+4 > len(req.Payload) {
								_ = req.Reply(false, nil)
								continue
							}
							command := string(req.Payload[4 : 4+n])
							_ = req.Reply(true, nil)
							stdin, _ := io.ReadAll(channel)
							mu.Lock()
							commands = append(commands, command)
							mu.Unlock()
							res := handle(command, stdin)
							if res.stdout != "" {
								_, _ = io.WriteString(channel, res.stdout)
							}
							if res.stderr != "" {
								_, _ = io.WriteString(channel.Stderr(), res.stderr)
							}
							var status [4]byte
							binary.BigEndian.PutUint32(status[:], res.status)
							_, _ = channel.SendRequest("exit-status", false, status[:])
							return
						}
					}(ch, requests)
				}
			}(conn)
		}
	}()

	client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
		User:            "tester",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &stubDirectoryConn{client: client}, &commands
}

func testPrivilegedStore(conn plugin.ServerConnection) *PrivilegedFileStore {
	return &PrivilegedFileStore{
		conn:   conn,
		method: "sudo",
		user:   "root",
		security: &config.TransferSecurityConfig{
			AllowedDirectories: []string{"/opt/app"},
			MaxFileSize:        1024 * 1024,
		},
	}
}

func classifyPrivilegedCommand(command string) string {
	switch {
	case strings.Contains(command, " 'preview' "):
		return "preview"
	case strings.Contains(command, " 'read' "):
		return "read"
	case strings.Contains(command, " 'manage' "):
		return "manage"
	case strings.Contains(command, " 'write' "):
		return "write"
	case strings.Contains(command, "directoryStreamHelper") || strings.Contains(command, "manifest"):
		return "stream"
	default:
		return "unknown"
	}
}

type fakeMemberFile struct {
	chmodErrs []error
	chmodIdx  int
	writeErr  error
	closeErr  error
	closed    bool
}

func (f *fakeMemberFile) Chmod(os.FileMode) error {
	if f.chmodIdx < len(f.chmodErrs) {
		err := f.chmodErrs[f.chmodIdx]
		f.chmodIdx++
		return err
	}
	return nil
}

func (f *fakeMemberFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return len(p), nil
}

func (f *fakeMemberFile) Close() error {
	f.closed = true
	return f.closeErr
}

func TestTransferDirectoryWithOutcomeValidationNoWrite(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	tests := []struct {
		name      string
		workspace string
		local     string
		remote    string
	}{
		{name: "invalid remote", workspace: workspace, local: workspace, remote: "relative"},
		{name: "root remote", workspace: workspace, local: workspace, remote: "/"},
		{name: "empty workspace", workspace: "", local: workspace, remote: "/opt/app/site"},
		{name: "source outside workspace", workspace: workspace, local: outside, remote: "/opt/app/site"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			count, writes, err := TransferDirectoryWithOutcome(t.Context(), &stubDirectoryConn{}, nil, tc.workspace, tc.local, tc.remote, nil, nil, false)
			if err == nil || count != 0 || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("got count=%d writes=%+v err=%v, want zero outcome and error", count, writes, err)
			}
			legacyCount, legacyErr := TransferDirectory(t.Context(), &stubDirectoryConn{}, nil, tc.workspace, tc.local, tc.remote, nil, nil, false)
			if legacyErr == nil || legacyCount != 0 {
				t.Fatalf("legacy wrapper got count=%d err=%v, want 0 and error", legacyCount, legacyErr)
			}
		})
	}
}

func TestTransferDirectoryWithOutcomeSFTPIdentityReadFailureNoWrite(t *testing.T) {
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	conn, _ := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
		if command == "id -u" {
			return stubDirectoryExecResult{stderr: "boom", status: 1}
		}
		return stubDirectoryExecResult{status: 1}
	})
	count, writes, err := TransferDirectoryWithOutcome(t.Context(), conn, nil, workspace, workspace, "/opt/app/site", nil, nil, false)
	if err == nil || count != 0 || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("got count=%d writes=%+v err=%v, want zero outcome and error", count, writes, err)
	}
}

func TestTransferPrivilegedDirectoryWriteOutcomes(t *testing.T) {
	entries := []directoryTransferEntry{
		{dir: true, remote: "/opt/app/site"},
		{remote: "/opt/app/site/a.txt", mode: 0640, data: []byte("content")},
	}

	t.Run("check mode has zero outcome and no write commands", func(t *testing.T) {
		conn, commands := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
			switch classifyPrivilegedCommand(command) {
			case "preview":
				return stubDirectoryExecResult{stdout: "changed\n"}
			default:
				return stubDirectoryExecResult{stderr: "unexpected command", status: 1}
			}
		})
		ctx := context.WithValue(t.Context(), plugin.ContextKeyCheckMode, true)
		count, writes, err := transferPrivilegedDirectory(ctx, testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if err != nil || count != 2 || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got count=%d writes=%+v err=%v", count, writes, err)
		}
		if len(*commands) != 1 {
			t.Fatalf("expected only 1 preview command, got %d", len(*commands))
		}
	})

	t.Run("unchanged has zero outcome", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
			switch classifyPrivilegedCommand(command) {
			case "preview":
				return stubDirectoryExecResult{stdout: "unchanged\n"}
			case "read":
				return stubDirectoryExecResult{stdout: "true id1\ncontent"}
			default:
				return stubDirectoryExecResult{stderr: "unexpected command", status: 1}
			}
		})
		count, writes, err := transferPrivilegedDirectory(t.Context(), testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if err != nil || count != 0 || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got count=%d writes=%+v err=%v", count, writes, err)
		}
	})

	t.Run("preview failure has zero outcome", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(string, []byte) stubDirectoryExecResult {
			return stubDirectoryExecResult{stderr: "denied", status: 1}
		})
		count, writes, err := transferPrivilegedDirectory(t.Context(), testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if err == nil || count != 0 || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got count=%d writes=%+v err=%v", count, writes, err)
		}
	})

	t.Run("partial apply then write failure keeps both flags", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
			switch classifyPrivilegedCommand(command) {
			case "preview":
				return stubDirectoryExecResult{stdout: "changed\n"}
			case "manage":
				return stubDirectoryExecResult{stdout: "changed\n"}
			case "write":
				return stubDirectoryExecResult{stderr: "disk full", status: 1}
			default:
				return stubDirectoryExecResult{stderr: "unexpected", status: 1}
			}
		})
		count, writes, err := transferPrivilegedDirectory(t.Context(), testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if err == nil || count != 0 {
			t.Fatalf("expected failure with count 0, got count=%d err=%v", count, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: true}) {
			t.Fatalf("got writes=%+v, want {Applied:true Unconfirmed:true}", writes)
		}
	})

	t.Run("first directory write failure sets unconfirmed only", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
			switch classifyPrivilegedCommand(command) {
			case "preview":
				return stubDirectoryExecResult{stdout: "changed\n"}
			case "manage":
				return stubDirectoryExecResult{stderr: "permission denied", status: 1}
			default:
				return stubDirectoryExecResult{stderr: "unexpected", status: 1}
			}
		})
		count, writes, err := transferPrivilegedDirectory(t.Context(), testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if err == nil || count != 0 {
			t.Fatalf("expected failure with count 0, got count=%d err=%v", count, err)
		}
		if writes != (plugin.WriteOutcome{Applied: false, Unconfirmed: true}) {
			t.Fatalf("got writes=%+v, want {Applied:false Unconfirmed:true}", writes)
		}
	})

	t.Run("all members succeed sets applied only", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
			switch classifyPrivilegedCommand(command) {
			case "preview":
				return stubDirectoryExecResult{stdout: "changed\n"}
			case "manage":
				return stubDirectoryExecResult{stdout: "changed\n"}
			case "write":
				return stubDirectoryExecResult{}
			default:
				return stubDirectoryExecResult{stderr: "unexpected", status: 1}
			}
		})
		count, writes, err := transferPrivilegedDirectory(t.Context(), testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if err != nil || count != 2 {
			t.Fatalf("got count=%d err=%v", count, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: false}) {
			t.Fatalf("got writes=%+v, want {Applied:true Unconfirmed:false}", writes)
		}
	})

	t.Run("canceled context after first member keeps applied without unconfirmed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		conn, _ := newStubDirectorySSH(t, func(command string, _ []byte) stubDirectoryExecResult {
			switch classifyPrivilegedCommand(command) {
			case "preview":
				return stubDirectoryExecResult{stdout: "changed\n"}
			case "manage":
				cancel()
				return stubDirectoryExecResult{stdout: "changed\n"}
			default:
				return stubDirectoryExecResult{stderr: "should not run", status: 1}
			}
		})
		count, writes, err := transferPrivilegedDirectory(ctx, testPrivilegedStore(conn), append([]directoryTransferEntry(nil), entries...), false)
		if !errors.Is(err, context.Canceled) || count != 0 {
			t.Fatalf("got count=%d err=%v, want context.Canceled", count, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true, Unconfirmed: false}) {
			t.Fatalf("got writes=%+v, want {Applied:true Unconfirmed:false}", writes)
		}
	})
}

func TestStreamDirectoryWriteOutcomes(t *testing.T) {
	entries := []directoryTransferEntry{
		{dir: true, changed: true, remote: "/opt/app/site"},
		{changed: true, remote: "/opt/app/site/a.txt", mode: 0640, data: []byte("stream data")},
	}

	t.Run("canceled before dispatch has zero outcome", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		writes, err := streamDirectory(ctx, &stubDirectoryConn{}, nil, entries, 1024)
		if !errors.Is(err, context.Canceled) || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got writes=%+v err=%v", writes, err)
		}
	})

	t.Run("session open failure has zero outcome", func(t *testing.T) {
		writes, err := streamDirectory(t.Context(), &stubDirectoryConn{}, nil, entries, 1024)
		if err == nil || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("got writes=%+v err=%v", writes, err)
		}
	})

	t.Run("remote run failure sets unconfirmed", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(string, []byte) stubDirectoryExecResult {
			return stubDirectoryExecResult{stderr: "partial failure", status: 1}
		})
		writes, err := streamDirectory(t.Context(), conn, nil, entries, 1024)
		if err == nil || writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("got writes=%+v err=%v", writes, err)
		}
	})

	t.Run("truncated stdout sets unconfirmed", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(string, []byte) stubDirectoryExecResult {
			return stubDirectoryExecResult{stdout: strings.Repeat("x", 1025)}
		})
		writes, err := streamDirectory(t.Context(), conn, nil, entries, 1024)
		if err == nil || writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("got writes=%+v err=%v", writes, err)
		}
	})

	t.Run("success sets applied", func(t *testing.T) {
		conn, _ := newStubDirectorySSH(t, func(string, []byte) stubDirectoryExecResult {
			return stubDirectoryExecResult{}
		})
		writes, err := streamDirectory(t.Context(), conn, testPrivilegedStore(conn), entries, 1024)
		if err != nil || writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("got writes=%+v err=%v", writes, err)
		}
	})
}

func TestUploadDirectoryMemberWithOutcome(t *testing.T) {
	entry := directoryTransferEntry{remote: "/opt/app/site/a.txt", mode: 0640, data: []byte("hello")}
	boom := errors.New("boom")

	t.Run("open error has zero outcome", func(t *testing.T) {
		renames := 0
		writes, err := uploadDirectoryMemberWith(directoryMemberOps{
			openFile: func(string, int) (directoryMemberFile, error) { return nil, boom },
			remove:   func(string) error { return nil },
			posixRename: func(string, string) error {
				renames++
				return nil
			},
		}, entry)
		if !errors.Is(err, boom) || writes != (plugin.WriteOutcome{}) || renames != 0 {
			t.Fatalf("got writes=%+v renames=%d err=%v", writes, renames, err)
		}
	})

	t.Run("stage write errors have zero outcome and clean temp", func(t *testing.T) {
		cases := []struct {
			name string
			file *fakeMemberFile
		}{
			{name: "chmod 0600", file: &fakeMemberFile{chmodErrs: []error{boom}}},
			{name: "write", file: &fakeMemberFile{writeErr: boom}},
			{name: "chmod target mode", file: &fakeMemberFile{chmodErrs: []error{nil, boom}}},
			{name: "close", file: &fakeMemberFile{closeErr: boom}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				removed, renames := 0, 0
				writes, err := uploadDirectoryMemberWith(directoryMemberOps{
					openFile: func(string, int) (directoryMemberFile, error) { return tc.file, nil },
					remove: func(string) error {
						removed++
						return nil
					},
					posixRename: func(string, string) error {
						renames++
						return nil
					},
				}, entry)
				if !errors.Is(err, boom) || writes != (plugin.WriteOutcome{}) || removed != 1 || renames != 0 {
					t.Fatalf("got writes=%+v removed=%d renames=%d err=%v", writes, removed, renames, err)
				}
			})
		}
	})

	t.Run("posix rename error sets unconfirmed without retry", func(t *testing.T) {
		renames := 0
		writes, err := uploadDirectoryMemberWith(directoryMemberOps{
			openFile: func(string, int) (directoryMemberFile, error) { return &fakeMemberFile{}, nil },
			remove:   func(string) error { return nil },
			posixRename: func(string, string) error {
				renames++
				return io.ErrUnexpectedEOF
			},
		}, entry)
		if !errors.Is(err, io.ErrUnexpectedEOF) || writes != (plugin.WriteOutcome{Unconfirmed: true}) || renames != 1 {
			t.Fatalf("got writes=%+v renames=%d err=%v", writes, renames, err)
		}
	})

	t.Run("posix rename success sets applied", func(t *testing.T) {
		renames := 0
		writes, err := uploadDirectoryMemberWith(directoryMemberOps{
			openFile: func(string, int) (directoryMemberFile, error) { return &fakeMemberFile{}, nil },
			remove:   func(string) error { return nil },
			posixRename: func(string, string) error {
				renames++
				return nil
			},
		}, entry)
		if err != nil || writes != (plugin.WriteOutcome{Applied: true}) || renames != 1 {
			t.Fatalf("got writes=%+v renames=%d err=%v", writes, renames, err)
		}
	})
}
