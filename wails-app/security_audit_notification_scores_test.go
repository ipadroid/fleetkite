package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func assertNotificationContains(t *testing.T, label, text string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing %q in:\n%s", label, want, text)
		}
	}
}

func assertNotificationExcludes(t *testing.T, label, text string, unwanted []string) {
	t.Helper()
	for _, item := range unwanted {
		if strings.Contains(text, item) {
			t.Fatalf("%s unexpectedly contains %q in:\n%s", label, item, text)
		}
	}
}

func TestSecurityAuditNotificationScoreAvailability(t *testing.T) {
	ev := NotificationEvent{
		Event:       "security_audit_completed",
		TaskID:      11,
		TaskName:    "Nightly Audit",
		TargetType:  store.TargetTypeSecurityAudit,
		TargetName:  "全部主机",
		ExecutionID: 21,
		Status:      "failed",
		StartedAt:   "2026-12-20T02:00:00+08:00",
		EndedAt:     "2026-12-20T02:00:01+08:00",
	}

	t.Run("unavailable score keeps known risks", func(t *testing.T) {
		s := ev
		s.SecuritySummary = &SecurityNotificationSummary{
			ScoreUnavailable: true,
			ScoredHosts:      0,
			AverageScore:     0,
			TotalHosts:       3,
			ScannedHosts:     2,
			UnreachableHosts: 1,
			HighCount:        1,
			MediumCount:      2,
			LowCount:         1,
		}
		text := formatNotificationText(s)
		assertNotificationContains(t, "text", text, []string{
			"未能评分", "参与评分 0/3 台", "已知风险统计", "高危=1", "中危=2", "不可达 1 台",
		})
		assertNotificationExcludes(t, "text", text, []string{"平均分", "平均健康分", "0/100"})

		_, md := formatNotificationMarkdown(s)
		assertNotificationContains(t, "markdown", md, []string{
			"未能评分", "参与评分 0/3 台", "已知风险", "高危 1", "中危 2",
		})
		assertNotificationExcludes(t, "markdown", md, []string{"平均分", "0/100"})
	})

	t.Run("unavailable score still reports observed scored hosts", func(t *testing.T) {
		s := ev
		s.SecuritySummary = &SecurityNotificationSummary{
			ScoreUnavailable: true,
			ScoredHosts:      1,
			AverageScore:     0,
			TotalHosts:       3,
			ScannedHosts:     3,
		}
		text := formatNotificationText(s)
		assertNotificationContains(t, "text", text, []string{"未能评分", "参与评分 1/3 台"})
		assertNotificationExcludes(t, "text", text, []string{"平均分", "0/100"})
	})

	t.Run("genuine zero score is preserved", func(t *testing.T) {
		s := ev
		s.Status = "risk"
		s.SecuritySummary = &SecurityNotificationSummary{
			ScoreUnavailable: false,
			ScoredHosts:      2,
			AverageScore:     0,
			TotalHosts:       2,
			ScannedHosts:     2,
			HighCount:        1,
			MediumCount:      1,
		}
		text := formatNotificationText(s)
		assertNotificationContains(t, "text", text, []string{
			"平均分 0/100", "参与评分 2/2 台", "高危=1", "中危=1",
		})
		assertNotificationExcludes(t, "text", text, []string{"未能评分"})

		_, md := formatNotificationMarkdown(s)
		assertNotificationContains(t, "markdown", md, []string{"平均分 0/100", "参与评分 2/2 台", "高危 1", "中危 1"})
		assertNotificationExcludes(t, "markdown", md, []string{"未能评分"})
	})

	t.Run("legacy summary without scored_hosts falls back to scanned hosts", func(t *testing.T) {
		s := ev
		s.Status = "success"
		s.SecuritySummary = &SecurityNotificationSummary{
			AverageScore: 82,
			TotalHosts:   2,
			ScannedHosts: 2,
		}
		text := formatNotificationText(s)
		assertNotificationContains(t, "text", text, []string{"平均分 82/100", "参与评分 2/2 台"})
		assertNotificationExcludes(t, "text", text, []string{"未能评分"})
	})

	t.Run("legacy zero score stays numeric", func(t *testing.T) {
		s := ev
		s.SecuritySummary = &SecurityNotificationSummary{
			AverageScore: 0,
			TotalHosts:   1,
			ScannedHosts: 1,
		}
		text := formatNotificationText(s)
		assertNotificationContains(t, "text", text, []string{"平均分 0/100", "参与评分 1/1 台"})
		assertNotificationExcludes(t, "text", text, []string{"未能评分"})
	})
}

