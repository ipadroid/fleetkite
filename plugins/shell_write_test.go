package plugins

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type shellTestBehavior struct {
	rejectPty   bool
	rejectExec  bool
	rejectShell bool
	onExec      func(ch ssh.Channel, cmd string)
	onShell     func(ch ssh.Channel)
}

func newShellMockSSH(t *testing.T, behavior shellTestBehavior) plugin.ServerConnection {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			tcpConn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sshConn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)

				for newChannel := range chans {
					if newChannel.ChannelType() != "session" {
						_ = newChannel.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					ch, requests, err := newChannel.Accept()
					if err != nil {
						return
					}
					go func(ch ssh.Channel, in <-chan *ssh.Request) {
						defer ch.Close()
						for req := range in {
							switch req.Type {
							case "pty-req":
								_ = req.Reply(!behavior.rejectPty, nil)
							case "exec":
								if behavior.rejectExec {
									_ = req.Reply(false, nil)
									return
								}
								var payload struct{ Command string }
								if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
									_ = req.Reply(false, nil)
									continue
								}
								_ = req.Reply(true, nil)
								if behavior.onExec != nil {
									behavior.onExec(ch, payload.Command)
								}
								return
							case "shell":
								if behavior.rejectShell {
									_ = req.Reply(false, nil)
									return
								}
								_ = req.Reply(true, nil)
								if behavior.onShell != nil {
									behavior.onShell(ch)
								}
								return
							default:
								_ = req.Reply(false, nil)
							}
						}
					}(ch, requests)
				}
			}(tcpConn)
		}
	}()

	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &testServerConn{client: client}
}

func sendSSHExitStatus(ch ssh.Channel, status uint32) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: status}))
}

func sendSSHExitSignal(ch ssh.Channel, signal string) {
	_, _ = ch.SendRequest("exit-signal", false, ssh.Marshal(struct {
		Signal     string
		CoreDumped bool
		Error      string
		Lang       string
	}{Signal: signal}))
}

var suMarkerPattern = regexp.MustCompile(`fleetkite-su-[0-9a-f]{32}`)

func TestShellWriteOutcome_DirectSSH(t *testing.T) {
	p := &ShellPlugin{}

	t.Run("normal exit zero does not guess write", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, _ string) {
				_, _ = ch.Write([]byte("ok\n"))
				sendSSHExitStatus(ch, 0)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{"command": "touch /tmp/would-not-guess"})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Status != plugin.StatusChanged || res.Data["rc"] != 0 || res.Data["stdout"] != "ok\n" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("normal nonzero exit is confirmed and zero write outcome", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, _ string) {
				_, _ = ch.Write([]byte("boom\n"))
				sendSSHExitStatus(ch, 7)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{"command": "exit 7"})
		var exitErr *ssh.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 7 {
			t.Fatalf("expected ssh.ExitError(7), got %v", err)
		}
		if res.Status != plugin.StatusFailed || res.Data["rc"] != 7 || res.Data["stdout"] != "boom\n" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome for confirmed nonzero exit, got %+v", writes)
		}

		// 验证旧 Execute 委托保留输出与错误
		legacyRes, legacyErr := p.Execute(t.Context(), conn, map[string]any{"command": "exit 7"})
		if legacyErr == nil || legacyRes.Status != res.Status || legacyRes.Data["rc"] != 7 || legacyRes.Data["stdout"] != "boom\n" {
			t.Fatalf("legacy Execute mismatch: res=%+v err=%v", legacyRes, legacyErr)
		}
	})

	t.Run("lost exit receipt marks unconfirmed", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, _ string) {
				_, _ = ch.Write([]byte("partial\n"))
				// 直接关闭而不发送 exit-status
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{"command": "echo partial"})
		var missingErr *ssh.ExitMissingError
		if !errors.As(err, &missingErr) {
			t.Fatalf("expected ssh.ExitMissingError, got %v", err)
		}
		if res.Status != plugin.StatusFailed || res.Data["stdout"] != "partial\n" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected Unconfirmed=true Applied=false, got %+v", writes)
		}
	})

	t.Run("signal termination marks unconfirmed", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, _ string) {
				sendSSHExitSignal(ch, "TERM")
			},
		})
		_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{"command": "sleep 10"})
		if err == nil {
			t.Fatal("expected error on exit-signal")
		}
		if !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected Unconfirmed=true Applied=false, got %+v", writes)
		}
	})

	t.Run("rejected exec request is conservatively unconfirmed", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{rejectExec: true})
		_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{"command": "true"})
		if err == nil {
			t.Fatal("expected error when exec rejected")
		}
		if !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected conservative Unconfirmed=true, got %+v", writes)
		}
	})
}

