package executor

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// 编译期确认旧函数签名保持不变。
var (
	_ func(context.Context, *ssh.Client, string, string, *config.TransferSecurityConfig) error = TransferFileWithContext
	_ func(context.Context, *ssh.Client, string, string, *config.TransferSecurityConfig) error = DownloadFileWithContext
)

type fakeRemoteRenamer struct {
	posixErr   error
	renameErr  error
	posixCalls int
	renCalls   int
	lastOld    string
	lastNew    string
}

func (f *fakeRemoteRenamer) PosixRename(oldname, newname string) error {
	f.posixCalls++
	f.lastOld, f.lastNew = oldname, newname
	return f.posixErr
}

func (f *fakeRemoteRenamer) Rename(oldname, newname string) error {
	f.renCalls++
	f.lastOld, f.lastNew = oldname, newname
	return f.renameErr
}

func TestCommitRemoteTransferOutcomes(t *testing.T) {
	unsupportedErr := &sftp.StatusError{Code: uint32(sftp.ErrSSHFxOpUnsupported)}
	wrappedUnsupported := fmt.Errorf("server rejected extension: %w", unsupportedErr)
	failureErr := &sftp.StatusError{Code: uint32(sftp.ErrSSHFxFailure)}
	connLostErr := &sftp.StatusError{Code: uint32(sftp.ErrSSHFxConnectionLost)}

	tests := []struct {
		name        string
		posixErr    error
		renameErr   error
		wantOutcome plugin.WriteOutcome
		wantErr     error
		wantPosix   int
		wantRename  int
	}{
		{
			name:        "PosixRename成功",
			wantOutcome: plugin.WriteOutcome{Applied: true},
			wantPosix:   1,
			wantRename:  0,
		},
		{
			name:        "明确不支持PosixRename后回退Rename成功",
			posixErr:    unsupportedErr,
			wantOutcome: plugin.WriteOutcome{Applied: true},
			wantPosix:   1,
			wantRename:  1,
		},
		{
			name:        "包装后的不支持错误仍可回退Rename",
			posixErr:    wrappedUnsupported,
			wantOutcome: plugin.WriteOutcome{Applied: true},
			wantPosix:   1,
			wantRename:  1,
		},
		{
			name:        "回退Rename失败返回Unconfirmed",
			posixErr:    unsupportedErr,
			renameErr:   io.EOF,
			wantOutcome: plugin.WriteOutcome{Unconfirmed: true},
			wantErr:     io.EOF,
			wantPosix:   1,
			wantRename:  1,
		},
		{
			name:        "断链EOF不二次提交Rename",
			posixErr:    io.EOF,
			wantOutcome: plugin.WriteOutcome{Unconfirmed: true},
			wantErr:     io.EOF,
			wantPosix:   1,
			wantRename:  0,
		},
		{
			name:        "SFTP连接丢失错误不二次提交Rename",
			posixErr:    connLostErr,
			wantOutcome: plugin.WriteOutcome{Unconfirmed: true},
			wantErr:     connLostErr,
			wantPosix:   1,
			wantRename:  0,
		},
		{
			name:        "SFTP通用失败不二次提交Rename",
			posixErr:    failureErr,
			wantOutcome: plugin.WriteOutcome{Unconfirmed: true},
			wantErr:     failureErr,
			wantPosix:   1,
			wantRename:  0,
		},
		{
			name:        "权限拒绝不二次提交Rename",
			posixErr:    os.ErrPermission,
			wantOutcome: plugin.WriteOutcome{Unconfirmed: true},
			wantErr:     os.ErrPermission,
			wantPosix:   1,
			wantRename:  0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeRemoteRenamer{posixErr: tt.posixErr, renameErr: tt.renameErr}
			got, err := commitRemoteTransfer(fake, "/tmp/.tmp-a", "/tmp/dest")
			if got != tt.wantOutcome {
				t.Fatalf("outcome = %+v, want %+v", got, tt.wantOutcome)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if fake.posixCalls != tt.wantPosix || fake.renCalls != tt.wantRename {
				t.Fatalf("calls posix=%d rename=%d, want posix=%d rename=%d", fake.posixCalls, fake.renCalls, tt.wantPosix, tt.wantRename)
			}
		})
	}
}

