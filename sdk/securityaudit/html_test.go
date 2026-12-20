package securityaudit

import (
	"strings"
	"testing"
	"time"
)

func renderHTMLReportForTest(t *testing.T, rep Report) string {
	t.Helper()
	raw, err := RenderHTMLReport(rep)
	if err != nil {
		t.Fatalf("RenderHTMLReport failed: %v", err)
	}
	return string(raw)
}

func TestRenderHTMLReportUnavailableScoreShowsDashAndCoverage(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	rep := Report{
		ID:               77,
		TriggerSource:    "schedule",
		TargetSummary:    "prod-web",
		StartedAt:        now,
		EndedAt:          now.Add(1200 * time.Millisecond),
		DurationMS:       1200,
		Status:           ReportStatusPartial,
		TotalHosts:       2,
		ScannedHosts:     2,
		AverageScore:     100,
		ScoreUnavailable: true,
		ScoredHosts:      0,
		HighCount:        1,
		MediumCount:      1,
		TopRisks: []string{
			"[web-01][高危] SSH 根登录: 允许 root 登录",
			"[web-01][中危] 待更新检查: 权限不足，无法读取更新缓存",
		},
		Hosts: []HostReport{
			{
				HostID:           1,
				Name:             "web-01",
				IP:               "10.0.0.1",
				Port:             22,
				User:             "ops",
				Status:           HostStatusScanned,
				ScoreUnavailable: true,
				CompletedChecks:  1,
				ApplicableChecks: 2,
				Score:            100,
				Grade:            GradeExcellent,
				HighCount:        1,
				PassCount:        1,
				Findings: []Finding{
					{
						Status:              CheckChecked,
						ID:                  FindingSSHConfig,
						Category:            CategorySSH,
						Severity:            SeverityHigh,
						Title:               "SSH 根登录",
						Summary:             "允许 root 登录",
						Evidence:            "PermitRootLogin yes",
						Recommendation:      "禁止 root 直接登录",
						RemediationTemplate: TemplateHardenSSH,
					},
					{
						Status:         CheckIncomplete,
						ID:             FindingPendingUpdates,
						Category:       CategorySystem,
						Severity:       SeverityInfo,
						Title:          "待更新检查",
						Summary:        "权限不足，无法读取更新缓存",
						Recommendation: "检查权限后重试",
					},
				},
			},
			{
				HostID:           2,
				Name:             "web-02",
				IP:               "10.0.0.2",
				Port:             22,
				User:             "ops",
				Status:           HostStatusScanned,
				ScoreUnavailable: true,
				CompletedChecks:  0,
				ApplicableChecks: 1,
				Score:            0,
				Grade:            GradeCritical,
				Findings: []Finding{
					{
						Status:   CheckDisabled,
						ID:       FindingSSHBruteforce,
						Category: CategorySSH,
						Severity: SeverityInfo,
						Title:    "登录异常",
						Summary:  "已按策略禁用",
					},
				},
			},
		},
	}

	html := renderHTMLReportForTest(t, rep)

	if !strings.Contains(html, `<div class="score-num">—</div>`) {
		t.Fatalf("expected report score to render as dash, got html containing: %s", html[:min(len(html), 600)])
	}
	if strings.Contains(html, "100") || strings.Contains(html, "优秀") || strings.Contains(html, "0 分") {
		t.Fatalf("unavailable score must not display stale 0/100/excellent score")
	}
	if !strings.Contains(html, "暂无正式评分") || !strings.Contains(html, "未评分") {
		t.Fatalf("expected unavailable score labels in report")
	}
	for _, want := range []string{
		"参与评分主机 / 总主机",
		"0 / 2",
		"检查覆盖（完成 / 应检）",
		"1 / 3",
		"检查覆盖：1 / 2",
		"检查覆盖：0 / 1",
		"未完成检查",
		"已禁用检查",
		"已判定",
		"已禁用",
		"SSH 根登录",
		"允许 root 登录",
		"PermitRootLogin yes",
		"待更新检查",
		"权限不足，无法读取更新缓存",
		"登录异常",
		"支持防锁死加固模板: harden_ssh",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected HTML report to contain %q", want)
		}
	}
	// 不可评分时仍须保留已知风险和顶部风险摘要。
	if !strings.Contains(html, "高危风险") || !strings.Contains(html, "重点风险摘要") {
		t.Fatalf("known risks must remain visible when score is unavailable")
	}
}