func TestShellWriteOutcome_Local(t *testing.T) {
	p := &ShellPlugin{}
	dir := t.TempDir()
	ctx := plugin.WithLocalConnection(t.Context(), dir)

	t.Run("normal exit zero", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{"command": "printf local-ok"})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Data["stdout"] != "local-ok" || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("unexpected res=%+v writes=%+v", res, writes)
		}
	})

	t.Run("normal nonzero exit is zero write outcome", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{"command": "printf fail-out; exit 7"})
		if err == nil {
			t.Fatal("expected error")
		}
		if res.Data["rc"] != 7 || res.Data["stdout"] != "fail-out" {
			t.Fatalf("unexpected res: %+v", res)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome for confirmed nonzero exit, got %+v", writes)
		}
	})

	t.Run("signal termination marks unconfirmed", func(t *testing.T) {
		_, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{"command": "kill -TERM $$"})
		if err == nil {
			t.Fatal("expected error on signal termination")
		}
		if !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected Unconfirmed=true Applied=false, got %+v", writes)
		}
	})

	t.Run("timeout during execution marks unconfirmed", func(t *testing.T) {
		tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		_, writes, err := p.ExecuteWithWriteOutcome(tctx, nil, map[string]any{"command": "sleep 5"})
		if err == nil {
			t.Fatal("expected timeout error")
		}
		if !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected Unconfirmed=true Applied=false, got %+v", writes)
		}
	})

	t.Run("missing working dir before start is zero write outcome", func(t *testing.T) {
		badCtx := plugin.WithLocalConnection(t.Context(), filepath.Join(dir, "missing-dir"))
		_, writes, err := p.ExecuteWithWriteOutcome(badCtx, nil, map[string]any{"command": "true"})
		if err == nil {
			t.Fatal("expected error for missing directory")
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome for pre-start failure, got %+v", writes)
		}
	})

	t.Run("precanceled context before start is zero write outcome", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, writes, err := p.ExecuteWithWriteOutcome(cctx, nil, map[string]any{"command": "true"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome for pre-canceled ctx, got %+v", writes)
		}
	})
}

func TestShellWriteOutcome_PreStartAndCheckMode(t *testing.T) {
	p := &ShellPlugin{}

	checkCtx := context.WithValue(t.Context(), plugin.ContextKeyCheckMode, true)
	res, writes, err := p.ExecuteWithWriteOutcome(checkCtx, nil, map[string]any{"command": "echo skip"})
	if err != nil || res.Status != plugin.StatusSkipped || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("check mode: res=%+v writes=%+v err=%v", res, writes, err)
	}

	_, writes, err = p.ExecuteWithWriteOutcome(t.Context(), &mockShellConnection{}, map[string]any{"command": "true"})
	if err == nil || writes != (plugin.WriteOutcome{}) {
		t.Fatalf("session failure: writes=%+v err=%v", writes, err)
	}

	localCtx := plugin.WithLocalConnection(t.Context(), t.TempDir())
	for name, args := range map[string]map[string]any{
		"local password su":  {"command": "true", "_become_enabled": true, "_become_method": "su", "_become_password": "secret"},
		"local expect_pairs": {"command": "true", "expect_pairs": []any{map[string]any{"prompt": "p", "answer": "a"}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, writes, err := p.ExecuteWithWriteOutcome(localCtx, nil, args)
			if err == nil || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("%s: writes=%+v err=%v", name, writes, err)
			}
		})
	}

	conn := newShellMockSSH(t, shellTestBehavior{})
	for name, args := range map[string]map[string]any{
		"su with expect_pairs": {"command": "true", "_become_enabled": true, "_become_method": "su", "_become_password": "secret", "expect_pairs": []any{map[string]any{"prompt": "p", "answer": "a"}}},
		"su multiline pwd":     {"command": "true", "_become_enabled": true, "_become_method": "su", "_become_password": "a\nb"},
	} {
		t.Run(name, func(t *testing.T) {
			_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
			if err == nil || writes != (plugin.WriteOutcome{}) {
				t.Fatalf("%s: writes=%+v err=%v", name, writes, err)
			}
		})
	}
}