func TestIsSFTPOpUnsupported(t *testing.T) {
	if !isSFTPOpUnsupported(&sftp.StatusError{Code: uint32(sftp.ErrSSHFxOpUnsupported)}) {
		t.Fatal("expected SSH_FX_OP_UNSUPPORTED to be recognized")
	}
	if isSFTPOpUnsupported(&sftp.StatusError{Code: uint32(sftp.ErrSSHFxFailure)}) {
		t.Fatal("unexpected match for SSH_FX_FAILURE")
	}
	if isSFTPOpUnsupported(io.EOF) {
		t.Fatal("unexpected match for io.EOF")
	}
}

// startLocalSFTPServer 启动进程内 SSH+SFTP 服务；可选 dropOnPosixRename 在收到 posix-rename 后直接断开通道模拟丢回执。
func startLocalSFTPServer(t *testing.T, dropOnPosixRename bool) (*ssh.Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var posixCount, renameCount atomic.Int32
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		NoClientAuth: true,
	}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				conn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					ch, chReqs, err := incoming.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range chReqs {
							if req.Type != "subsystem" {
								req.Reply(false, nil)
								continue
							}
							req.Reply(true, nil)
							if !dropOnPosixRename {
								server, err := sftp.NewServer(ch)
								if err == nil {
									_ = server.Serve()
									server.Close()
								}
								return
							}
							// 使用管道拦截客户端发往 SFTP 服务端的报文，计数 rename 并在 posix-rename 时丢回执断开。
							clientToServerR, clientToServerW := io.Pipe()
							server, err := sftp.NewServer(struct {
								io.Reader
								io.WriteCloser
							}{
								Reader:      clientToServerR,
								WriteCloser: ch,
							})
							if err != nil {
								return
							}
							done := make(chan struct{})
							go func() {
								defer close(done)
								_ = server.Serve()
								server.Close()
							}()
							if err := forwardCountingSFTPPackets(ch, clientToServerW, &posixCount, &renameCount); err != nil {
								_ = clientToServerW.CloseWithError(err)
							} else {
								_ = clientToServerW.Close()
							}
							_ = ch.Close()
							<-done
							return
						}
					}()
				}
			}()
		}
	}()

	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, &posixCount, &renameCount
}

func forwardCountingSFTPPackets(src io.Reader, dst io.Writer, posixCount, renameCount *atomic.Int32) error {
	const (
		sshFxpRename   = 18
		sshFxpExtended = 200
	)
	lenBuf := make([]byte, 4)
	for {
		if _, err := io.ReadFull(src, lenBuf); err != nil {
			return err
		}
		pktLen := binary.BigEndian.Uint32(lenBuf)
		payload := make([]byte, pktLen)
		if _, err := io.ReadFull(src, payload); err != nil {
			return err
		}
		if len(payload) > 0 {
			switch payload[0] {
			case sshFxpRename:
				renameCount.Add(1)
			case sshFxpExtended:
				if strings.Contains(string(payload), "posix-rename@openssh.com") {
					posixCount.Add(1)
					// 模拟服务端在收到 posix-rename 后丢回执并断开连接。
					return io.ErrUnexpectedEOF
				}
			}
		}
		if _, err := dst.Write(lenBuf); err != nil {
			return err
		}
		if _, err := dst.Write(payload); err != nil {
			return err
		}
	}
}

func TestTransferFileWithOutcome_PreCommitFailuresZero(t *testing.T) {
	tmp := t.TempDir()
	local := filepath.Join(tmp, "src.txt")
	if err := os.WriteFile(local, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Run("非法远端路径", func(t *testing.T) {
		got, err := TransferFileWithOutcome(t.Context(), nil, local, "relative/path", nil)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})

	t.Run("本地文件不存在", func(t *testing.T) {
		got, err := TransferFileWithOutcome(t.Context(), nil, filepath.Join(tmp, "missing"), "/tmp/dest", nil)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})

	t.Run("超出最大文件限制", func(t *testing.T) {
		sec := &config.TransferSecurityConfig{MaxFileSize: 2}
		got, err := TransferFileWithOutcome(t.Context(), nil, local, "/tmp/dest", sec)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})

	t.Run("空SSH客户端", func(t *testing.T) {
		got, err := TransferFileWithOutcome(t.Context(), nil, local, "/tmp/dest", nil)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})

	t.Run("提交前取消", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		got, err := TransferFileWithOutcome(ctx, nil, local, "/tmp/dest", nil)
		if !errors.Is(err, context.Canceled) || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and context.Canceled", got, err)
		}
	})

	t.Run("超出允许目录", func(t *testing.T) {
		client, _, _ := startLocalSFTPServer(t, false)
		sec := &config.TransferSecurityConfig{AllowedDirectories: []string{filepath.Join(tmp, "allowed")}}
		got, err := TransferFileWithOutcome(t.Context(), client, local, filepath.Join(tmp, "denied", "out.txt"), sec)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})
}

