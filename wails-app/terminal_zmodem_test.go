package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newBufferedDuplex(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr == nil {
			accepted <- conn
		}
	}()
	c1, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c2 := <-accepted
	t.Cleanup(func() {
		_ = c1.Close()
		_ = c2.Close()
	})
	return c1, c2
}

func TestZmodemSanitizeFilename(t *testing.T) {
	okCases := []struct {
		raw  string
		want string
	}{
		{"report.log", "report.log"},
		{"/etc/passwd", "passwd"},
		{"..\\..\\evil.txt", "evil.txt"},
		{"中文日志.txt", "中文日志.txt"},
	}
	for _, tc := range okCases {
		got, err := sanitizeZmodemFilename(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("sanitizeZmodemFilename(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}
	badCases := []string{"", ".", "..", "a\x00b", "bad\x07name"}
	for _, raw := range badCases {
		if got, err := sanitizeZmodemFilename(raw); err == nil {
			t.Fatalf("sanitizeZmodemFilename(%q) expected error, got %q", raw, got)
		}
	}
}

func TestZmodemRoundTripSendAndReceive(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// 包含所有需要 ZDLE 转义的特殊字节：CAN(0x18)、XON/XOFF(0x11/0x13/0x91/0x93)、DLE(0x10/0x90)、CR+@ 以及二进制随机数据
	payload := append([]byte("hello fleetkite zmodem!\r@line\n"),
		0x00, 0x10, 0x11, 0x13, 0x18, 0x18, 0x7f, 0x8d, 0x90, 0x91, 0x93, 0xc0, 0xff)
	payload = append(payload, bytes.Repeat([]byte("0123456789abcdef"), 512)...)

	srcFile := filepath.Join(srcDir, "special-binary.bin")
	if err := os.WriteFile(srcFile, payload, 0600); err != nil {
		t.Fatal(err)
	}

	cSender, cReceiver := newBufferedDuplex(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sendErrCh := make(chan error, 1)
	go func() {
		sendErrCh <- runZmodemSend(ctx, cSender, cSender, []string{srcFile}, nil)
	}()

	saved, recvErr := runZmodemReceive(ctx, cReceiver, cReceiver, dstDir, nil)
	if recvErr != nil {
		t.Fatalf("runZmodemReceive failed: %v", recvErr)
	}
	if sendErr := <-sendErrCh; sendErr != nil {
		t.Fatalf("runZmodemSend failed: %v", sendErr)
	}
	if len(saved) != 1 || filepath.Base(saved[0]) != "special-binary.bin" {
		t.Fatalf("unexpected saved files: %v", saved)
	}
	got, err := os.ReadFile(saved[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("round-trip payload mismatch: got %d bytes, want %d bytes", len(got), len(payload))
	}
}

func TestZmodemInterceptorTriggersDownloadAndSuppressesRawFrames(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	content := []byte("zmodem interceptor payload\nline2\n")
	srcFile := filepath.Join(srcDir, "demo.txt")
	if err := os.WriteFile(srcFile, content, 0600); err != nil {
		t.Fatal(err)
	}

	// 模拟带缓冲的远端 SSH stdin 通道与输出拦截
	stdinSender, stdinLocal := newBufferedDuplex(t)
	var xtermOut bytes.Buffer
	doneCh := make(chan zmodemStatusEvent, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	interceptor := newTerminalZmodemInterceptor(
		ctx,
		"tok-zm",
		stdinLocal,
		&xtermOut,
		func(ev zmodemStatusEvent) {
			if ev.State == "completed" || ev.State == "error" || ev.State == "cancelled" {
				doneCh <- ev
			}
		},
		zmodemCallbacks{
			pickDownloadDir: func() (string, error) { return dstDir, nil },
		},
	)

	// 先写一段普通终端文本，再写入 ZRQINIT 握手与完整 sz 发送流
	_, _ = interceptor.Write([]byte("prompt$ sz demo.txt\r\n"))

	sendErrCh := make(chan error, 1)
	go func() {
		sendErrCh <- runZmodemSend(ctx, stdinSender, interceptor, []string{srcFile}, nil)
	}()

	select {
	case ev := <-doneCh:
		if ev.State != "completed" {
			t.Fatalf("expected completed, got %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ZMODEM download completion")
	}
	if err := <-sendErrCh; err != nil {
		t.Fatalf("sender failed: %v", err)
	}
	if xtermOut.String() != "prompt$ sz demo.txt\r\n" {
		t.Fatalf("xterm should not receive raw ZMODEM bytes, got %q", xtermOut.String())
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "demo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("downloaded file mismatch: got %q", got)
	}
}

func TestZmodemInterceptorUserCancelSendsCanSequence(t *testing.T) {
	stdinR, stdinW := io.Pipe()
	var xtermOut bytes.Buffer
	doneCh := make(chan zmodemStatusEvent, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	interceptor := newTerminalZmodemInterceptor(
		ctx,
		"tok-cancel",
		stdinW,
		&xtermOut,
		func(ev zmodemStatusEvent) {
			if ev.State == "cancelled" {
				doneCh <- ev
			}
		},
		zmodemCallbacks{
			pickDownloadDir: func() (string, error) { return "", nil }, // 模拟用户在目录选择弹窗点取消
		},
	)

	gotCancel := make(chan []byte, 1)
	go func() {
		buf := make([]byte, len(zmodemCancelSeq))
		_, _ = io.ReadFull(stdinR, buf)
		gotCancel <- buf
	}()

	_, _ = interceptor.Write(buildHexHeader(zrqinit, [4]byte{}))

	select {
	case seq := <-gotCancel:
		if !bytes.Equal(seq, zmodemCancelSeq) {
			t.Fatalf("expected cancel sequence, got %x", seq)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for cancel sequence")
	}
	select {
	case ev := <-doneCh:
		if ev.State != "cancelled" {
			t.Fatalf("expected cancelled event, got %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for cancelled event")
	}
}