func TestRenderHTMLReportAllDisabledShowsNoApplicableChecks(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	rep := Report{
		ID:               78,
		TriggerSource:    "manual",
		TargetSummary:    "disabled-host",
		StartedAt:        now,
		EndedAt:          now.Add(time.Second),
		DurationMS:       1000,
		Status:           ReportStatusCompleted,
		TotalHosts:       1,
		ScannedHosts:     1,
		AverageScore:     100,
		ScoreUnavailable: true,
		ScoredHosts:      0,
		Hosts: []HostReport{
			{
				HostID:           1,
				IP:               "10.0.0.3",
				Port:             22,
				User:             "ops",
				Status:           HostStatusScanned,
				ScoreUnavailable: true,
				CompletedChecks:  0,
				ApplicableChecks: 0,
				Score:            100,
				Grade:            GradeExcellent,
				Findings: []Finding{
					{Status: CheckDisabled, ID: FindingSSHConfig, Severity: SeverityInfo, Title: "SSH 配置", Summary: "已禁用"},
					{Status: CheckDisabled, ID: FindingPendingUpdates, Severity: SeverityInfo, Title: "待更新", Summary: "已禁用"},
				},
			},
		},
	}

	html := renderHTMLReportForTest(t, rep)
	if !strings.Contains(html, "检查覆盖：0 / 0（无适用项）") {
		t.Fatalf("expected all-disabled host to show no applicable checks")
	}
	if !strings.Contains(html, "已禁用检查：2 项") || !strings.Contains(html, "检查覆盖（完成 / 应检）") {
		t.Fatalf("expected disabled count and coverage summary")
	}
	if strings.Contains(html, "100 分") || strings.Contains(html, `<div class="score-num">100</div>`) || strings.Contains(html, "优秀") {
		t.Fatalf("all-disabled host must not show score or grade")
	}
}

func TestRenderHTMLReportKeepsGenuineZeroScore(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	rep := Report{
		ID:               79,
		TriggerSource:    "manual",
		TargetSummary:    "risky-host",
		StartedAt:        now,
		EndedAt:          now.Add(time.Second),
		DurationMS:       1000,
		Status:           ReportStatusCompleted,
		TotalHosts:       1,
		ScannedHosts:     1,
		AverageScore:     0,
		ScoreUnavailable: false,
		ScoredHosts:      1,
		HighCount:        1,
		Hosts: []HostReport{
			{
				HostID:           1,
				Name:             "risky",
				IP:               "10.0.0.4",
				Port:             22,
				User:             "ops",
				Status:           HostStatusScanned,
				ScoreUnavailable: false,
				CompletedChecks:  1,
				ApplicableChecks: 1,
				Score:            0,
				Grade:            GradeCritical,
				HighCount:        1,
				Findings: []Finding{
					{Status: CheckChecked, ID: FindingSSHConfig, Severity: SeverityHigh, Title: "SSH 配置", Summary: "允许口令登录"},
				},
			},
		},
	}

	html := renderHTMLReportForTest(t, rep)
	if !strings.Contains(html, `<div class="score-num">0</div>`) {
		t.Fatalf("expected genuine zero average score to render as 0")
	}
	if !strings.Contains(html, "0 分") || !strings.Contains(html, ">高危</span>") {
		t.Fatalf("expected genuine zero host score and critical grade")
	}
	if !strings.Contains(html, "参与评分主机 / 总主机") || !strings.Contains(html, "1 / 1") {
		t.Fatalf("expected scored host count to render")
	}
	if strings.Contains(html, "暂无正式评分") || strings.Contains(html, "未评分") {
		t.Fatalf("genuine zero score must not be treated as unavailable")
	}
}

func TestRenderHTMLReportPreservesLegacyReport(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	rep := Report{
		ID:            80,
		TriggerSource: "manual",
		TargetSummary: "legacy",
		StartedAt:     now,
		EndedAt:       now.Add(time.Second),
		DurationMS:    1000,
		Status:        ReportStatusCompleted,
		TotalHosts:    1,
		ScannedHosts:  1,
		AverageScore:  80,
		HighCount:     1,
		Hosts: []HostReport{
			{
				HostID: 1,
				Name:   "legacy-host",
				IP:     "10.0.0.5",
				Port:   22,
				User:   "ops",
				Status: HostStatusScanned,
				Score:  80,
				Grade:  GradeGood,
				Findings: []Finding{
					{ID: FindingSSHConfig, Severity: SeverityHigh, Title: "SSH 配置", Summary: "允许 root 登录"},
				},
			},
		},
	}

	html := renderHTMLReportForTest(t, rep)
	if !strings.Contains(html, `<div class="score-num">80</div>`) || !strings.Contains(html, "80 分") || !strings.Contains(html, "良好") {
		t.Fatalf("legacy report must keep average score, host score and grade")
	}
	for _, notWant := range []string{
		"暂无正式评分",
		"未评分",
		"参与评分主机",
		"检查覆盖",
		"未完成",
		"已禁用",
		"已判定",
	} {
		if strings.Contains(html, notWant) {
			t.Fatalf("legacy report must not render new coverage/status field %q", notWant)
		}
	}
}

