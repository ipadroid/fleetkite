package sdk

import (
	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"testing"
)

func TestFreezeAuditPreset(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, kind := range []string{"", "resources", "unknown"} {
		if _, err := a.FreezeAuditPreset(false, kind); err == nil {
			t.Fatal(kind)
		}
	}
	for kind, count := range map[string]int{"quick": 8, "standard": 16, "production": 24} {
		r, err := a.FreezeAuditPreset(false, kind)
		if err != nil || r.ID <= 0 || r.PlanID != securityaudit.PresetPlanID(kind) {
			t.Fatal(r, err)
		}
		if again, err := a.FreezeAuditPreset(false, kind); err != nil || again != r {
			t.Fatal(again, err)
		}
		doc, err := a.GetAuditPlanRelease(r.ID)
		if err != nil || doc.ID != 0 || len(doc.Pins) > 0 {
			t.Fatal(err)
		}
		plan, err := auditplan.Parse(doc.Source)
		if err != nil || len(plan.Tasks) != count {
			t.Fatal(err)
		}
		for i, task := range plan.Tasks {
			if task.Audit.Enabled != (i < 16) {
				t.Fatal(i, task)
			}
		}
		if _, err := a.prepareRelease(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	drafts, err := a.ListAuditPlans()
	if err != nil || len(drafts) != 0 {
		t.Fatal(drafts, err)
	}
	before, err := a.FreezeAuditPreset(false, "quick")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.SaveSecurityAuditPolicy(securityaudit.AuditPolicy{DisabledChecks: securityaudit.BuiltinCheckIDs()}); err != nil {
		t.Fatal(err)
	}
	after, err := a.FreezeAuditPreset(false, "quick")
	if err != nil || before.ID == after.ID || before.PlanID != after.PlanID {
		t.Fatal(after, err)
	}
	host, err := a.CreateHost(&Host{Name: "test", IP: "127.0.0.1", Port: 1, User: "ops", Password: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	var prev int64
	for range 2 {
		report, err := a.RunSecurityAudit(t.Context(), []int64{host}, SecurityAuditOptions{ReleaseID: after.ID}, nil)
		if err != nil || !report.ScoreUnavailable || report.PlaybookID != after.PlanID || report.Hosts[0].ApplicableChecks != 0 {
			t.Fatal(report, err)
		}
		if prev != 0 && (report.Comparison == nil || report.Comparison.PreviousID != prev) {
			t.Fatal(report.Comparison)
		}
		prev = report.ID
	}
}
