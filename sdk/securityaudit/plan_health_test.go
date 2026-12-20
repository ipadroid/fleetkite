package securityaudit

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/logger"
)

// Keep the pilot's thresholds aligned with the existing evidence evaluator
// without allowing a plan to mutate the user's workspace policy.
func TestPlanHealthBaseline(t *testing.T) {
	const sample = "---DF---\n/dev/vda1 ext4 10000 8400 1600 84% /\n---MEM---\nMem: 4096 1200 1500 10 1396 2800\n---LOAD---\n0.25 0.20 0.18\n"
	base := DefaultAuditPolicy()
	args := map[string]any{"check": "system_health"}
	opts, err := auditplan.ParseHealthOptions(args)
	if err != nil || opts.DiskMediumPercent != base.DiskMediumPercent || opts.DiskHighPercent != base.DiskHighPercent || opts.MemMediumPercent != base.MemMediumPercent || opts.MemHighPercent != base.MemHighPercent {
		t.Fatalf("default thresholds differ: %+v %v", opts, err)
	}
	for medium, want := range map[int]string{80: SeverityMedium, 84: SeverityMedium, 85: SeverityPass} {
		args["disk_medium_percent"] = medium
		opts, err := auditplan.ParseHealthOptions(args)
		if err != nil {
			t.Fatal(err)
		}
		policy := base
		policy.DiskMediumPercent = opts.DiskMediumPercent
		if got := parseSystemHealth(sample, 4, policy); got.Severity != want {
			t.Fatalf("84%% disk, warning at %d%%: got %s, want %s", medium, got.Severity, want)
		}
	}
}

func TestHealthVerdictReportContract(t *testing.T) {
	const raw = "---DF---\n/dev/secret ext4 1000 950 50 95% /private-mount\n---MEM---\nMEM_UNAVAILABLE\n---LOAD---\n0.5 0.2 0.1\n"
	log := logger.NewDiscardLogger().WithSecretScope()
	defer log.ReleaseSecretScope()
	log.AddSecrets("95%")
	opts, err := auditplan.ParseHealthOptions(map[string]any{"check": "system_health"})
	if err != nil {
		t.Fatal(err)
	}
	sample := auditplan.MeasureHealth(raw, 4)
	v, err := sample.Verdict(opts, log.Redact)
	if err != nil {
		t.Fatal(err)
	}
	if sample.Complete() || v.Severity != SeverityHigh || !strings.Contains(v.Evidence, "***MASKED***") {
		t.Fatalf("missing memory must not hide a confirmed disk risk: %+v", v)
	}
	// Only the host supplies the check ID, completion state and title.
	host := HostReport{HostID: 1, Name: "sample", Status: HostStatusScanned}
	FinalizeHostFindings(&host, []Finding{{
		ID: "host_health", Category: CategorySystem, Title: "系统资源", Status: CheckIncomplete,
		Severity: v.Severity, Summary: v.Summary, Evidence: v.Evidence, Recommendation: v.Recommendation,
	}})
	if !host.ScoreUnavailable || host.HighCount != 1 || host.CompletedChecks != 0 || host.ApplicableChecks != 1 {
		t.Fatalf("unexpected host coverage: %+v", host)
	}
	html, err := RenderHTMLReport(Report{TotalHosts: 1, ScannedHosts: 1, HighCount: host.HighCount, ScoreUnavailable: true, Hosts: []HostReport{host}})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"/dev/secret", "private-mount", "95%", "MEM_UNAVAILABLE"} {
		if strings.Contains(string(html), forbidden) {
			t.Fatalf("report leaked %q", forbidden)
		}
	}
	if !strings.Contains(string(html), "***MASKED***") || !strings.Contains(string(html), v.Summary) {
		t.Fatal("report lost redacted evidence or confirmed risk summary")
	}
}
