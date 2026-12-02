package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalSessionLogger_StripsANSIAndTimestamps(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "session.log")

	logger := newTerminalSessionLogger()
	if err := logger.start(logPath, true); err != nil {
		t.Fatalf("start logger: %v", err)
	}
	if logger.path() != logPath {
		t.Fatalf("expected active path %q, got %q", logPath, logger.path())
	}

	logger.write([]byte("\x1b[32mops@host\x1b[0m:~# echo hello\r\n"))
	logger.write([]byte("\x1b]0;title\x07world\r\npartial_without_newline"))

	stopped := logger.stop()
	if stopped != logPath {
		t.Fatalf("expected stopped path %q, got %q", logPath, stopped)
	}
	if logger.path() != "" {
		t.Fatalf("expected empty path after stop, got %q", logger.path())
	}

	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat log: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 file perm, got %o", info.Mode().Perm())
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "\x1b") || strings.Contains(text, "title") {
		t.Fatalf("expected ANSI/OSC stripped, got %q", text)
	}
	if !strings.Contains(text, "] ops@host:~# echo hello\n") ||
		!strings.Contains(text, "] world\n") ||
		!strings.Contains(text, "] partial_without_newline\n") {
		t.Fatalf("unexpected log contents:\n%s", text)
	}
}

func TestTerminalServer_SessionLogLifecycle(t *testing.T) {
	server := &terminalServer{
		tickets: map[string]*terminalTicket{
			"tok-1": {hostID: 7, language: "zh"},
		},
	}
	dir := t.TempDir()
	p, err := server.startSessionLog("tok-1", dir, "../prod/web:01", false)
	if err != nil {
		t.Fatalf("startSessionLog: %v", err)
	}
	if !strings.HasPrefix(filepath.Base(p), "prod_web_01-") {
		t.Fatalf("unexpected sanitized filename: %s", filepath.Base(p))
	}
	if got := server.sessionLogPath("tok-1"); got != p {
		t.Fatalf("sessionLogPath got %q want %q", got, p)
	}

	server.tickets["tok-1"].logger.write([]byte("line-one\n"))
	stopped, err := server.stopSessionLog("tok-1")
	if err != nil || stopped != p {
		t.Fatalf("stopSessionLog: err=%v path=%q", err, stopped)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read written log: %v", err)
	}
	if string(data) != "line-one\n" {
		t.Fatalf("expected 'line-one\\n', got %q", string(data))
	}
}