func TestSecurityAuditIMPayloadsShowScoreAvailability(t *testing.T) {
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	ev := NotificationEvent{
		Event:       "security_audit_completed",
		TaskID:      7,
		TaskName:    "Prod Audit",
		TargetType:  store.TargetTypeSecurityAudit,
		TargetName:  "全部主机",
		ExecutionID: 9,
		Status:      "failed",
		StartedAt:   now.Format(time.RFC3339),
		EndedAt:     now.Add(time.Second).Format(time.RFC3339),
		Failed:      1,
		Unreachable: 1,
		SecuritySummary: &SecurityNotificationSummary{
			ScoreUnavailable: true,
			ScoredHosts:      0,
			AverageScore:     0,
			TotalHosts:       3,
			ScannedHosts:     2,
			UnreachableHosts: 1,
			HighCount:        1,
			MediumCount:      2,
			LowCount:         1,
		},
	}

	channels := []store.NotificationChannel{
		{Kind: "feishu", Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/feishu"}},
		{Kind: "dingtalk", Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/dingtalk"}},
		{Kind: "wecom", Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/wecom"}},
		{Kind: "telegram", Config: store.NotificationChannelConfig{BaseURL: "https://api.telegram.example.test", BotToken: "123:token", ChatID: "-1001"}},
		{Kind: "slack", Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/slack"}},
		{Kind: "discord", Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/discord"}},
		{Kind: "custom", Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/custom"}},
	}
	for _, ch := range channels {
		_, _, body, err := buildChannelRequestPayload(ch, ev, now)
		if err != nil {
			t.Fatalf("build %s payload failed: %v", ch.Kind, err)
		}
		if ch.Kind == "custom" {
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("decode custom payload: %v", err)
			}
			summary, ok := payload["security_summary"].(map[string]any)
			if !ok {
				t.Fatalf("custom payload missing security_summary: %s", string(body))
			}
			if summary["score_unavailable"] != true || summary["scored_hosts"] != float64(0) ||
				summary["average_score"] != float64(0) || summary["high_count"] != float64(1) ||
				summary["medium_count"] != float64(2) {
				t.Fatalf("unexpected custom security_summary: %+v", summary)
			}
			continue
		}
		text := string(body)
		assertNotificationContains(t, ch.Kind, text, []string{"未能评分", "参与评分 0/3 台", "高危", "中危"})
		assertNotificationExcludes(t, ch.Kind, text, []string{"平均分", "0/100"})
	}

	// 真正 0 分在 IM 载荷中仍显示为 0/100 且不标记为未能评分。
	zero := ev
	zero.Status = "risk"
	zero.SecuritySummary = &SecurityNotificationSummary{
		ScoreUnavailable: false,
		ScoredHosts:      1,
		AverageScore:     0,
		TotalHosts:       1,
		ScannedHosts:     1,
		HighCount:        1,
	}
	_, _, body, err := buildChannelRequestPayload(store.NotificationChannel{
		Kind:   "feishu",
		Config: store.NotificationChannelConfig{URL: "https://hooks.example.test/feishu-zero"},
	}, zero, now)
	if err != nil {
		t.Fatalf("build feishu zero payload failed: %v", err)
	}
	text := string(body)
	assertNotificationContains(t, "feishu-zero", text, []string{"平均分 0/100", "参与评分 1/1 台"})
	assertNotificationExcludes(t, "feishu-zero", text, []string{"未能评分"})
}

func TestScheduledSecurityAuditFinalizeScoreStates(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()
	db := app.sdk.Store()

	if _, err := db.CreateHost(&store.Host{Name: "sched-node", IP: "10.10.0.6", Port: 22, User: "ops", KeyPath: "/tmp/k"}); err != nil {
		t.Fatal(err)
	}
	taskID, err := app.CreateScheduledTask(ScheduledTaskInput{
		Name:          "Score State Audit",
		Enabled:       true,
		CronExpr:      "0 2 * * *",
		TargetType:    store.TargetTypeSecurityAudit,
		TargetRef:     `{"scope":"all"}`,
		MisfirePolicy: store.MisfirePolicySkip,
		NotifyPolicy:  store.NotifyPolicyNone,
		NotifyDesktop: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	svc := &projectAutomationService{app: app, store: db}
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)

	finalize := func(report *securityaudit.Report, runErr error) store.ScheduledTask {
		t.Helper()
		svc.finalizeScheduledSecurityAudit(*task, "安全体检 · 全部主机", report, runErr, now)
		updated, err := db.GetScheduledTask(taskID)
		if err != nil {
			t.Fatal(err)
		}
		return *updated
	}

	t.Run("unavailable score marks failed and preserves known risks", func(t *testing.T) {
		updated := finalize(&securityaudit.Report{
			Status:           securityaudit.ReportStatusPartial,
			TotalHosts:       3,
			ScannedHosts:     2,
			ScoreUnavailable: true,
			ScoredHosts:      0,
			AverageScore:     0,
			HighCount:        1,
			MediumCount:      2,
			TopRisks:         []string{"[node-a][高危] ssh_config"},
		}, nil)
		if updated.LastStatus != "failed" {
			t.Fatalf("expected failed status for unavailable score, got %q (%s)", updated.LastStatus, updated.LastError)
		}
		assertNotificationContains(t, "last_error", updated.LastError, []string{
			"未能评分", "参与评分 0/3 台", "已知风险: 高危 1", "中危 2", "已扫描 2/3 台",
		})
		assertNotificationExcludes(t, "last_error", updated.LastError, []string{"平均分", "0/100"})

		summary := securityAuditNotificationSummary(&securityaudit.Report{
			Status:           securityaudit.ReportStatusPartial,
			TotalHosts:       3,
			ScannedHosts:     2,
			ScoreUnavailable: true,
			ScoredHosts:      0,
			AverageScore:     0,
			HighCount:        1,
			MediumCount:      2,
		}, true, 0)
		assertNotificationContains(t, "desktop summary", summary, []string{
			"未能评分", "参与评分 0/3 台", "已知风险: 高危 1", "中危 2",
		})
		assertNotificationExcludes(t, "desktop summary", summary, []string{"平均分", "0/100"})
	})

	t.Run("failed report with unreachable hosts keeps confirmed risks", func(t *testing.T) {
		updated := finalize(&securityaudit.Report{
			Status:           securityaudit.ReportStatusPartial,
			TotalHosts:       2,
			ScannedHosts:     1,
			UnreachableHosts: 1,
			ScoreUnavailable: true,
			ScoredHosts:      0,
			HighCount:        1,
			MediumCount:      1,
		}, nil)
		if updated.LastStatus != "failed" {
			t.Fatalf("expected failed status, got %q", updated.LastStatus)
		}
		assertNotificationContains(t, "last_error", updated.LastError, []string{
			"未能评分", "参与评分 0/2 台", "已知风险: 高危 1", "中危 1", "不可达 1/2 台",
		})
	})

	t.Run("execution error still keeps report score and risk notes", func(t *testing.T) {
		longErr := errors.New(strings.Repeat("E", 600))
		updated := finalize(&securityaudit.Report{
			Status:           securityaudit.ReportStatusFailed,
			TotalHosts:       2,
			ScannedHosts:     1,
			ScoreUnavailable: true,
			ScoredHosts:      0,
			HighCount:        1,
			MediumCount:      2,
		}, longErr)
		if updated.LastStatus != "failed" {
			t.Fatalf("expected failed status, got %q", updated.LastStatus)
		}
		assertNotificationContains(t, "last_error", updated.LastError, []string{
			"未能评分", "参与评分 0/2 台", "已知风险: 高危 1", "中危 2",
		})
		if n := len([]rune(updated.LastError)); n > maxNotificationErrRunes {
			t.Fatalf("last_error exceeds max runes: %d", n)
		}
	})

	t.Run("genuine zero score and legacy report stay numeric", func(t *testing.T) {
		legacy := finalize(&securityaudit.Report{
			Status:       securityaudit.ReportStatusCompleted,
			TotalHosts:   1,
			ScannedHosts: 1,
			AverageScore: 0,
			HighCount:    1,
			MediumCount:  0,
		}, nil)
		if legacy.LastStatus != "risk" {
			t.Fatalf("expected risk status, got %q (%s)", legacy.LastStatus, legacy.LastError)
		}
		assertNotificationContains(t, "legacy last_error", legacy.LastError, []string{
			"发现 1 项高危风险", "平均分 0/100", "参与评分 1/1 台", "中危 0",
		})
		assertNotificationExcludes(t, "legacy last_error", legacy.LastError, []string{"未能评分"})

		current := finalize(&securityaudit.Report{
			Status:           securityaudit.ReportStatusCompleted,
			TotalHosts:       1,
			ScannedHosts:     1,
			ScoredHosts:      1,
			ScoreUnavailable: false,
			AverageScore:     0,
			HighCount:        0,
			MediumCount:      1,
		}, nil)
		if current.LastStatus != "success" {
			t.Fatalf("expected completed with median risk to remain success, got %q", current.LastStatus)
		}
	})
}

func TestSecurityAuditNotifyPolicyDoesNotExpandForMissingScore(t *testing.T) {
	incomplete := &securityaudit.Report{
		Status:           securityaudit.ReportStatusPartial,
		TotalHosts:       2,
		ScannedHosts:     2,
		ScoreUnavailable: true,
		ScoredHosts:      0,
		AverageScore:     0,
	}
	if shouldNotifySecurityAudit(store.NotifyPolicyNone, incomplete, nil) {
		t.Fatal("none policy must not notify")
	}
	if shouldNotifySecurityAudit(store.NotifyPolicyOnFailure, incomplete, nil) {
		t.Fatal("missing score alone must not expand on_failure notifications")
	}
	if shouldNotifySecurityAudit(store.NotifyPolicyOnChangeOrFailure, incomplete, nil) {
		t.Fatal("missing score alone must not expand on_change_or_failure notifications")
	}
	if !shouldNotifySecurityAudit(store.NotifyPolicyAlways, incomplete, nil) {
		t.Fatal("always policy must still notify")
	}

	mediumOnly := *incomplete
	mediumOnly.MediumCount = 1
	if shouldNotifySecurityAudit(store.NotifyPolicyOnFailure, &mediumOnly, nil) {
		t.Fatal("medium-only report must not trigger on_failure")
	}
	if !shouldNotifySecurityAudit(store.NotifyPolicyOnChangeOrFailure, &mediumOnly, nil) {
		t.Fatal("medium-only report must still trigger on_change_or_failure")
	}

	highRisk := *incomplete
	highRisk.HighCount = 1
	if !shouldNotifySecurityAudit(store.NotifyPolicyOnFailure, &highRisk, nil) {
		t.Fatal("confirmed high risk must still trigger on_failure")
	}
	unreachable := *incomplete
	unreachable.UnreachableHosts = 1
	if !shouldNotifySecurityAudit(store.NotifyPolicyOnFailure, &unreachable, nil) {
		t.Fatal("unreachable host must still trigger on_failure")
	}
	if !shouldNotifySecurityAudit(store.NotifyPolicyOnFailure, nil, errors.New("boom")) {
		t.Fatal("execution error must still trigger on_failure")
	}
}
