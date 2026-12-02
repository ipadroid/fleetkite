package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
	"github.com/pkg/sftp"
)

// TestOrbStackTerminalEnhancements 在本机 OrbStack Linux 虚拟机上端到端验证
// 交互宏真实 PTY、SFTP 在线文本编辑与权限保留、以及 Linux 轻量监控采样。
// 仅在显式设置 FLEETKITE_ORBSTACK_TEST=1 时执行。
func TestOrbStackTerminalEnhancements(t *testing.T) {
	if os.Getenv("FLEETKITE_ORBSTACK_TEST") != "1" {
		t.Skip("set FLEETKITE_ORBSTACK_TEST=1 to run OrbStack VM integration checks")
	}
	user := os.Getenv("USER")
	if user == "" {
		user = "ipadroid"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := ""
	for _, candidate := range []string{"id_ed25519", "id_rsa", "id_ecdsa"} {
		p := filepath.Join(home, ".ssh", candidate)
		if _, statErr := os.Stat(p); statErr == nil {
			keyPath = p
			break
		}
	}

	hosts := []string{"fleetkite-test-noble.orb.local", "fleetkite-test-rocky.orb.local"}
	for _, host := range hosts {
		host := host
		t.Run(host, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			cfg := util.SSHConfig{
				Host:               host,
				Port:               22,
				User:               user,
				KeyPath:            keyPath,
				UseSSHAgent:        true,
				Timeout:            8 * time.Second,
				StrictHostKeyCheck: true,
				TrustOnFirstUse:    true,
			}
			client, err := util.NewSSHClientWithContext(ctx, cfg)
			if err != nil {
				t.Fatalf("SSH connect to %s failed: %v", host, err)
			}
			defer client.Close()

			// 1. 验证 Linux 轻量资源监控连续两次采样
			raw1, err := runMetricsProbe(ctx, client.GetClient())
			if err != nil {
				t.Fatalf("first metrics probe failed: %v", err)
			}
			m1, snap1 := parseLinuxMetricsOutput(raw1, nil, time.Now())
			if !m1.Supported || m1.MemTotalBytes == 0 || m1.DiskTotalBytes == 0 {
				t.Fatalf("unexpected first metrics on %s: %+v", host, m1)
			}
			time.Sleep(600 * time.Millisecond)
			raw2, err := runMetricsProbe(ctx, client.GetClient())
			if err != nil {
				t.Fatalf("second metrics probe failed: %v", err)
			}
			m2, _ := parseLinuxMetricsOutput(raw2, snap1, time.Now())
			if !m2.Supported {
				t.Fatalf("unexpected second metrics on %s: %+v", host, m2)
			}
			t.Logf("[%s] metrics OK: CPU=%.1f%% MEM=%.1f%% LOAD=%s DISK=%.1f%% UP=%ds",
				host, m2.CPUPercent, m2.MemPercent, m2.Load1, m2.DiskPercent, m2.UptimeSec)

			// 2. 验证 SFTP 在线文本读写、权限保留与二进制文件拒绝
			sftpClient, err := sftp.NewClient(client.GetClient())
			if err != nil {
				t.Fatalf("open sftp failed: %v", err)
			}
			defer sftpClient.Close()

			remoteDir := fmt.Sprintf("/tmp/fleetkite-e2e-%d", time.Now().UnixNano())
			if err := sftpClient.Mkdir(remoteDir); err != nil {
				t.Fatalf("mkdir %s failed: %v", remoteDir, err)
			}
			defer func() {
				_ = sftpClient.Remove(path.Join(remoteDir, "config.env"))
				_ = sftpClient.Remove(path.Join(remoteDir, "bin.dat"))
				_ = sftpClient.RemoveDirectory(remoteDir)
			}()

			textPath := path.Join(remoteDir, "config.env")
			f, err := sftpClient.Create(textPath)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = f.Write([]byte("APP_ENV=prod\n"))
			_ = f.Chmod(0640)
			_ = f.Close()

			var readBack TerminalTextFile
			if err := readRemoteTextFile(sftpClient, textPath, &readBack); err != nil {
				t.Fatalf("readRemoteTextFile failed: %v", err)
			}
			if readBack.Content != "APP_ENV=prod\n" {
				t.Fatalf("unexpected text content: %q", readBack.Content)
			}
			updated := "APP_ENV=staging\nMESSAGE=你好FleetKite\n"
			if err := writeRemoteTextFile(sftpClient, textPath, []byte(updated)); err != nil {
				t.Fatalf("writeRemoteTextFile failed: %v", err)
			}
			if err := readRemoteTextFile(sftpClient, textPath, &readBack); err != nil {
				t.Fatalf("re-read failed: %v", err)
			}
			if readBack.Content != updated || readBack.Mode != 0640 {
				t.Fatalf("expected updated content and preserved 0640 mode, got mode=%o content=%q", readBack.Mode, readBack.Content)
			}

			binPath := path.Join(remoteDir, "bin.dat")
			bf, err := sftpClient.Create(binPath)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = bf.Write([]byte{0x7f, 'E', 'L', 'F', 0x00, 0x01})
			_ = bf.Close()
			if err := readRemoteTextFile(sftpClient, binPath, &readBack); err == nil {
				t.Fatal("expected binary file to be rejected by inline editor")
			}

			// 3. 验证真实 SSH PTY 多步交互宏（Username -> Password）
			sess, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			defer sess.Close()
			if err := sess.RequestPty("xterm-256color", 24, 80, nil); err != nil {
				t.Fatal(err)
			}
			stdin, err := sess.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			runner := newTerminalMacroRunner()
			defer runner.close()

			var outBuf bytes.Buffer
			var outMu sync.Mutex
			sess.Stdout = writerFunc(func(p []byte) (int, error) {
				outMu.Lock()
				outBuf.Write(p)
				outMu.Unlock()
				runner.receive(p)
				return len(p), nil
			})
			sess.Stderr = sess.Stdout

			macro := sdk.TerminalMacro{
				ID:            "e2e-login",
				Name:          "E2E Login",
				TerminalScope: sdk.TerminalScope{ScopeType: "global"},
				Enabled:       true,
				Steps: []sdk.TerminalMacroStep{
					{Expect: "Username:", ActionType: "send_text", SendText: "alice", AppendEnter: true, TimeoutSec: 5},
					{Expect: "Password:", ActionType: "send_text", SendText: "s3cr3t", AppendEnter: true, TimeoutSec: 5},
				},
			}
			if err := runner.start(macro); err != nil {
				t.Fatal(err)
			}

			doneMacro := make(chan string, 1)
			go func() {
				for {
					select {
					case <-ctx.Done():
						return
					case act := <-runner.actions:
						if !runner.current(act) {
							continue
						}
						payload := act.sendText
						if act.appendEnter {
							payload += "\r"
						}
						_, _ = stdin.Write([]byte(payload))
						runner.advance(act)
					case st := <-runner.states:
						if st.Phase == "done" || st.Phase == "error" || st.Phase == "timeout" {
							doneMacro <- st.Phase
							return
						}
					}
				}
			}()

			cmd := `bash -lc 'read -p "Username: " u; read -sp "Password: " p; echo; echo "GOT:$u:$p"'`
			if err := sess.Run(cmd); err != nil {
				t.Fatalf("PTY macro script failed: %v", err)
			}
			select {
			case phase := <-doneMacro:
				if phase != "done" {
					t.Fatalf("expected macro phase done, got %s", phase)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for macro completion")
			}
			outMu.Lock()
			gotOut := outBuf.String()
			outMu.Unlock()
			if !strings.Contains(gotOut, "GOT:alice:s3cr3t") {
				t.Fatalf("expected PTY output to contain GOT:alice:s3cr3t, got %q", gotOut)
			}
			t.Logf("[%s] PTY Send-Expect macro OK", host)
		})
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Exercise production bootstrap with basename-only PS1, repeated CWD and URI escaping.
func TestOrbStackTerminalCwd(t *testing.T) {
	if os.Getenv("FLEETKITE_ORBSTACK_TEST") != "1" {
		t.Skip("opt-in OrbStack integration")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"fleetkite-test-noble.orb.local", "fleetkite-test-rocky.orb.local"} {
		t.Run(host, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			client, err := util.NewSSHClientWithContext(ctx, util.SSHConfig{
				Host: host, Port: 22, User: os.Getenv("USER"), KeyPath: filepath.Join(home, ".ssh", "id_rsa"),
				Timeout: 5 * time.Second, StrictHostKeyCheck: true, TrustOnFirstUse: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			stop := context.AfterFunc(ctx, func() { _ = client.Close() })
			defer stop()
			files, err := sftp.NewClient(client.GetClient())
			if err != nil {
				t.Fatal(err)
			}
			defer files.Close()
			dir := fmt.Sprintf("/tmp/fleetkite-cwd-%d space %% # 中文", time.Now().UnixNano())
			if err := files.Mkdir(dir); err != nil {
				t.Fatal(err)
			}
			defer files.RemoveDirectory(dir)
			remoteHome, err := files.RealPath(".")
			if err != nil {
				t.Fatal(err)
			}
			for connection := 0; connection < 2; connection++ {
				sess, err := client.NewSession()
				if err != nil {
					t.Fatal(err)
				}
				defer sess.Close()
				input, err := sess.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				var mu sync.Mutex
				var output strings.Builder
				changed := make(chan struct{}, 1)
				sess.Stdout = writerFunc(func(p []byte) (int, error) {
					mu.Lock()
					output.Write(p)
					mu.Unlock()
					select {
					case changed <- struct{}{}:
					default:
					}
					return len(p), nil
				})
				sess.Stderr = sess.Stdout
				if err := sess.RequestPty("xterm-256color", 24, 120, nil); err != nil {
					t.Fatal(err)
				}
				if err := startTerminalShell(client, sess); err != nil {
					t.Fatal(err)
				}
				waitPath := func(target string, offset int) {
					t.Helper()
					encoded := (&url.URL{Scheme: "file", Host: "localhost", Path: target}).String()
					expected := "\x1b]7;" + encoded + "\a"
					for {
						mu.Lock()
						text := output.String()
						mu.Unlock()
						if strings.Contains(text[offset:], expected) {
							return
						}
						select {
						case <-changed:
						case <-ctx.Done():
							t.Fatalf("missing CWD report for %q: %v", target, ctx.Err())
						}
					}
				}
				waitPath(remoteHome, 0)
				for _, target := range []string{"/", "/etc", "/var", remoteHome, dir, dir, "/etc", "/"} {
					mu.Lock()
					offset := output.Len()
					mu.Unlock()
					command := "unset HISTFILE; PS1='[test@host \\W]# '; cd -- '" + strings.ReplaceAll(target, "'", "'\\''") + "'\n"
					if _, err := input.Write([]byte(command)); err != nil {
						t.Fatal(err)
					}
					waitPath(target, offset)
					if _, err := files.ReadDir(target); err != nil {
						t.Fatalf("SFTP target %q: %v", target, err)
					}
				}
				_, _ = input.Write([]byte("exit\n"))
				if err := sess.Wait(); err != nil {
					t.Fatal(err)
				}
			}
			t.Log("Bash hook + basename PS1 + repeated CWD + escaped path + SFTP + fresh reconnect: PASS")
		})
	}
}
