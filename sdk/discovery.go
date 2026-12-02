package sdk

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/sdk/store"
)

const discoveryLimit = 256

type DiscoveryCandidate struct {
	IP   string `json:"ip"`
	Port int    `json:"port"`
}

type DiscoveryResult struct {
	Checked    int                  `json:"checked"`
	Candidates []DiscoveryCandidate `json:"candidates"`
}

type AssetImportResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

func discoveryTargets(cidr string) ([]netip.Addr, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 24 {
		return nil, fmt.Errorf("enter an IPv4 network from /24 through /32")
	}
	prefix = prefix.Masked()
	targets := make([]netip.Addr, 0, 1<<(32-prefix.Bits()))
	for ip := prefix.Addr(); prefix.Contains(ip); ip = ip.Next() {
		if ip.IsUnspecified() || ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			return nil, fmt.Errorf("invalid address for TCP discovery: %s", ip)
		}
		targets = append(targets, ip)
	}
	if prefix.Bits() <= 30 {
		targets = targets[1 : len(targets)-1]
	}
	return targets, nil
}

// DiscoverPorts checks TCP reachability on one explicit port in the selected scope.
func (m *InventoryManager) DiscoverPorts(ctx context.Context, cidr string, port int) (DiscoveryResult, error) {
	if port < 1 || port > 65535 {
		return DiscoveryResult{}, fmt.Errorf("port must be from 1 to 65535")
	}
	targets, err := discoveryTargets(cidr)
	if err != nil {
		return DiscoveryResult{}, err
	}
	opened := make([]bool, len(targets))
	var workers sync.WaitGroup
	jobs := make(chan int, len(targets))
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	for range min(16, len(targets)) {
		workers.Go(func() {
			dialer := net.Dialer{Timeout: 600 * time.Millisecond}
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(targets[i].String(), strconv.Itoa(port)))
				if err == nil {
					_ = conn.Close()
					opened[i] = true
				}
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return DiscoveryResult{}, err
	}
	result := DiscoveryResult{Checked: len(targets), Candidates: []DiscoveryCandidate{}}
	for i, open := range opened {
		if open {
			result.Candidates = append(result.Candidates, DiscoveryCandidate{IP: targets[i].String(), Port: port})
		}
	}
	return result, nil
}

// ImportDiscoveredAssets deduplicates reviewed candidates by address and port.
func (m *InventoryManager) ImportDiscoveredAssets(ctx context.Context, candidates []DiscoveryCandidate, user string) (AssetImportResult, error) {
	if len(candidates) == 0 || len(candidates) > discoveryLimit {
		return AssetImportResult{}, fmt.Errorf("select between 1 and %d candidate endpoints", discoveryLimit)
	}
	user = strings.TrimSpace(user)
	if len(user) > 128 || strings.ContainsAny(user, "\r\n\x00") {
		return AssetImportResult{}, fmt.Errorf("invalid SSH user")
	}
	hosts := make([]store.Host, len(candidates))
	for i, candidate := range candidates {
		ip, err := netip.ParseAddr(candidate.IP)
		if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() ||
			candidate.Port < 1 || candidate.Port > 65535 {
			return AssetImportResult{}, fmt.Errorf("invalid candidate endpoint at row %d", i+1)
		}
		hosts[i] = store.Host{IP: ip.String(), Port: candidate.Port, User: user}
	}
	count, err := m.store.ImportHostEndpoints(ctx, hosts)
	if err != nil {
		return AssetImportResult{}, err
	}
	return AssetImportResult{Added: count, Skipped: len(hosts) - count}, nil
}
