package sdk

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestSavedAuditPlanTrial(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	srv := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		switch {
		case strings.Contains(cmd, "SSHD_CONFIG_SCOPE"):
			return "PermitRootLogin yes # SECRET_FROM_HOST\nPasswordAuthentication yes\n", 0 // missing trailer
		case strings.Contains(cmd, "REBOOT_REQUIRED="):
			return "REBOOT_REQUIRED=yes\nREBOOT_SOURCE=debian-flag\n\n===FK_PLAN_END===\n", 0
		case strings.Contains(cmd, "---FK_AUDIT_HEALTH_NPROC---"):
			return "---DF---\n/dev/vda ext4 100 84 16 84% /\n---MEM---\nMem: 1000 300 700\n---LOAD---\n0.15\n---FK_AUDIT_HEALTH_NPROC---\n4\n---FK_AUDIT_HEALTH_END---\n", 0
		case strings.Contains(cmd, "systemctl show") && strings.Contains(cmd, "nginx.service"):
			return "Id=nginx.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\n", 0
		default:
			return "", 1
		}
	})
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	known := knownhosts.Line([]string{net.JoinHostPort(srv.ip, strconv.Itoa(srv.port))}, srv.publicKey)
	if err := os.WriteFile(filepath.Join(sshDir, "known_hosts"), []byte(known+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	host, err := a.CreateHost(&Host{Name: "Pilot", IP: srv.ip, Port: srv.port, User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}
	packages := extension.Store(a.store.DataDir())
	bundle := auditPinsInstall(t, packages, "0.1.0", true)
	source := strings.Replace(auditPinsHeader, "- hosts: all", "- name: Pilot\n    hosts: all", 1) + "      - name: Resources\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n" + auditPinsTask(bundle.Manifest.ID, "web", true)
	if _, err := a.SaveAuditPlan(AuditPlanDocument{}, source, nil); err == nil {
		t.Fatal("saved without reviewed selection")
	}
	doc, err := a.SaveAuditPlan(AuditPlanDocument{}, source, map[string]string{bundle.Manifest.ID: bundle.Digest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetProject(doc.ID); !errors.Is(err, store.ErrProjectNotFound) {
		t.Fatalf("ordinary access: %v", err)
	}
	if err := a.DeleteProject(doc.ID); !errors.Is(err, store.ErrProjectNotFound) {
		t.Fatalf("ordinary delete: %v", err)
	}
	if err := a.UninstallPlugin(bundle.Manifest.ID, bundle.Digest); err == nil {
		t.Fatal("removed pinned package")
	}
	loaded, err := a.GetAuditPlan(doc.ID)
	if err != nil || loaded.Pins[bundle.Manifest.ID] != bundle.Digest || loaded.Source != source {
		t.Fatalf("reopen: %v", err)
	}
	if srv.authAttempts.Load() != 0 {
		t.Fatal("save contacted asset")
	}
	result, err := a.RunAuditPlanTrial(t.Context(), *loaded, host)
	if err != nil {
		t.Fatal(err)
	}
	if result.AverageScore != 90 || result.ScoredHosts != 1 || result.PassCount != 1 || result.MediumCount != 1 || len(srv.recordedCommands()) != 2 {
		t.Fatalf("bad result: %+v %+v", result, result.Hosts)
	}
	release, err := a.PublishAuditPlan(*loaded)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RevokePlugin(bundle.Manifest.ID, bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunAuditPlanTrial(t.Context(), *loaded, host); err == nil || srv.authAttempts.Load() != 1 {
		t.Fatalf("revocation not enforced before dial: %v", err)
	}
	if _, err := a.RunSecurityAudit(t.Context(), []int64{host}, SecurityAuditOptions{ReleaseID: release.ID}, nil); !errors.Is(err, errReleaseDependency) || srv.authAttempts.Load() != 1 {
		t.Fatal("revoked release reached SSH", err)
	}
	template, err := a.NewAuditPlanTemplate(false)
	if err != nil {
		t.Fatal(err)
	}
	revised, err := a.SaveAuditPlan(*doc, template, nil)
	if err != nil || len(revised.Pins) != 0 {
		t.Fatalf("remove check: %v", err)
	}
	if _, err := a.SaveAuditPlan(*doc, source, nil); !errors.Is(err, ErrProjectEditConflict) {
		t.Fatalf("stale save: %v", err)
	}
	if _, err := a.RunAuditPlanTrial(t.Context(), *doc, host); !errors.Is(err, ErrProjectEditConflict) {
		t.Fatalf("stale run: %v", err)
	}
	if err := a.DeleteAuditPlan(*doc); !errors.Is(err, ErrProjectEditConflict) {
		t.Fatalf("stale deletion: %v", err)
	}
	if err := a.UninstallPlugin(bundle.Manifest.ID, bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteAuditPlan(*revised); err != nil {
		t.Fatal(err)
	}
	history, err := a.store.GetSecurityAuditReport(result.ID)
	if err != nil || history.PluginDigests[bundle.Manifest.ID] != bundle.Digest || history.PlanSHA256 != result.PlanSHA256 {
		t.Fatalf("lost historical snapshot: %v", err)
	}

	// Only the two applicable fixed checks should be sent. A missing trailer
	// preserves a confirmed risk without publishing a score or remediation.
	source = `plays:
  - name: Baseline
    hosts: all
    gather_facts: false
    tasks:
      - name: Login
        type: audit_check
        args: {check: ssh_config}
        audit: {id: custom_login}
      - name: Skipped
        type: audit_check
        args: {check: exposed_ports, allowed_ports: [65432]}
        when: "false"
        audit: {id: skip}
      - name: Restart
        type: audit_check
        args: {check: reboot_required}
        audit: {id: restart}
`
	baseline, err := a.SaveAuditPlan(AuditPlanDocument{}, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	trial, err := a.RunAuditPlanTrial(t.Context(), *baseline, host)
	if err != nil {
		t.Fatal(err)
	}
	hr := trial.Hosts[0]
	if len(srv.recordedCommands()) != 4 || hr.ApplicableChecks != 2 || hr.CompletedChecks != 1 || hr.HighCount != 1 || !hr.ScoreUnavailable || hr.SecurityScore != nil || hr.HealthScore == nil || *hr.HealthScore != 97 {
		t.Fatalf("partial assessment: %+v", hr)
	}
	for _, f := range hr.Findings {
		if f.RemediationTemplate != "" || strings.Contains(f.Evidence, "SECRET_FROM_HOST") {
			t.Fatal("unexpected evidence or action")
		}
	}

	published, err := a.PublishAuditPlan(*baseline)
	if err != nil {
		t.Fatal(err)
	}
	other, err := a.CreateHost(&Host{Name: "same IP", IP: srv.ip, Port: srv.port, User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{host, other}
	opts := SecurityAuditOptions{ReleaseID: published.ID}
	first, err := a.RunSecurityAudit(t.Context(), ids, opts, nil)
	if err != nil || first.TotalHosts != 2 || first.Hosts[0].HostID != host || first.Hosts[1].HostID != other || first.HighCount != 2 || first.Comparison != nil {
		t.Fatal("published run", err)
	}
	opts.TriggerSource = "schedule"
	second, err := a.RunSecurityAudit(t.Context(), ids, opts, nil)
	if err != nil || second.Comparison == nil || second.Comparison.PreviousID != first.ID {
		t.Fatal("missing comparison", err)
	}
	if len(srv.recordedCommands()) != 12 {
		t.Fatal("unexpected number of remote reads")
	}
	history, err = a.store.GetSecurityAuditReport(second.ID)
	if err != nil || history.ReleaseID != published.ID || history.Comparison == nil || history.Comparison.PreviousID != first.ID {
		t.Fatal("lost comparison", err)
	}
}
