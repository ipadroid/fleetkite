package executor

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
)

func serverKey(server config.Server) string {
	if server.AssetID > 0 {
		return fmt.Sprintf("asset:%d", server.AssetID)
	}
	return "endpoint:" + server.User + "@" + net.JoinHostPort(server.IP, strconv.Itoa(server.Port))
}

// splitHostPattern splits host pattern by comma or colon, trimming whitespace
func splitHostPattern(pattern string) []string {
	var result []string
	for _, field := range strings.Split(pattern, ",") {
		field = strings.TrimSpace(field)
		if _, err := netip.ParseAddr(field); err == nil {
			result = append(result, field)
			continue
		}
		for _, part := range strings.Split(field, ":") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				result = append(result, trimmed)
			}
		}
	}
	return result
}

// getMatchedServers filters servers based on the host pattern
// Supports comma and colon separators (e.g., "web_servers,db_servers" or "web_servers:db_servers")
func (tr *TaskRunner) getMatchedServers(pattern string) []config.Server {
	if pattern == "all" || pattern == "*" {
		return tr.config.Servers
	}

	// Split by comma or colon for multiple hosts/groups
	subPatterns := splitHostPattern(pattern)

	var matched []config.Server
	seen := make(map[string]bool)

	for _, subPattern := range subPatterns {
		subMatched := tr.matchServersForSinglePattern(subPattern)
		for _, s := range subMatched {
			key := serverKey(tr.config.GetEffectiveServer(s))
			if !seen[key] {
				seen[key] = true
				matched = append(matched, s)
			}
		}
	}
	return matched
}

// MatchTargets applies the execution engine's target matching to a resolved inventory.
func MatchTargets(cfg *config.Config, pattern string) []config.Server {
	runner := TaskRunner{config: cfg}
	return runner.getMatchedServers(pattern)
}

// MatchExecutionTargets applies the runtime limit as a view of the inventory.
func MatchExecutionTargets(cfg *config.Config, pattern string) []config.Server {
	matched := MatchTargets(cfg, pattern)
	if strings.TrimSpace(cfg.ExecutionLimit) == "" {
		return matched
	}
	allowed := make(map[string]bool)
	for _, server := range MatchTargets(cfg, cfg.ExecutionLimit) {
		allowed[serverKey(cfg.GetEffectiveServer(server))] = true
	}
	var targets []config.Server
	for _, server := range matched {
		if allowed[serverKey(cfg.GetEffectiveServer(server))] {
			targets = append(targets, server)
		}
	}
	return targets
}

// UnmatchedTargets reports individual selectors that match no inventory host.
func UnmatchedTargets(cfg *config.Config, pattern string) []string {
	missing := []string{}
	if pattern == "all" || pattern == "*" {
		return missing
	}
	runner := TaskRunner{config: cfg}
	seen := make(map[string]bool)
	for _, target := range splitHostPattern(pattern) {
		if !seen[target] && len(runner.matchServersForSinglePattern(target)) == 0 {
			missing = append(missing, target)
		}
		seen[target] = true
	}
	return missing
}

// HasExecutionTargets checks whether at least one play selects a server.
func HasExecutionTargets(cfg *config.Config) bool {
	for _, play := range cfg.Plays {
		if len(MatchExecutionTargets(cfg, play.Hosts)) != 0 {
			return true
		}
	}
	return false
}

// matchServersForSinglePattern matches servers for a single (non-OR) pattern
func (tr *TaskRunner) matchServersForSinglePattern(pattern string) []config.Server {
	if pattern == "all" || pattern == "*" {
		return tr.config.Servers
	}
	var matched []config.Server

	for _, server := range tr.config.Servers {
		// Check IP match
		if server.IP == pattern {
			matched = append(matched, server)
			continue
		}
		// Check Groups match
		for _, g := range server.Groups {
			if g == pattern {
				matched = append(matched, server)
				break
			}
		}
	}
	return matched
}

// findServerByHost looks up a server by hostname or IP from the config
// Supports comma and colon separators (e.g., "web_servers,db_servers" or "web_servers:db_servers")
func (tr *TaskRunner) findServerByHost(host string) *config.Server {
	// Split by comma or colon
	subPatterns := splitHostPattern(host)

	for _, subPattern := range subPatterns {
		if server := tr.findServerBySingleHost(subPattern); server != nil {
			return server
		}
	}
	return nil
}

// findServerBySingleHost looks up a server for a single (non-OR) pattern
func (tr *TaskRunner) findServerBySingleHost(host string) *config.Server {
	// First check direct IP match
	for _, s := range tr.config.Servers {
		if s.IP == host {
			return &s
		}
	}

	// Check group membership (new inventory format)
	if group, ok := tr.config.Inventory[host]; ok {
		expandedHosts := config.ExpandInventoryHosts(group.Hosts)
		for _, ip := range expandedHosts {
			// Skip group references
			if _, isGroup := tr.config.Inventory[ip]; isGroup {
				continue
			}
			for _, s := range tr.config.Servers {
				if s.IP == ip {
					return &s
				}
			}
		}
	}

	// Check server groups
	for _, s := range tr.config.Servers {
		for _, g := range s.Groups {
			if g == host {
				return &s
			}
		}
	}

	return nil
}
