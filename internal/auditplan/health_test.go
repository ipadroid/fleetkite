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

func TestHealthVerdictOnlyExportsMeasuredNumbersAndPreservesPartialRisk(t *testing.T) {
	const disk = "---DF---\n/dev/secret ext4 10000 8400 1600 84% /secret\n"
	const memory = "---MEM---\nMem: 4096 1200 1500 10 1396 2800\n"
	const load = "---LOAD---\n0.25 0.20 0.18\n"
	for _, tc := range []struct {
		name, section       string
		cores, medium, high int
		want                string
		complete            bool
	}{
		{"warning", disk + memory + load, 4, 80, 90, "medium", true},
		{"at high threshold", disk + memory + load, 4, 80, 84, "high", true},
		{"below warning", disk + memory + load, 4, 85, 90, "pass", true},
		{"missing CPU count", disk + memory + load, 0, 85, 90, "info", false},
		{"missing memory", disk + "---MEM---\nMEM_UNAVAILABLE\n" + load, 4, 80, 84, "high", false},
		{"no results", "", 4, 80, 90, "info", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := ParseHealthOptions(map[string]any{"check": "system_health", "disk_medium_percent": tc.medium, "disk_high_percent": tc.high})
			if err != nil {
				t.Fatal(err)
			}
			sample := MeasureHealth(tc.section, tc.cores)
			v, err := sample.Verdict(opts, func(s string) string { return strings.ReplaceAll(s, "84%", "[masked]") })
			if err != nil || v.Severity != tc.want || sample.Complete() != tc.complete {
				t.Fatalf("unexpected verdict %+v, complete=%t, err=%v", v, sample.Complete(), err)
			}
			if strings.Contains(v.Summary+v.Evidence+v.Recommendation, "secret") || (sample.DiskOK && !strings.Contains(v.Evidence, "[masked]")) {
				t.Fatalf("unsafe evidence: %s", v.Evidence)
			}
			if (!sample.MemoryOK && strings.Contains(v.Evidence, "内存")) || (!sample.LoadOK && strings.Contains(v.Evidence, "负载")) {
				t.Fatal("unavailable measurement exported")
			}
		})
	}
}
