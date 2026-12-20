package securityaudit

import (
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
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
