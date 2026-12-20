package sdk

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

type pilotHost struct{ state string }

func (h pilotHost) Facts(context.Context) (extension.HostFacts, error) {
	panic("unexpected facts collection")
}
func (h pilotHost) SystemHealth(context.Context) (auditplan.HealthSample, error) {
	return auditplan.MeasureHealth("---DF---\n/dev/vda ext4 100 84 16 84% /\n---MEM---\nMem: 1000 300 700\n---LOAD---\n0.15\n", 4), nil
}
func (h pilotHost) ServiceStatus(_ context.Context, unit string) (extension.ServiceStatus, error) {
	if h.state == "" {
		return extension.ServiceStatus{}, errors.New("sensitive query failure")
	}
	return extension.ServiceStatus{Unit: unit, LoadState: "loaded", Exists: true, ActiveState: h.state}, nil
}

func TestAuditPlanStructuredReport(t *testing.T) {
	const source = `plays:
  - hosts: all
    gather_facts: false
    tasks:
      - name: Resource use
        type: audit_check
        args: {check: system_health}
        when: host.id != 5
        audit: {id: health}
      - name: Nginx
        type: fleetkite/service-status
        args: {unit: nginx.service}
        when: host.id != 5
        audit: {id: web, severity: high, pass_when: "result.exists && result.activeState == 'active'"}
`
	store := extension.Store(t.TempDir())
	bundle, err := store.Install(extension.Directory(filepath.Join("..", "examples", "plugins", "service-status")))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}
	lock := extension.ProjectLock{Version: 1, Plugins: map[string]extension.Pin{bundle.Manifest.ID: {Digest: bundle.Digest, Version: bundle.Manifest.Version}}}
	plan, err := auditruntime.Prepare(source, store, lock)
	if err != nil {
		t.Fatal(err)
	}
	report := securityaudit.Report{TotalHosts: 5}
	for i, state := range []string{"active", "inactive", "", "unreachable", "skip"} {
		target := auditruntime.Target{ID: int64(i + 1), IP: "192.0.2.1", Port: 22, User: "ops"}
		h := runPlanTarget(t.Context(), plan, target, func(context.Context) (auditruntime.Host, error) {
			if state == "unreachable" {
				return nil, errors.New("sensitive dial failure")
			}
			if state == "skip" {
				t.Fatal("all checks excluded but opened host")
			}
			return pilotHost{state}, nil
		})
		if h.HostID != target.ID || strings.Contains(h.Error, "sensitive") {
			t.Fatalf("invalid report attribution: %+v", h)
		}
		if i < 2 && (h.ScoreUnavailable || h.Score != 90-20*i || h.CompletedChecks != 2) {
			t.Fatalf("wrong score for %s: %+v", state, h)
		}
		if i == 2 && (!h.ScoreUnavailable || h.CompletedChecks != 1 || h.MediumCount != 1 || h.HighCount != 0) {
			t.Fatalf("failed read was scored: %+v", h)
		}
		if i == 4 && (h.ApplicableChecks != 0 || !h.ScoreUnavailable) {
			t.Fatal("excluded checks scored")
		}
		report.Hosts = append(report.Hosts, h)
	}
	summarizeAudit(&report)
	if report.Status != securityaudit.ReportStatusPartial || report.ScoredHosts != 2 || report.AverageScore != 80 || report.UnreachableHosts != 1 || report.HighCount != 1 || report.MediumCount != 3 {
		t.Fatalf("unexpected aggregate: %+v", report)
	}
	out, err := securityaudit.RenderHTMLReport(report)
	if err != nil || strings.Contains(string(out), "sensitive") {
		t.Fatalf("export error or sensitive details exposed: %v", err)
	}
}

func TestAuditPlanTrialHistory(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	source, err := a.NewAuditPlanTemplate(true)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := auditruntime.Prepare(source, extension.Store(t.TempDir()), extension.ProjectLock{})
	if err != nil {
		t.Fatal(err)
	}
	doc := AuditPlanDocument{ID: 42, Source: source}
	target := auditruntime.Target{ID: 7, Name: "test asset"}
	open := func(context.Context) (auditruntime.Host, error) { return pilotHost{}, nil }
	report, err := a.recordAuditTrial(t.Context(), doc, prepared, target, open)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.store.GetSecurityAuditReport(report.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PlaybookID != 42 || got.PlaybookName != "System health audit" || got.ScoreUnavailable || got.AverageScore != 90 || got.AuditProtocol != 1 || len(got.PlanSHA256) != 64 || got.PlanSHA256 != report.PlanSHA256 || got.Hosts[0].HostID != 7 {
		t.Fatalf("invalid stored report: %+v", got)
	}
	html, err := securityaudit.RenderHTMLReport(*got)
	if err != nil || !strings.Contains(string(html), got.PlanSHA256) || strings.Contains(string(html), "disk_medium_percent") {
		t.Fatalf("invalid trial export: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.recordAuditTrial(ctx, doc, prepared, target, open); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	history, err := a.store.ListSecurityAuditReports(10, 0)
	if err != nil || len(history) != 1 || history[0].SourceType != securityaudit.SourceTypeAuditPlan || history[0].PlaybookID != 42 {
		t.Fatalf("history=%+v, err=%v", history, err)
	}
}