func TestRenderHTMLReportPartialScoringAndFindingStatuses(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	rep := Report{
		ID:               81,
		TriggerSource:    "manual",
		TargetSummary:    "mixed",
		StartedAt:        now,
		EndedAt:          now.Add(2 * time.Second),
		DurationMS:       2000,
		Status:           ReportStatusPartial,
		TotalHosts:       2,
		ScannedHosts:     2,
		AverageScore:     90,
		ScoreUnavailable: false,
		ScoredHosts:      1,
		HighCount:        1,
		Hosts: []HostReport{
			{
				HostID:           1,
				Name:             "scored",
				IP:               "10.0.0.6",
				Port:             22,
				User:             "ops",
				Status:           HostStatusScanned,
				ScoreUnavailable: false,
				CompletedChecks:  4,
				ApplicableChecks: 4,
				Score:            90,
				Grade:            GradeExcellent,
				Findings: []Finding{
					{Status: CheckChecked, ID: FindingSSHConfig, Severity: SeverityMedium, Title: "SSH 配置", Summary: "使用默认端口"},
					{Status: CheckChecked, ID: FindingSystemHealth, Severity: SeverityPass, Title: "系统健康", Summary: "正常"},
				},
			},
			{
				HostID:           2,
				Name:             "incomplete",
				IP:               "10.0.0.7",
				Port:             22,
				User:             "ops",
				Status:           HostStatusScanned,
				ScoreUnavailable: true,
				CompletedChecks:  3,
				ApplicableChecks: 4,
				Score:            100,
				Grade:            GradeExcellent,
				Findings: []Finding{
					{Status: CheckIncomplete, ID: FindingPendingUpdates, Severity: SeverityInfo, Title: "待更新", Summary: "更新缓存无法解析"},
				},
			},
		},
	}

	html := renderHTMLReportForTest(t, rep)
	if !strings.Contains(html, `<div class="score-num">90</div>`) || !strings.Contains(html, "90 分") {
		t.Fatalf("partially scored report should show average of scored hosts and scored host score")
	}
	if !strings.Contains(html, "参与评分主机 / 总主机") || !strings.Contains(html, "1 / 2") {
		t.Fatalf("expected scored hosts count 1 / 2")
	}
	if !strings.Contains(html, "检查覆盖（完成 / 应检）") || !strings.Contains(html, "7 / 8") {
		t.Fatalf("expected aggregate coverage 7 / 8")
	}
	if !strings.Contains(html, "检查覆盖：4 / 4") || !strings.Contains(html, "检查覆盖：3 / 4") {
		t.Fatalf("expected per-host coverage counts")
	}
	if !strings.Contains(html, "未完成检查：1 项") || !strings.Contains(html, ">未完成</span>") {
		t.Fatalf("expected incomplete coverage notice and badge")
	}
	if strings.Contains(html, "100 分") || strings.Contains(html, "100</div>") {
		t.Fatalf("incomplete host must not display stale score")
	}
}

func TestRenderHTMLReportEscapesNewFieldsAndStaysOffline(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	rep := Report{
		ID:               82,
		TriggerSource:    "manual",
		TargetSummary:    `<script>alert("target")</script>`,
		StartedAt:        now,
		EndedAt:          now.Add(time.Second),
		DurationMS:       1000,
		Status:           ReportStatusPartial,
		TotalHosts:       1,
		ScannedHosts:     1,
		AverageScore:     0,
		ScoreUnavailable: true,
		ScoredHosts:      0,
		TopRisks:         []string{`<img src=x onerror=alert(1)>`},
		Hosts: []HostReport{
			{
				HostID:           1,
				Name:             `<b>host</b>`,
				IP:               "10.0.0.8",
				Port:             22,
				User:             `<i>ops</i>`,
				Status:           HostStatusScanned,
				ScoreUnavailable: true,
				CompletedChecks:  0,
				ApplicableChecks: 1,
				Score:            100,
				Grade:            GradeExcellent,
				Findings: []Finding{
					{
						Status:         `<script>alert("status")</script>`,
						ID:             FindingSSHConfig,
						Severity:       SeverityHigh,
						Title:          `<svg onload=alert(1)>`,
						Summary:        `<script>bad()</script>`,
						Evidence:       `<iframe src=//evil.example>`,
						Recommendation: `<a href="https://evil.example">click</a>`,
					},
				},
			},
		},
	}

	html := renderHTMLReportForTest(t, rep)
	for _, raw := range []string{
		`<script>alert("target")</script>`,
		`<script>alert("status")</script>`,
		`<script>bad()</script>`,
		`<svg onload=alert(1)>`,
		`<iframe src=//evil.example>`,
		`<img src=x onerror=alert(1)>`,
		`<a href="https://evil.example">click</a>`,
	} {
		if strings.Contains(html, raw) {
			t.Fatalf("expected untrusted content %q to be escaped", raw)
		}
	}
	if !strings.Contains(html, "&lt;script&gt;bad()&lt;/script&gt;") {
		t.Fatalf("expected escaped script tag from finding summary")
	}
	// 离线自包含：不得引入外部脚本、样式、字体或链接。
	for _, forbidden := range []string{"<script", "<link", "<iframe", "@import", `href="http`, `src="http`, "url(http"} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("offline report must not contain %q", forbidden)
		}
	}
	if !strings.Contains(html, `<meta charset="UTF-8" />`) || !strings.Contains(html, "<style>") {
		t.Fatalf("expected self-contained HTML shell with inline styles")
	}
}
