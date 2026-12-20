package auditplan

import (
	"slices"
	"testing"
)

func TestBuiltinPolicyBounds(t *testing.T) {
	for _, args := range []map[string]any{
		{"check": "ssh_config", "command": "x"},
		{"check": "ssh_bruteforce", "ssh_bruteforce_high": 20},
		{"check": "ssh_bruteforce", "ssh_bruteforce_medium": "10"},
		{"check": "persistence_check", "high_cpu_percent": 101},
		{"check": "exposed_ports", "allowed_ports": []any{1, 65536}},
		{"check": "exposed_ports", "allowed_ports": []any{"22"}},
		{"check": "exposed_ports", "allowed_ports": true},
		{"check": "exposed_ports", "exposed_ports_medium_count": 0},
		{"check": "time_sync", "allowed_ports": []any{}},
	} {
		if _, err := parseBuiltin(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	ports := []any{65535, 22, 22}
	o, err := parseBuiltin(map[string]any{"check": "exposed_ports", "allowed_ports": ports})
	if err != nil || !slices.Equal(o.AllowedPorts, []int{22, 65535}) || ports[0] != 65535 {
		t.Fatal(o, err)
	}
}
