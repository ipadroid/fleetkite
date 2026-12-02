package main

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestValidateEditableTextBytes(t *testing.T) {
	if err := validateEditableTextBytes([]byte("hello\n中文配置=true\n")); err != nil {
		t.Fatalf("expected valid UTF-8 text, got %v", err)
	}
	if err := validateEditableTextBytes([]byte{}); err != nil {
		t.Fatalf("expected empty file allowed, got %v", err)
	}
	if err := validateEditableTextBytes([]byte("abc\x00def")); err == nil {
		t.Fatal("expected NUL binary file to be rejected")
	}
	if err := validateEditableTextBytes([]byte{0xff, 0xfe, 0xfd}); err == nil {
		t.Fatal("expected invalid UTF-8 bytes to be rejected")
	}
	oversize := bytes.Repeat([]byte("a"), maxTerminalTextFileBytes+1)
	if err := validateEditableTextBytes(oversize); err == nil {
		t.Fatal("expected oversize file (>1 MiB) to be rejected")
	}
}

func TestParseQuickConnectAddress(t *testing.T) {
	cases := []struct {
		raw      string
		wantUser string
		wantHost string
		wantPort int
		wantErr  bool
	}{
		{raw: "root@10.0.0.1:2222", wantUser: "root", wantHost: "10.0.0.1", wantPort: 2222},
		{raw: "ubuntu@host.example.com", wantUser: "ubuntu", wantHost: "host.example.com", wantPort: 0},
		{raw: "192.168.1.10:2200", wantUser: "", wantHost: "192.168.1.10", wantPort: 2200},
		{raw: "ssh://ops@[::1]:2222", wantUser: "ops", wantHost: "::1", wantPort: 2222},
		{raw: "   ", wantErr: true},
		{raw: "root@bad host", wantErr: true},
		{raw: "root@10.0.0.1:99999", wantErr: true},
	}
	for _, tc := range cases {
		user, host, port, err := parseQuickConnectAddress(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("parseQuickConnectAddress(%q) expected error", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("parseQuickConnectAddress(%q) unexpected error: %v", tc.raw, err)
		}
		if user != tc.wantUser || host != tc.wantHost || port != tc.wantPort {
			t.Fatalf("parseQuickConnectAddress(%q) = (%q,%q,%d), want (%q,%q,%d)",
				tc.raw, user, host, port, tc.wantUser, tc.wantHost, tc.wantPort)
		}
	}
}

func TestParseLinuxMetricsOutput(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 2, 0, 0, 0, time.UTC)
	sample1 := strings.Join([]string{
		"__STAT__",
		"cpu  1000 0 200 8800 0 0 0 0 0 0",
		"__MEM__",
		"MemTotal:        8000000 kB",
		"MemFree:         2000000 kB",
		"MemAvailable:    6000000 kB",
		"__LOAD__",
		"0.42 0.35 0.28 1/240 1234",
		"__DISK__",
		"/dev/vda1 10000000 4000000 6000000 40% /",
		"__NET__",
		"Inter-|   Receive",
		" face |bytes packets",
		"    lo: 99999 10 0 0 0 0 0 0 99999 10 0 0 0 0 0 0",
		"  eth0: 100000 100 0 0 0 0 0 0 50000 50 0 0 0 0 0 0",
		"__UPTIME__",
		"3665.20 1234.00",
	}, "\n")

	m1, snap1 := parseLinuxMetricsOutput(sample1, nil, t0)
	if !m1.Supported {
		t.Fatalf("expected Supported=true, reason=%s", m1.Reason)
	}
	if m1.MemPercent != 25.0 {
		t.Fatalf("expected MemPercent 25.0, got %.1f", m1.MemPercent)
	}
	if m1.DiskPercent != 40.0 {
		t.Fatalf("expected DiskPercent 40.0, got %.1f", m1.DiskPercent)
	}
	if m1.Load1 != "0.42" || m1.Load5 != "0.35" || m1.Load15 != "0.28" {
		t.Fatalf("unexpected load values: %s %s %s", m1.Load1, m1.Load5, m1.Load15)
	}
	if m1.UptimeSec != 3665 {
		t.Fatalf("expected UptimeSec 3665, got %d", m1.UptimeSec)
	}

	// 5 秒后的第二次采样：CPU 增加 500 总 tick，其中 250 idle => 50.0%；网卡 rx+50000 tx+25000 => 10000 / 5000 B/s
	sample2 := strings.Replace(sample1, "cpu  1000 0 200 8800", "cpu  1200 0 250 9050", 1)
	sample2 = strings.Replace(sample2, "eth0: 100000 100 0 0 0 0 0 0 50000", "eth0: 150000 120 0 0 0 0 0 0 75000", 1)
	m2, _ := parseLinuxMetricsOutput(sample2, snap1, t0.Add(5*time.Second))
	if m2.CPUPercent != 50.0 {
		t.Fatalf("expected delta CPUPercent 50.0, got %.1f", m2.CPUPercent)
	}
	if m2.NetRxBps != 10000 || m2.NetTxBps != 5000 {
		t.Fatalf("expected NetRxBps=10000 NetTxBps=5000, got rx=%d tx=%d", m2.NetRxBps, m2.NetTxBps)
	}

	unsup, snapUnsup := parseLinuxMetricsOutput("__UNSUPPORTED__\n", nil, t0)
	if unsup.Supported || snapUnsup != nil {
		t.Fatalf("expected unsupported non-Linux output, got %+v", unsup)
	}
}

