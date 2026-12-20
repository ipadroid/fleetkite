package sdk

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestAuditReleaseIsolationAndRestore(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// No applicable checks: explicitly verify the no-connection branch.
	host, err := a.CreateHost(&Host{Name: "asset", IP: "127.0.0.1", Port: 1, User: "user", Password: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	bundle := auditPinsInstall(t, extension.Store(a.store.DataDir()), "0.1.0", true)
	source := strings.Replace(auditPinsHeader, "- hosts: all", "- name: Published\n    hosts: all", 1) + auditPinsTask(bundle.Manifest.ID, "disabled", false)
	doc, err := a.SaveAuditPlan(AuditPlanDocument{}, source, map[string]string{bundle.Manifest.ID: bundle.Digest})
	if err != nil {
		t.Fatal(err)
	}
	release, err := a.PublishAuditPlan(*doc)
	if err != nil || release.ID <= 0 || release.PlanID != doc.ID || len(release.Digest) != 64 {
		t.Fatal(release, err)
	}
	if again, err := a.PublishAuditPlan(*doc); err != nil || again != release {
		t.Fatal(again, err)
	}
	next, err := a.SaveAuditPlan(*doc, strings.Replace(source, "Published", "Later", 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.PublishAuditPlan(*doc); !errors.Is(err, ErrProjectEditConflict) {
		t.Fatal("stale publication", err)
	}
	if err := a.DeleteAuditPlan(*next); err != nil {
		t.Fatal(err)
	}
	recovered, err := a.GetAuditPlanRelease(release.ID)
	if err != nil || recovered.ID != 0 || recovered.Source != source || recovered.Pins[bundle.Manifest.ID] != bundle.Digest {
		t.Fatal("snapshot changed", err)
	}
	target, err := store.FormatSecurityAuditTargetRef(store.SecurityAuditTargetRef{Scope: "hosts", HostIDs: []int64{host}, ReleaseID: release.ID})
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.store.CreateScheduledTask(&store.ScheduledTask{Name: "pinned", CronExpr: "0 3 * * *", TargetType: store.TargetTypeSecurityAudit, TargetRef: target, MisfirePolicy: store.MisfirePolicySkip, NotifyPolicy: store.NotifyPolicyNone}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	opts := SecurityAuditOptions{ReleaseID: release.ID, TriggerSource: "schedule", ScheduledTaskID: task}
	ids := []int64{host, host}
	report, err := a.RunSecurityAudit(t.Context(), ids, opts, nil)
	if err != nil || report.TotalHosts != 1 || report.PlaybookName != "Published" || report.ReleaseDigest != release.Digest || report.Comparison != nil || !report.ScoreUnavailable || report.Hosts[0].ApplicableChecks != 0 {
		t.Fatal("first run", err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "backup.fkbackup")
	const password = "local-test-passphrase"
	if err = a.WriteWorkspaceBackup(t.Context(), file, password); err != nil {
		t.Fatal(err)
	}
	path, err := RestoreWorkspaceBackup(t.Context(), file, dir, password)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	loaded, err := restored.store.GetScheduledTask(task)
	if err != nil || loaded.TargetRef != target {
		t.Fatal("wrong binding", err)
	}
	list, err := restored.ListAuditPlanReleases()
	if err != nil || len(list) != 1 || list[0] != release {
		t.Fatal(list, err)
	}
	summaries, err := restored.store.ListSecurityAuditReports(1, 0)
	if err != nil || len(summaries) != 1 || summaries[0].ReleaseID != release.ID {
		t.Fatal("missing release summary", err)
	}
	prev, err := restored.store.PreviousPublishedAudit(doc.ID)
	if err != nil || prev == nil || prev.ReleaseDigest != release.Digest || prev.ID != report.ID {
		t.Fatal("lost snapshot", err)
	}
	repeated, err := restored.RunSecurityAudit(t.Context(), ids, opts, nil)
	if err != nil || repeated.Comparison == nil || repeated.Comparison.PreviousID != report.ID {
		t.Fatal("restored run lost its comparison baseline", err)
	}
	if _, err := restored.store.DB().Exec("UPDATE security_audit_reports SET payload=? WHERE id=?", "{", repeated.ID); err != nil {
		t.Fatal(err)
	}
	recoveredReport, err := restored.RunSecurityAudit(t.Context(), ids, opts, nil)
	if err != nil || recoveredReport.ID <= repeated.ID || recoveredReport.Comparison != nil {
		t.Fatal("unreadable history prevented independent reporting", err)
	}
	if err := restored.RevokePlugin(bundle.Manifest.ID, bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.RunSecurityAudit(t.Context(), ids, opts, nil); !errors.Is(err, errReleaseDependency) {
		t.Fatal("revoked", err)
	}
	if err := restored.UninstallPlugin(bundle.Manifest.ID, bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.RunSecurityAudit(t.Context(), ids, opts, nil); !errors.Is(err, errReleaseDependency) {
		t.Fatal("missing package", err)
	}
	for _, bad := range []SecurityAuditOptions{{ReleaseID: release.ID, Policy: &securityaudit.AuditPolicy{}}, {ReleaseID: -1}, {ReleaseID: release.ID + 999}} {
		if _, err := restored.RunSecurityAudit(t.Context(), ids, bad, nil); !errors.Is(err, errReleaseUnavailable) {
			t.Fatal("fallback", err)
		}
	}
}
