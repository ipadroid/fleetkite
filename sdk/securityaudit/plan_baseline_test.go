package securityaudit

import (
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/internal/auditplan"
)

func TestPlanScoreDimensions(t *testing.T) {
	f := []Finding{{ID: "system_health", CheckID: FindingSSHConfig, Status: CheckChecked, Severity: SeverityMedium},
		{ID: "cpu", CheckID: FindingSystemHealth, Status: CheckIncomplete, Severity: SeverityInfo},
		{ID: "extra", CheckID: "time_sync", Status: CheckDisabled, Severity: SeverityInfo}}
	var h HostReport
	FinalizePlanFindings(&h, f)
	if h.SecurityScore == nil || *h.SecurityScore != 90 || h.HealthScore != nil || !h.ScoreUnavailable || h.ApplicableChecks != 2 {
		t.Fatal(h)
	}
	f = []Finding{{ID: "a", CheckID: FindingSSHConfig, Status: CheckChecked, Severity: SeverityMedium}, {ID: "b", CheckID: "filesystem_health", Status: CheckChecked, Severity: SeverityHigh}}
	FinalizePlanFindings(&h, f)
	if *h.SecurityScore != 90 || *h.HealthScore != 80 || h.Score != 70 || h.ScoreUnavailable {
		t.Fatal(h)
	}
	for i := 0; i < 4; i++ {
		f = append(f, Finding{CheckID: "time_sync", Status: CheckChecked, Severity: SeverityHigh})
	}
	FinalizePlanFindings(&h, f)
	html, err := RenderHTMLReport(Report{Hosts: []HostReport{h}})
	if err != nil || !strings.Contains(string(html), "安全分 90 · 健康分 0") {
		t.Fatalf("lost real zero %v", err)
	}
}
func TestLifecycleScope(t *testing.T) {
	for _, tc := range []struct{ date, os, version, status, severity string }{
		{"2026-12-20", "ubuntu", "24.04", CheckChecked, SeverityPass},
		{"2026-12-20", "ubuntu", "20.04", CheckChecked, SeverityMedium},
		{"2027-05-03", "ubuntu", "22.04", CheckIncomplete, SeverityInfo},
		{"2026-12-20", "rocky", "10.2", CheckChecked, SeverityPass},
		{"2026-12-20", "rocky", "10.evil", CheckIncomplete, SeverityInfo},
		{"2027-07-01", "rocky", "10.1", CheckIncomplete, SeverityInfo},
		{"2026-12-20", "debian", "10", CheckIncomplete, SeverityInfo},
	} {
		now, _ := time.Parse("2006-01-02", tc.date)
		f := lifecycleFinding("ID="+tc.os+"\nVERSION_ID=\""+tc.version+"\"\n", now)
		if f.Status != tc.status || f.Severity != tc.severity {
			t.Errorf("case %v: %+v", tc, f)
		}
	}
}

func TestPlanCacheAndEvidence(t *testing.T) {
	for _, prefix := range []string{"", "CACHE=recent\nCACHE=stale\n"} {
		f := PlanFinding(auditplan.BuiltinOptions{Check: FindingPendingUpdates}, prefix+"SOURCE=apt\nTOTAL=0\nSECURITY=0")
		if f.Status != CheckIncomplete || f.Severity == SeverityPass {
			t.Fatalf("ambiguous cache data: %+v", f)
		}
	}
	for _, cache := range []string{"stale", "unknown", "recent"} {
		f := PlanFinding(auditplan.BuiltinOptions{Check: FindingPendingUpdates}, "CACHE="+cache+"\nSOURCE=apt\nTOTAL=0\nSECURITY=0")
		if (f.Status == CheckChecked) != (cache == "recent") || (f.Severity == SeverityPass) != (cache == "recent") {
			t.Errorf("%s: %+v", cache, f)
		}
	}
	f := PlanFinding(auditplan.BuiltinOptions{Check: FindingPendingUpdates}, "CACHE=stale\nSOURCE=apt\nTOTAL=3\nSECURITY=1")
	if f.Status != CheckIncomplete || f.Severity != SeverityMedium {
		t.Fatal(f)
	}
	f = PlanFinding(auditplan.BuiltinOptions{Check: FindingSSHConfig}, "PermitRootLogin yes # hidden-secret\nPasswordAuthentication no")
	if strings.Contains(f.Evidence, "hidden-secret") {
		t.Error("leaked SSH comments")
	}
}
