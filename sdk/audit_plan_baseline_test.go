package sdk

import (
	"context"
	"slices"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

type fakeBaselineHost struct {
	auditPlanTemplateHost
	seen []string
}

func (h *fakeBaselineHost) Baseline(ctx context.Context, o auditplan.BuiltinOptions) (auditplan.Verdict, string, bool) {
	h.seen = append(h.seen, o.Check)
	return auditplan.Verdict{Severity: "pass", Summary: "ok"}, "", true
}
func TestAuditBaselines(t *testing.T) {
	p := securityaudit.DefaultAuditPolicy()
	p.DisabledChecks = []string{"ssh_config", "system_health"}
	p.AllowedPorts = []int{22, 3306}
	p.SSHBruteforceHigh = 99
	for kind, count := range map[string]int{"quick": 8, "standard": 16} {
		for _, english := range []bool{false, true} {
			source, err := baselineTemplate(p, english, kind)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := auditplan.Parse(source)
			if err != nil || len(doc.Tasks) != count {
				t.Fatal(kind, err)
			}
			if !slices.Equal(doc.Tasks[2].Builtin.AllowedPorts, p.AllowedPorts) || doc.Tasks[1].Builtin.SSHHigh != 99 {
				t.Fatal("policy lost")
			}
			for _, task := range doc.Tasks {
				if task.Builtin.Check != "system_health" && securityaudit.PlanScript(task.Builtin.Check) == "" {
					t.Fatal(task.Builtin.Check)
				}
			}
			plan, err := auditruntime.Prepare(source, extension.Store(t.TempDir()), extension.ProjectLock{})
			if err != nil {
				t.Fatal(err)
			}
			host := &fakeBaselineHost{}
			h := runPlanTarget(t.Context(), plan, auditruntime.Target{ID: 1}, func(context.Context) (auditruntime.Host, error) { return host, nil })
			if h.CompletedChecks != count-2 || len(host.seen) != count-2 || slices.Contains(host.seen, "ssh_config") || h.ScoreUnavailable {
				t.Fatal(h, host.seen)
			}
		}
	}
}

func TestProductionBaselineScope(t *testing.T) {
	for _, english := range []bool{false, true} {
		source, err := baselineTemplate(securityaudit.DefaultAuditPolicy(), english, "production")
		if err != nil {
			t.Fatal(err)
		}
		p, err := auditruntime.Prepare(source, extension.Store(t.TempDir()), extension.ProjectLock{})
		if err != nil {
			t.Fatal(err)
		}
		host := &fakeBaselineHost{}
		h := runPlanTarget(t.Context(), p, auditruntime.Target{ID: 1}, func(context.Context) (auditruntime.Host, error) { return host, nil })
		if len(h.Findings) != 24 || h.ApplicableChecks != 16 || len(host.seen) != 15 {
			t.Fatal("unexpected default scope", h.ApplicableChecks, len(h.Findings), host.seen)
		}
		optional := map[string]bool{}
		for _, f := range h.Findings {
			if !auditplan.IsProductionCheck(f.CheckID) {
				continue
			}
			optional[f.CheckID] = true
			if f.Status != securityaudit.CheckDisabled || slices.Contains(host.seen, f.CheckID) {
				t.Fatal(f)
			}
		}
		if len(optional) != 8 {
			t.Fatal(optional)
		}
	}
}

func TestProductionTargetScopeAndScores(t *testing.T) {
	source := `plays:
- hosts: all
  gather_facts: false
  tasks:
  - name: Service
    type: audit_check
    when: host.id == 1
    args: {check: critical_services, target: app.service, expected: active}
    audit: {id: svc, enabled: true}
  - name: Kernel
    type: audit_check
    when: host.id == 1
    args: {check: kernel_policy, target: kernel.kptr_restrict, expected: "2"}
    audit: {id: kp, enabled: true}
`
	plan, err := auditruntime.Prepare(source, extension.Store(t.TempDir()), extension.ProjectLock{})
	if err != nil {
		t.Fatal(err)
	}
	h := runPlanTarget(t.Context(), plan, auditruntime.Target{ID: 2}, func(context.Context) (auditruntime.Host, error) { t.Fatal("out of scope"); return nil, nil })
	if h.ApplicableChecks != 0 || !h.ScoreUnavailable {
		t.Fatal(h)
	}
	h = runPlanTarget(t.Context(), plan, auditruntime.Target{ID: 1}, func(context.Context) (auditruntime.Host, error) { return productionHost{}, nil })
	if h.CompletedChecks != 2 || h.Score != 80 || h.HealthScore == nil || *h.HealthScore != 90 || h.SecurityScore == nil || *h.SecurityScore != 90 {
		t.Fatal(h)
	}
}

type productionHost struct{ auditPlanTemplateHost }

func (productionHost) Baseline(_ context.Context, o auditplan.BuiltinOptions) (auditplan.Verdict, string, bool) {
	if securityaudit.PlanReadScript(o) == "" {
		return auditplan.Verdict{}, "", false
	}
	out := "STATUS=ok\nLOAD_STATE=loaded\nACTIVE_STATE=inactive"
	if o.Check == "kernel_policy" {
		out = "KP_STATE=OK\nKP_VALUE=1"
	}
	f := securityaudit.PlanFinding(o, out)
	return securityaudit.PlanVerdict(f), f.RemediationTemplate, f.Status == securityaudit.CheckChecked
}
