package main

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

func TestDesktopAuditPlanLifecycle(t *testing.T) {
	client, err := sdk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	a := &App{sdk: client}
	src, err := a.NewAuditPlanTemplate(false)
	if err != nil {
		t.Fatal(err)
	}
	src = strings.Replace(src, "enabled: true", "enabled: false", 1)
	plan, err := a.SaveAuditPlan(sdk.AuditPlanDocument{}, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := a.ListAuditPlans()
	if err != nil || len(list) != 1 || list[0].Name != plan.Name {
		t.Fatalf("list: %+v %v", list, err)
	}
	base, err := a.GetAuditPlan(plan.ID)
	if err != nil || base.Source != src {
		t.Fatalf("read: %v", err)
	}
	id, err := client.CreateHost(&sdk.Host{Name: "offline", IP: "127.0.0.1", Port: 22, User: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunSecurityAuditWithOptions("hosts", nil, []int64{id}, plan.ID); err == nil {
		t.Fatal("allowed restricted plan through legacy playbook runner")
	}
	report, err := a.RunAuditPlanTrial(*base, id)
	if err != nil || report.SourceType != securityaudit.SourceTypeAuditPlan || report.ScannedHosts != 1 || report.Hosts[0].ApplicableChecks != 0 || !report.ScoreUnavailable {
		t.Fatalf("unexpected disabled trial: %+v %v", report, err)
	}
	if err := a.DeleteAuditPlan(*plan); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunAuditPlanTrial(*base, id); err == nil {
		t.Fatal("deleted plan was executed")
	}
}
