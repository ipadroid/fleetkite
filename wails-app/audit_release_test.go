package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestScheduleUsesConfirmedAuditRelease(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()
	db := app.sdk.Store()
	id, err := db.CreateHost(&store.Host{Name: "scheduled", IP: "127.0.0.1", Port: 1, User: "ops", Password: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := app.NewAuditPlanTemplate(true)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := app.SaveAuditPlan(sdk.AuditPlanDocument{}, strings.Replace(text, "enabled: true", "enabled: false", 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	version, err := app.PublishAuditPlan(*draft)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := store.FormatSecurityAuditTargetRef(store.SecurityAuditTargetRef{Scope: "hosts", HostIDs: []int64{id}, ReleaseID: version.ID})
	if err != nil {
		t.Fatal(err)
	}
	bodies := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		bodies <- string(payload)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	channel, err := app.CreateNotificationChannel(NotificationChannelInput{Name: "fixture", Kind: "custom", Enabled: true, URL: srv.URL + "/local"})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := app.CreateScheduledTask(ScheduledTaskInput{Name: "read only", Enabled: true, CronExpr: "0 2 * * *", TargetType: store.TargetTypeSecurityAudit, TargetRef: raw, MisfirePolicy: store.MisfirePolicySkip, NotifyPolicy: store.NotifyPolicyAlways, ChannelIDs: []int64{channel}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveAuditPlan(*draft, text, nil); err != nil {
		t.Fatal(err)
	}
	task, err := db.GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	service := &projectAutomationService{app: app, notifyClient: srv.Client(), ctx: t.Context(), store: db, activeScheduledTasks: make(map[int64]bool)}
	run := func() {
		t.Helper()
		if _, err := service.submitScheduledSecurityAudit(*task, time.Now()); err != nil {
			t.Fatal(err)
		}
		service.wg.Wait()
	}
	run()
	if len(bodies) != 1 {
		t.Fatal("missing notification")
	}
	first := <-bodies
	if !strings.Contains(first, `"release_id"`) {
		t.Fatal("missing release marker")
	}
	completed, err := db.GetScheduledTask(taskID)
	if err != nil || completed.LastStatus != "success" || !strings.Contains(completed.LastError, "无适用") {
		t.Fatal("no applicable checks misclassified", err)
	}
	reports, err := db.ListSecurityAuditReports(5, 0)
	if err != nil || len(reports) != 1 || reports[0].ReleaseID != version.ID || reports[0].ScheduledTaskID != taskID || !reports[0].ScoreUnavailable || reports[0].UnreachableHosts != 0 {
		t.Fatal("wrong schedule report", err)
	}
	manual, err := app.RunSecurityAuditRelease("hosts", nil, []int64{id}, version.ID)
	if err != nil || manual.ReleaseDigest != version.Digest || manual.Hosts[0].ApplicableChecks != 0 {
		t.Fatal("manual mismatch", err)
	}
	if _, err := app.RunSecurityAuditRelease("all", nil, nil, 0); err == nil {
		t.Fatal("missing release allowed")
	}
	service.runSecurityAudit = func(_ context.Context, _ []int64, opts sdk.SecurityAuditOptions, _ func(securityaudit.Progress)) (*securityaudit.Report, error) {
		return nil, errors.New("secret-token")
	}
	run()
	if len(bodies) != 1 {
		t.Fatal("missing failure notification")
	}
	failure := <-bodies
	if strings.Contains(failure, "secret-token") || !strings.Contains(failure, "版本") {
		t.Fatal("failure notification was not sanitized")
	}
	service.runSecurityAudit = func(context.Context, []int64, sdk.SecurityAuditOptions, func(securityaudit.Progress)) (*securityaudit.Report, error) {
		return &securityaudit.Report{ReleaseID: version.ID, Status: securityaudit.ReportStatusCompleted, HighCount: 1, TotalHosts: 1, ScannedHosts: 1, ScoredHosts: 1, TopRisks: []string{"private-risk"}, TargetSummary: "private-group"}, nil
	}
	last, err := db.GetScheduledTask(taskID)
	if err != nil || last.LastStatus != "failed" || strings.Contains(last.LastError, "secret-token") || !strings.Contains(last.LastError, "版本") {
		t.Fatal("unsafe scheduler error", err)
	}
	run()
	if len(bodies) != 1 {
		t.Fatal("missing risk notification")
	}
	if body := <-bodies; strings.Contains(body, "private-") || !strings.Contains(body, `"high_count":1`) {
		t.Fatal("release risk notification was not aggregated")
	}
}
