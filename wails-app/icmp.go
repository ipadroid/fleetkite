package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const icmpTimeout = 3 * time.Second

var pingRTT = regexp.MustCompile(`(?i)[=<]\s*([0-9]+(?:[.,][0-9]+)?)\s*(?:ms|мс|毫秒)`)

// PingHostICMP sends one ICMP echo request to the saved host.
func (a *App) PingHostICMP(hostID int64) (*PingResult, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}
	host, err := a.sdk.GetHost(hostID)
	if err != nil {
		return nil, fmt.Errorf("host not found: %w", err)
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, icmpTimeout)
	defer cancel()

	address := strings.TrimSpace(host.IP)
	ip, err := netip.ParseAddr(address)
	if err != nil {
		addresses, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", address)
		if lookupErr != nil || len(addresses) == 0 {
			return &PingResult{Error: fmt.Sprintf("could not resolve %q: %v", address, lookupErr)}, nil
		}
		ip = addresses[0]
	}
	ip = ip.Unmap()
	output, err := icmpCommand(ctx, ip).CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return &PingResult{Error: "ICMP echo reply timed out"}, nil
	}
	if err != nil {
		details := strings.TrimSpace(string(output))
		if details == "" {
			details = err.Error()
		}
		return &PingResult{Error: "ICMP ping failed: " + details}, nil
	}
	return readPingReply(string(output), runtime.GOOS == "windows", ip.Is4()), nil
}

func readPingReply(output string, windows, ipv4 bool) *PingResult {
	rtt := pingRTT.FindStringSubmatch(output)
	// Windows can exit successfully after a router replies with an unreachable status.
	if windows && ((ipv4 && !strings.Contains(strings.ToLower(output), "ttl=")) || (!ipv4 && len(rtt) == 0)) {
		return &PingResult{Error: "No ICMP echo reply received"}
	}
	result := &PingResult{Success: true}
	if len(rtt) > 0 {
		millis, _ := strconv.ParseFloat(strings.ReplaceAll(rtt[1], ",", "."), 64)
		result.LatencyMs = int64(millis + 0.5)
	}
	return result
}