func TestAdhocTicketLifecycleAndReconnect(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "terminal.html"), []byte("<!doctype html>"), 0600); err != nil {
		t.Fatal(err)
	}
	server, err := newTerminalServer(os.DirFS(dir), func(context.Context, int64) (*util.SSHClient, string, error) {
		return nil, "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.close()

	rawURL, err := server.issueAdhoc(util.SSHConfig{
		Host:          "10.0.0.2",
		Port:          22,
		User:          "ops",
		Password:      "secret-pw",
		KeyPassphrase: "secret-passphrase",
	}, "ops@10.0.0.2:22", "zh")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Fragment
	reconnected, err := server.reconnectTab(token, "")
	if err != nil || !strings.Contains(reconnected, "#"+token) {
		t.Fatalf("expected adhoc reconnect to succeed, got url=%q err=%v", reconnected, err)
	}
	server.mu.Lock()
	ticket := server.tickets[token]
	cfgPtr := ticket.adhocConfig
	server.mu.Unlock()
	if cfgPtr == nil || cfgPtr.Password != "secret-pw" {
		t.Fatal("expected adhoc config to remain while ticket active")
	}
	duplicateURL, err := server.duplicateQuickConnectTab(token)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := url.Parse(duplicateURL)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.Fragment == token {
		t.Fatal("expected an independent terminal ticket")
	}
	server.mu.Lock()
	duplicateConfig := server.tickets[duplicate.Fragment].adhocConfig
	server.mu.Unlock()

	server.revoke(token)
	if cfgPtr.Password != "" || cfgPtr.KeyPassphrase != "" {
		t.Fatal("expected adhoc secrets to be wiped on revoke")
	}
	if duplicateConfig.Password != "secret-pw" || duplicateConfig.KeyPassphrase != "secret-passphrase" {
		t.Fatal("revoking the source ticket must leave the duplicate usable")
	}
	if _, err := server.duplicateQuickConnectTab(token); err == nil {
		t.Fatal("expected duplication of closed terminal to fail")
	}
	server.revoke(duplicate.Fragment)
	if duplicateConfig.Password != "" || duplicateConfig.KeyPassphrase != "" {
		t.Fatal("expected duplicate secrets to be wiped on revoke")
	}
}
