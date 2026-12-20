package sdk

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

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
			CheckID: r.Builtin, RemediationTemplate: r.Remediation,
			Status: r.Status, Severity: v.Severity, Summary: v.Summary,
			Evidence: v.Evidence, Recommendation: v.Recommendation,
		})
	}
	securityaudit.FinalizePlanFindings(&h, findings)
	return h
}

// AuditPlanDocument is a saved plan or an unsaved copy (ID zero). Pins are
// exact digests, never version ranges or implicit "latest" selections.
type AuditPlanDocument struct {
	ID     int64             `json:"id"`
	Name   string            `json:"name"`
	Source string            `json:"source"`
	Pins   map[string]string `json:"pins"`
}

func (a *FleetKite) NewAuditPlanTemplate(english bool) (string, error) {
	policy, err := a.store.GetSecurityAuditPolicy()
	if err != nil {
		return "", err
	}
	return auditPlanTemplate(policy, english)
}

func (a *FleetKite) recordAuditTrial(ctx context.Context, doc AuditPlanDocument, prepared *auditruntime.Prepared, target auditruntime.Target, open func(context.Context) (auditruntime.Host, error)) (*securityaudit.Report, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	started := time.Now()
	hr := runPlanTarget(ctx, prepared, target, open)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ended := time.Now()
	report := &securityaudit.Report{
		TriggerSource: "manual", SourceType: securityaudit.SourceTypeAuditPlan,
		PlaybookID: doc.ID, PlaybookName: prepared.Name(), AuditProtocol: 1,
		PlanSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(doc.Source))), PluginDigests: doc.Pins,
		TargetSummary: target.Name, StartedAt: started, EndedAt: ended, DurationMS: ended.Sub(started).Milliseconds(),
		TotalHosts: 1, Hosts: []securityaudit.HostReport{hr},
	}
	summarizeAudit(report)
	id, err := a.store.CreateSecurityAuditReport(report)
	if err != nil {
		return nil, err
	}
	report.ID = id
	return report, nil
}
