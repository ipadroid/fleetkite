package auditplan

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestHealthOptions(t *testing.T) {
	valid := map[string]any{"check": "system_health", "disk_medium_percent": 1, "disk_high_percent": json.Number("100"), "mem_high_percent": 96.0}
	if got, err := ParseHealthOptions(valid); err != nil || got != (HealthOptions{1, 100, 85, 96}) {
		t.Fatalf("valid options: %+v %v", got, err)
	}
	for _, args := range []map[string]any{
		nil, {"check": "secret"}, {"check": []any{}}, {"check": "system_health", "secret": "command"},
		{"check": "system_health", "disk_high_percent": 80},
		{"check": "system_health", "mem_medium_percent": 96},
	} {
		if _, err := ParseHealthOptions(args); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("expected static validation error, got %v", err)
		}
	}
	for _, raw := range []any{nil, 0, -1, 101, 1.5, math.NaN(), math.Inf(1), "72", true, "{{ secret }}", []any{1}, json.Number("18446744073709551616")} {
		_, err := ParseHealthOptions(map[string]any{"check": "system_health", "disk_medium_percent": raw})
		if err == nil || !strings.Contains(err.Error(), "disk_medium_percent") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid %T: %v", raw, err)
		}
	}
}