func TestTransferFileWithOutcome_AppliedAndDroppedReplyNoSecondRename(t *testing.T) {
	tmp := t.TempDir()
	local := filepath.Join(tmp, "src.txt")
	content := []byte("transfer-payload")
	if err := os.WriteFile(local, content, 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(tmp, "nested", "dest.txt")
	sec := &config.TransferSecurityConfig{AllowedDirectories: []string{tmp}}

	t.Run("成功上传返回Applied", func(t *testing.T) {
		client, _, _ := startLocalSFTPServer(t, false)
		got, err := TransferFileWithOutcome(t.Context(), client, local, dest, sec)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("outcome = %+v, want Applied=true", got)
		}
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(content) {
			t.Fatalf("content = %q, want %q", data, content)
		}
	})

	t.Run("PosixRename丢回执返回Unconfirmed且不回退Rename", func(t *testing.T) {
		client, posixCount, renameCount := startLocalSFTPServer(t, true)
		dropDest := filepath.Join(tmp, "drop", "dest.txt")
		got, err := TransferFileWithOutcome(t.Context(), client, local, dropDest, sec)
		if err == nil {
			t.Fatal("expected error on dropped posix-rename reply")
		}
		if got != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("outcome = %+v, want Unconfirmed=true", got)
		}
		if posixCount.Load() != 1 || renameCount.Load() != 0 {
			t.Fatalf("packet counts posix=%d rename=%d, want posix=1 rename=0", posixCount.Load(), renameCount.Load())
		}
	})
}

func TestDownloadFileWithOutcome_Outcomes(t *testing.T) {
	tmp := t.TempDir()
	remote := filepath.Join(tmp, "remote.txt")
	content := []byte("download-payload")
	if err := os.WriteFile(remote, content, 0644); err != nil {
		t.Fatal(err)
	}
	sec := &config.TransferSecurityConfig{AllowedDirectories: []string{tmp}}

	t.Run("非法远端路径零证据", func(t *testing.T) {
		got, err := DownloadFileWithOutcome(t.Context(), nil, "rel/file", filepath.Join(tmp, "out"), nil)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})

	t.Run("本地路径穿越零证据", func(t *testing.T) {
		got, err := DownloadFileWithOutcome(t.Context(), nil, remote, filepath.Join(tmp, "..", "escape"), nil)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
	})

	t.Run("成功下载返回Applied", func(t *testing.T) {
		client, _, _ := startLocalSFTPServer(t, false)
		dest := filepath.Join(tmp, "dl", "file.txt")
		got, err := DownloadFileWithOutcome(t.Context(), client, remote, dest, sec)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("outcome = %+v, want Applied=true", got)
		}
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(content) {
			t.Fatalf("content = %q, want %q", data, content)
		}
	})

	t.Run("本地rename失败返回零证据并清理临时文件", func(t *testing.T) {
		client, _, _ := startLocalSFTPServer(t, false)
		// 目标是非空目录，os.Rename 必然失败。
		destDir := filepath.Join(tmp, "occupied")
		if err := os.MkdirAll(filepath.Join(destDir, "child"), 0700); err != nil {
			t.Fatal(err)
		}
		got, err := DownloadFileWithOutcome(t.Context(), client, remote, destDir, sec)
		if err == nil || got != (plugin.WriteOutcome{}) {
			t.Fatalf("got (%+v, %v), want zero outcome and error", got, err)
		}
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".mini-download-") {
				t.Fatalf("temporary file was not cleaned up: %s", entry.Name())
			}
		}
	})

	t.Run("旧函数委托保持兼容", func(t *testing.T) {
		client, _, _ := startLocalSFTPServer(t, false)
		dest := filepath.Join(tmp, "legacy.txt")
		if err := DownloadFileWithContext(t.Context(), client, remote, dest, sec); err != nil {
			t.Fatalf("legacy DownloadFileWithContext failed: %v", err)
		}
		if err := TransferFileWithContext(t.Context(), client, dest, filepath.Join(tmp, "legacy-up.txt"), sec); err != nil {
			t.Fatalf("legacy TransferFileWithContext failed: %v", err)
		}
	})
}
