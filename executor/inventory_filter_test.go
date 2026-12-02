package executor

import (
	"testing"

	"github.com/ipadroid/fleetkite/config"
)

// TestGetMatchedServersAll tests matching all servers
func TestGetMatchedServersAll(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1", User: "root"},
				{IP: "192.168.1.2", User: "root"},
				{IP: "192.168.1.3", User: "root"},
			},
		},
	}

	tests := []struct {
		name    string
		pattern string
		expected int
	}{
		{"Match all with 'all'", "all", 3},
		{"Match all with '*'", "*", 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matched := tr.getMatchedServers(tt.pattern)
			if len(matched) != tt.expected {
				t.Errorf("Expected %d servers, got %d", tt.expected, len(matched))
			}
		})
	}
}

// TestGetMatchedServersSingle tests single server/pattern matching
func TestGetMatchedServersSingle(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1", User: "root", Groups: []string{"web"}},
				{IP: "192.168.1.2", User: "root", Groups: []string{"db"}},
				{IP: "192.168.1.3", User: "root", Groups: []string{"web", "app"}},
			},
		},
	}

	tests := []struct {
		name     string
		pattern  string
		expected []string
	}{
		{"Match by IP", "192.168.1.1", []string{"192.168.1.1"}},
		{"Match by group web", "web", []string{"192.168.1.1", "192.168.1.3"}},
		{"Match by group db", "db", []string{"192.168.1.2"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matched := tr.getMatchedServers(tt.pattern)
			ips := make([]string, len(matched))
			for i, s := range matched {
				ips[i] = s.IP
			}

			if len(matched) != len(tt.expected) {
				t.Errorf("Expected %d servers, got %d", len(tt.expected), len(matched))
				return
			}

			for i, expectedIP := range tt.expected {
				if ips[i] != expectedIP {
					t.Errorf("Expected IP %s at position %d, got %s", expectedIP, i, ips[i])
				}
			}
		})
	}
}

// TestGetMatchedServersORSyntax tests OR syntax with colon separator
func TestGetMatchedServersORSyntax(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1", Groups: []string{"web"}},
				{IP: "192.168.1.2", Groups: []string{"db"}},
				{IP: "192.168.1.3", Groups: []string{"cache"}},
			},
		},
	}

	// Test OR syntax: "web:db" should match both web and db groups
	matched := tr.getMatchedServers("web:db")
	if len(matched) != 2 {
		t.Errorf("Expected 2 servers for 'web:db', got %d", len(matched))
	}

	// Verify no duplicates
	seen := make(map[string]bool)
	for _, s := range matched {
		if seen[s.IP] {
			t.Errorf("Duplicate server found: %s", s.IP)
		}
		seen[s.IP] = true
	}
}

// TestMatchServersForSinglePattern tests the single pattern matching logic
func TestMatchServersForSinglePattern(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Inventory: config.Inventory{
				"web": {
					Hosts: []string{"192.168.1.1", "192.168.1.2"},
				},
			},
			Servers: []config.Server{
				{IP: "192.168.1.1", Groups: []string{"web"}},
				{IP: "192.168.1.2", Groups: []string{"web"}},
				{IP: "192.168.1.3", Groups: []string{"db"}},
			},
		},
	}

	tests := []struct {
		name     string
		pattern  string
		expected int
	}{
		{"Match web group", "web", 2},
		{"Match by IP", "192.168.1.1", 1},
		{"Match db group", "db", 1},
		{"No match", "nonexistent", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matched := tr.matchServersForSinglePattern(tt.pattern)
			if len(matched) != tt.expected {
				t.Errorf("Expected %d, got %d", tt.expected, len(matched))
			}
		})
	}
}

// TestFindServerByHost tests host lookup with OR syntax
func TestFindServerByHost(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1", Groups: []string{"web"}},
				{IP: "192.168.1.2", Groups: []string{"db"}},
				{IP: "192.168.1.3", Groups: []string{"cache"}},
			},
		},
	}

	tests := []struct {
		name    string
		host    string
		matches bool
	}{
		{"Find by IP", "192.168.1.1", true},
		{"Find by group", "web", true},
		{"Find by OR syntax - first match", "web:db", true},
		{"Find by OR syntax - second match", "nonexistent:db", true},
		{"No match", "nonexistent", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := tr.findServerByHost(tt.host)
			if tt.matches && server == nil {
				t.Errorf("Expected to find server for '%s'", tt.host)
			}
			if !tt.matches && server != nil {
				t.Errorf("Expected no server for '%s', got %s", tt.host, server.IP)
			}
		})
	}
}

// TestFindServerBySingleHost tests single host lookup
func TestFindServerBySingleHost(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Inventory: config.Inventory{
				"web": {
					Hosts: []string{"192.168.1.1", "192.168.1.2"},
				},
			},
			Servers: []config.Server{
				{IP: "192.168.1.1", Groups: []string{"web"}},
				{IP: "192.168.1.2", Groups: []string{"web"}},
				{IP: "192.168.1.3", Groups: []string{"db"}},
			},
		},
	}

	tests := []struct {
		name    string
		host    string
		wantIP  string
	}{
		{"Direct IP match", "192.168.1.1", "192.168.1.1"},
		{"Group lookup", "web", "192.168.1.1"}, // First server in group
		{"Group lookup second", "db", "192.168.1.3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := tr.findServerBySingleHost(tt.host)
			if server == nil {
				t.Fatalf("Expected server for '%s', got nil", tt.host)
			}
			if server.IP != tt.wantIP {
				t.Errorf("Expected IP %s, got %s", tt.wantIP, server.IP)
			}
		})
	}
}

// TestFindServerBySingleHostNoMatch tests when no server is found
func TestFindServerBySingleHostNoMatch(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1"},
			},
		},
	}

	server := tr.findServerBySingleHost("nonexistent")
	if server != nil {
		t.Errorf("Expected nil for nonexistent host, got %s", server.IP)
	}
}

// TestGetMatchedServersDeduplication tests that duplicate servers are not returned
func TestGetMatchedServersDeduplication(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1", Groups: []string{"web", "app"}},
				{IP: "192.168.1.2", Groups: []string{"db"}},
			},
		},
	}

	// OR pattern that might match same server through different groups
	matched := tr.getMatchedServers("web:app")
	if len(matched) != 1 {
		t.Errorf("Expected 1 unique server, got %d", len(matched))
	}
	if matched[0].IP != "192.168.1.1" {
		t.Errorf("Expected 192.168.1.1, got %s", matched[0].IP)
	}
}

// TestGetMatchedServersEmptyPattern tests behavior with empty pattern
func TestGetMatchedServersEmptyPattern(t *testing.T) {
	tr := &TaskRunner{
		config: &config.Config{
			Servers: []config.Server{
				{IP: "192.168.1.1"},
			},
		},
	}

	// Empty pattern should return nil (no match)
	matched := tr.getMatchedServers("")
	if len(matched) != 0 {
		t.Errorf("Expected 0 servers for empty pattern, got %d", len(matched))
	}
}