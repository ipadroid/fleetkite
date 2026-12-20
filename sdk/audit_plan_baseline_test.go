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
