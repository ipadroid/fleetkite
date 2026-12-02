package main

import (
	"context"
	"net/netip"
	"testing"

	"github.com/ipadroid/fleetkite/sdk"
)

func TestReadPingReply(t *testing.T) {
	tests := []struct {
		name    string
		output  string
		windows bool
		ipv4    bool
		success bool
		ms      int64
	}{
		{name: "unix round trip", output: "64 bytes from 127.0.0.1: icmp_seq=0 ttl=64 time=12.345 ms", ipv4: true, success: true, ms: 12},
		{name: "windows localized reply", output: "Antwort von 192.0.2.1: Bytes=32 Zeit=7ms TTL=64", windows: true, ipv4: true, success: true, ms: 7},
		{name: "windows unreachable with successful exit", output: "Reply from 192.0.2.2: Destination host unreachable.", windows: true, ipv4: true},
		{name: "windows IPv6 echo reply", output: "Reply from ::1: time=2ms", windows: true, success: true, ms: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := readPingReply(test.output, test.windows, test.ipv4)
			if result.Success != test.success || result.LatencyMs != test.ms || (!test.success && result.Error == "") {
				t.Fatalf("unexpected result: %+v", result)
			}
		})
	}
}

func TestAppPingHostICMPLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), icmpTimeout)
	defer cancel()
	if output, err := icmpCommand(ctx, netip.MustParseAddr("127.0.0.1")).CombinedOutput(); err != nil {
		t.Skipf("system ICMP loopback is unavailable: %v (%s)", err, output)
	}

	app, cleanup := setupTestApp(t)
	defer cleanup()
	id, err := app.CreateHost(&sdk.Host{IP: "127.0.0.1", Port: 1, User: "icmp-only"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := app.PingHostICMP(id)
	if err != nil || !result.Success {
		t.Fatalf("ICMP should succeed independently of the SSH port and credentials: %+v, %v", result, err)
	}
	if _, err := app.PingHostICMP(id + 1); err == nil {
		t.Fatal("an unknown inventory host was accepted")
	}
}