func TestShellWriteOutcome_PasswordSu(t *testing.T) {
	p := &ShellPlugin{}
	args := map[string]any{
		"command":          "id",
		"_become_enabled":  true,
		"_become_method":   "su",
		"_become_user":     "root",
		"_become_password": "test-password",
	}

	t.Run("pty failure before start is zero", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{rejectPty: true})
		_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		if err == nil || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("pty failure: writes=%+v err=%v", writes, err)
		}
	})

	t.Run("confirmed exit zero", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, cmd string) {
				marker := suMarkerPattern.FindString(cmd)
				_, _ = ch.Write([]byte("Password: \r\n" + marker + ":uid=0\n"))
				sendSSHExitStatus(ch, 0)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if writes != (plugin.WriteOutcome{}) || !strings.Contains(res.Data["stdout"].(string), "uid=0") {
			t.Fatalf("unexpected res=%+v writes=%+v", res, writes)
		}
	})

	t.Run("confirmed nonzero exit", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, cmd string) {
				marker := suMarkerPattern.FindString(cmd)
				_, _ = ch.Write([]byte(marker + ":denied\n"))
				sendSSHExitStatus(ch, 5)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		if err == nil || res.Data["rc"] != 5 || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("unexpected res=%+v writes=%+v err=%v", res, writes, err)
		}
	})

	t.Run("lost exit receipt marks unconfirmed", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, cmd string) {
				marker := suMarkerPattern.FindString(cmd)
				_, _ = ch.Write([]byte(marker + ":partial\n"))
			},
		})
		_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		if err == nil || !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected Unconfirmed=true, got writes=%+v err=%v", writes, err)
		}
	})

	t.Run("exit before launcher started is zero", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onExec: func(ch ssh.Channel, _ string) {
				_, _ = ch.Write([]byte("no marker\n"))
				sendSSHExitStatus(ch, 0)
			},
		})
		_, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
		if err == nil || !strings.Contains(err.Error(), "su exited before the login launcher started") || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("unexpected writes=%+v err=%v", writes, err)
		}
	})
}

func TestShellWriteOutcome_Interactive(t *testing.T) {
	p := &ShellPlugin{}
	args := map[string]any{
		"command":      "passwd",
		"expect_pairs": []any{map[string]any{"prompt": "Enter:", "answer": "ok"}},
		"end_prompt":   `\$`,
	}
	ctx := context.WithValue(t.Context(), plugin.ContextKeyTimeout, 200*time.Millisecond)

	t.Run("pty failure before start is zero", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{rejectPty: true})
		_, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
		if err == nil || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("pty failure: writes=%+v err=%v", writes, err)
		}
	})

	t.Run("shell failure before start is zero", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{rejectShell: true})
		_, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
		if err == nil || writes != (plugin.WriteOutcome{}) {
			t.Fatalf("shell failure: writes=%+v err=%v", writes, err)
		}
	})

	t.Run("interactive completion is conservatively unconfirmed", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onShell: func(ch ssh.Channel) {
				buf := make([]byte, 256)
				_, _ = ch.Read(buf)
				_, _ = ch.Write([]byte("Enter:"))
				_, _ = ch.Read(buf)
				_, _ = ch.Write([]byte("done $"))
				_, _ = ch.Read(buf)
			},
		})
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("unexpected res=%+v err=%v", res, err)
		}
		if !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected conservative Unconfirmed=true, got %+v", writes)
		}
	})

	t.Run("interactive timeout marks unconfirmed", func(t *testing.T) {
		conn := newShellMockSSH(t, shellTestBehavior{
			onShell: func(ch ssh.Channel) {
				buf := make([]byte, 256)
				_, _ = ch.Read(buf)
				time.Sleep(400 * time.Millisecond)
			},
		})
		_, writes, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
		if err == nil || !writes.Unconfirmed || writes.Applied {
			t.Fatalf("expected Unconfirmed=true err!=nil, got writes=%+v err=%v", writes, err)
		}
	})
}
