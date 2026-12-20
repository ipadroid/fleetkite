package sdk

import (
	"context"

	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

// runPlanTarget consumes the final results of a single asset once. Generic
// playbook progress, console output and task status never contribute scores.
func runPlanTarget(ctx context.Context, plan *auditruntime.Prepared, target auditruntime.Target, open func(context.Context) (auditruntime.Host, error)) securityaudit.HostReport {
	h := securityaudit.HostReport{
		HostID: target.ID, Name: target.Name, IP: target.IP, Port: target.Port, User: target.User,
		Status: securityaudit.HostStatusScanned,
	}
	results, err := plan.Run(ctx, target, open)
	if err != nil {
		h.Status = securityaudit.HostStatusUnreachable
		h.Error = "无法建立只读体检连接"
		h.Grade = securityaudit.GradeUnreachable
		h.ScoreUnavailable = true
		return h
	}
	findings := make([]securityaudit.Finding, 0, len(results))
	for _, r := range results {
		v := r.Verdict
		findings = append(findings, securityaudit.Finding{
			ID: r.ID, Title: r.Title, Category: securityaudit.CategoryPlaybook,
			Status: r.Status, Severity: v.Severity, Summary: v.Summary,
			Evidence: v.Evidence, Recommendation: v.Recommendation,
		})
	}
	securityaudit.FinalizeHostFindings(&h, findings)
	return h
}
