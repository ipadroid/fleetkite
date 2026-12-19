package config

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestExpandIPRange_ValidAndCompatibility(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "single ipv4", in: "192.168.1.10", want: []string{"192.168.1.10"}},
		{name: "hostname", in: "web-01.example.com", want: []string{"web-01.example.com"}},
		{name: "ipv6 bracketed", in: "[2001:db8::1]", want: []string{"[2001:db8::1]"}},
		{name: "single bracket range", in: "10.0.0.[1-3]", want: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}},
		{name: "five layers allowed", in: "a[1-1].b[2-2].c[3-3].d[4-4].e[5-5]", want: []string{"a1.b2.c3.d4.e5"}},
		{name: "maxint boundary without overflow", in: fmt.Sprintf("h[%d-%d]", math.MaxInt-2, math.MaxInt), want: []string{
			"h" + strconv.Itoa(math.MaxInt-2),
			"h" + strconv.Itoa(math.MaxInt-1),
			"h" + strconv.Itoa(math.MaxInt),
		}},
		{name: "single maxint value", in: fmt.Sprintf("h[%d-%d]", math.MaxInt, math.MaxInt), want: []string{
			"h" + strconv.Itoa(math.MaxInt),
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandIPRange(tc.in)
			if err != nil {
				t.Fatalf("expandIPRange(%q) unexpected error: %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("expandIPRange(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestExpandIPRange_ExactLimitAllowed(t *testing.T) {
	got, err := expandIPRange("10.0.[0-9].[0-99]")
	if err != nil {
		t.Fatalf("unexpected error at exact limit 1000: %v", err)
	}
	if len(got) != 1000 {
		t.Fatalf("len = %d, want 1000", len(got))
	}
	if got[0] != "10.0.0.0" || got[999] != "10.0.9.99" {
		t.Fatalf("unexpected bounds: first=%s last=%s", got[0], got[999])
	}
}

func TestExpandIPRange_Errors(t *testing.T) {
	huge := "99999999999999999999999999999"
	tests := []struct {
		name        string
		in          string
		wantContain string
	}{
		{name: "single range exceeds 1000", in: "10.0.0.[0-1000]", wantContain: "maximum of 1000"},
		{name: "product exceeds 1000", in: "10.0.[0-9].[0-100]", wantContain: "maximum of 1000"},
		{name: "six static layers", in: "a[1-1].b[1-1].c[1-1].d[1-1].e[1-1].f[1-1]", wantContain: "nesting depth"},
		{name: "six dynamic layers", in: "[[[[[[1-1]-1]-1]-1]-1]-1]", wantContain: "nesting depth"},
		{name: "reversed range", in: "10.0.0.[10-1]", wantContain: "reversed IP range"},
		{name: "start overflow", in: "10.0.0.[" + huge + "-1]", wantContain: "invalid range start"},
		{name: "end overflow", in: "10.0.0.[1-" + huge + "]", wantContain: "invalid range end"},
		{name: "maxint span rejected before loop", in: fmt.Sprintf("h[0-%d]", math.MaxInt), wantContain: "maximum of 1000"},
		{name: "dynamic reversed range", in: "[[2-2]-1]", wantContain: "reversed IP range"},
		{name: "dynamic exceeds limit", in: "[[0-0]-1000]", wantContain: "maximum of 1000"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandIPRange(tc.in)
			if err == nil {
				t.Fatalf("expandIPRange(%q) succeeded with %d results, want error containing %q", tc.in, len(got), tc.wantContain)
			}
			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Fatalf("expandIPRange(%q) error = %q, want substring %q", tc.in, err.Error(), tc.wantContain)
			}
		})
	}
}

func TestResolveTargets_ReportsExactServerIndex(t *testing.T) {
	cfg := &Config{
		Servers: []Server{
			{IP: "192.168.1.[1-2]"},
			{IP: "192.168.1.[10-5]"},
		},
	}
	err := cfg.resolveTargets()
	if err == nil {
		t.Fatal("resolveTargets() succeeded, want error")
	}
	if !strings.Contains(err.Error(), "servers[1].ip") {
		t.Fatalf("error = %q, want substring %q", err.Error(), "servers[1].ip")
	}
}

func TestExpandInventoryHosts_ValidationAndCompatibility(t *testing.T) {
	t.Run("full range across octet boundary", func(t *testing.T) {
		got, err := expandInventoryHosts([]string{"10.0.0.254-10.0.1.1"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"10.0.0.254", "10.0.0.255", "10.0.1.0", "10.0.1.1"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("slash 16 boundary allowed", func(t *testing.T) {
		got, err := expandInventoryHosts([]string{"10.0.0.0-10.0.255.255"})
		if err != nil {
			t.Fatalf("unexpected error for /16: %v", err)
		}
		if len(got) != 65536 {
			t.Fatalf("len = %d, want 65536", len(got))
		}
		if got[0] != "10.0.0.0" || got[65535] != "10.0.255.255" {
			t.Fatalf("unexpected bounds: first=%s last=%s", got[0], got[65535])
		}
	})

	t.Run("preserves hostnames groups ipv6 and dedup order", func(t *testing.T) {
		hosts := []string{
			"web-01.example.com",
			"web-nodes",
			"2001:db8::1",
			"192.168.1.10-12",
			"192.168.1.11",
			"::1",
			"web-01.example.com",
		}
		got := ExpandInventoryHosts(hosts)
		want := []string{
			"web-01.example.com",
			"web-nodes",
			"2001:db8::1",
			"192.168.1.10",
			"192.168.1.11",
			"192.168.1.12",
			"::1",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("public wrapper returns nil on error without partial results", func(t *testing.T) {
		hosts := []string{"192.168.1.1-3", "10.0.0.0-10.1.0.0"}
		if got := ExpandInventoryHosts(hosts); got != nil {
			t.Fatalf("ExpandInventoryHosts(%v) = %v, want nil", hosts, got)
		}
	})
}

func TestExpandInventoryHosts_Errors(t *testing.T) {
	tests := []struct {
		name        string
		in          string
		wantContain string
	}{
		{name: "exceeds slash 16", in: "10.0.0.0-10.1.0.0", wantContain: "65536"},
		{name: "short reversed", in: "192.168.1.20-10", wantContain: "reversed"},
		{name: "full reversed", in: "192.168.2.1-192.168.1.1", wantContain: "reversed"},
		{name: "invalid start octet", in: "192.168.256.1-5", wantContain: "invalid IPv4"},
		{name: "invalid short end octet", in: "192.168.1.1-256", wantContain: "invalid IPv4"},
		{name: "invalid full end octet", in: "192.168.1.1-192.168.1.300", wantContain: "invalid IPv4"},
		{name: "overflow octet", in: "192.168.1.1-9999999999999999999999999", wantContain: "invalid IPv4"},
		{name: "leading zero octet", in: "192.168.01.1-5", wantContain: "invalid IPv4"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandInventoryHosts([]string{tc.in})
			if err == nil {
				t.Fatalf("expandInventoryHosts(%q) succeeded with %d results, want error containing %q", tc.in, len(got), tc.wantContain)
			}
			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantContain)
			}
		})
	}
}

func TestResolveServersFromInventory_ReportsExactHostIndex(t *testing.T) {
	cfg := &Config{
		Inventory: Inventory{
			"web": {
				Hosts: []string{"192.168.1.10", "192.168.1.20-10"},
			},
		},
	}
	err := cfg.ResolveServersFromInventory()
	if err == nil {
		t.Fatal("ResolveServersFromInventory() succeeded, want error")
	}
	if !strings.Contains(err.Error(), "inventory.web.hosts[1]") {
		t.Fatalf("error = %q, want substring %q", err.Error(), "inventory.web.hosts[1]")
	}
}
