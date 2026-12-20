package securityaudit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAuditPlanReportJSONRoundTrip(t *testing.T) {
	if SourceTypeAuditPlan != "audit_plan" {
		t.Fatalf("unexpected audit plan source type: %q", SourceTypeAuditPlan)
	}
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	orig := Report{
		ID:                301,
		TriggerSource:     "manual",
		SourceType:        SourceTypeAuditPlan,
		PlaybookID:        42,
		PlaybookName:      "生产 Web 只读体检",
		AuditProtocol:     1,
		PlanSHA256:        "plan-digest-raw-value",
		PluginDigests:     map[string]string{"fleetkite/service-status": "digest-service-status", "fleetkite/system-health": "digest-system-health"},
		ScheduledTaskID:   7,
		ScheduledTaskName: "每周体检",
		TargetSummary:     "prod-web",
		StartedAt:         now,
		EndedAt:           now.Add(time.Second),
		DurationMS:        1000,
		Status:            ReportStatusCompleted,
		TotalHosts:        1,
		ScannedHosts:      1,
		AverageScore:      100,
		Hosts: []HostReport{
			{
				HostID: 1,
				Name:   "web-01",
				IP:     "10.0.0.1",
				Port:   22,
				User:   "ops",
				Status: HostStatusScanned,
				Score:  100,
				Grade:  GradeExcellent,
			},
		},
	}

	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("json.Unmarshal payload failed: %v", err)
	}
	if payload["source_type"] != SourceTypeAuditPlan {
		t.Fatalf("source_type = %v, want %q", payload["source_type"], SourceTypeAuditPlan)
	}
	if payload["audit_protocol"] != float64(1) {
		t.Fatalf("audit_protocol = %v, want 1", payload["audit_protocol"])
	}
	if payload["plan_sha256"] != orig.PlanSHA256 {
		t.Fatalf("plan_sha256 = %v, want %q", payload["plan_sha256"], orig.PlanSHA256)
	}
	if payload["playbook_id"] != float64(42) || payload["playbook_name"] != orig.PlaybookName {
		t.Fatalf("plan ID/name must continue using playbook fields: %v / %v", payload["playbook_id"], payload["playbook_name"])
	}
	digests, ok := payload["plugin_digests"].(map[string]any)
	if !ok || len(digests) != len(orig.PluginDigests) {
		t.Fatalf("plugin_digests = %#v, want %d entries", payload["plugin_digests"], len(orig.PluginDigests))
	}
	for id, want := range orig.PluginDigests {
		if digests[id] != want {
			t.Fatalf("plugin_digests[%q] = %v, want %q", id, digests[id], want)
		}
	}

	var got Report
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal report failed: %v", err)
	}
	if !reflect.DeepEqual(got, orig) {
		t.Fatalf("report JSON round-trip mismatch: got=%#v want=%#v", got, orig)
	}
}

func TestLegacyReportsRemainCompatible(t *testing.T) {
	legacyPlaybookJSON := `{
  "id": 401,
  "trigger_source": "manual",
  "source_type": "playbook",
  "playbook_id": 9,
  "playbook_name": "旧巡检剧本",
  "target_summary": "legacy-playbook",
  "started_at": "2026-12-20T10:00:00Z",
  "ended_at": "2026-12-20T10:00:01Z",
  "duration_ms": 1000,
  "status": "completed",
  "total_hosts": 1,
  "scanned_hosts": 1,
  "average_score": 80,
  "hosts": [{
    "host_id": 1,
    "name": "legacy-host",
    "ip": "10.0.0.5",
    "port": 22,
    "user": "ops",
    "status": "scanned",
    "score": 80,
    "grade": "good",
    "findings": [{
      "id": "ssh_config",
      "category": "ssh",
      "severity": "high",
      "title_key": "ssh",
      "title": "SSH 配置",
      "summary": "允许 root 登录",
      "evidence": "",
      "recommendation": ""
    }]
  }]
}`
	var playbook Report
	if err := json.Unmarshal([]byte(legacyPlaybookJSON), &playbook); err != nil {
		t.Fatalf("unmarshal legacy playbook report failed: %v", err)
	}
	if playbook.AuditProtocol != 0 || playbook.PlanSHA256 != "" || playbook.PluginDigests != nil {
		t.Fatalf("legacy playbook report must default new fields to empty: %+v", playbook)
	}
	raw, err := RenderHTMLReport(playbook)
	if err != nil {
		t.Fatalf("RenderHTMLReport failed: %v", err)
	}
	html := string(raw)
	for _, want := range []string{"内置 8 项基线", "80 分", "良好"} {
		if !strings.Contains(html, want) {
			t.Fatalf("legacy playbook HTML missing %q", want)
		}
	}
	for _, notWant := range []string{"自定义巡检剧本", "传统推断评分", "只读体检方案", "协议版本", "方案摘要", "锁定插件摘要", "方案 ID"} {
		if strings.Contains(html, notWant) {
			t.Fatalf("legacy playbook HTML must not render removed or audit-plan metadata %q", notWant)
		}
	}

	legacyBuiltinJSON := `{
  "id": 402,
  "trigger_source": "schedule",
  "source_type": "builtin",
  "target_summary": "legacy-builtin",
  "started_at": "2026-12-20T10:00:00Z",
  "ended_at": "2026-12-20T10:00:01Z",
  "duration_ms": 1000,
  "status": "completed",
  "total_hosts": 1,
  "scanned_hosts": 1,
  "average_score": 100,
  "hosts": []
}`
	var builtin Report
	if err := json.Unmarshal([]byte(legacyBuiltinJSON), &builtin); err != nil {
		t.Fatalf("unmarshal legacy builtin report failed: %v", err)
	}
	if builtin.SourceType != SourceTypeBuiltin || builtin.AuditProtocol != 0 || builtin.PlanSHA256 != "" || builtin.PluginDigests != nil {
		t.Fatalf("unexpected legacy builtin report fields: %+v", builtin)
	}
	raw, err = RenderHTMLReport(builtin)
	if err != nil {
		t.Fatalf("RenderHTMLReport failed: %v", err)
	}
	builtinHTML := string(raw)
	if !strings.Contains(builtinHTML, "内置 8 项基线") {
		t.Fatalf("legacy builtin HTML lost builtin label")
	}
	for _, notWant := range []string{"只读体检方案", "协议版本", "方案摘要", "锁定插件摘要", "方案 ID"} {
		if strings.Contains(builtinHTML, notWant) {
			t.Fatalf("legacy builtin HTML must not render audit-plan metadata %q", notWant)
		}
	}

	// Old reports without source_type still mean the builtin baseline.
	emptySource := Report{ID: 403, TriggerSource: "manual", TargetSummary: "legacy-default"}
	raw, err = RenderHTMLReport(emptySource)
	if err != nil {
		t.Fatalf("RenderHTMLReport failed: %v", err)
	}
	if !strings.Contains(string(raw), "内置 8 项基线") || strings.Contains(string(raw), "只读体检方案") {
		t.Fatalf("report without source_type must keep builtin presentation")
	}

	legacyRaw, err := json.Marshal(Report{ID: 404, TriggerSource: "manual", TargetSummary: "legacy"})
	if err != nil {
		t.Fatalf("marshal legacy report failed: %v", err)
	}
	for _, key := range []string{"audit_protocol", "plan_sha256", "plugin_digests"} {
		if strings.Contains(string(legacyRaw), `"`+key+`"`) {
			t.Fatalf("legacy report JSON must omit %q", key)
		}
	}
}

func TestAuditPlanReportHTMLMetadataSortedAndEscaped(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	rep := Report{
		ID:            501,
		TriggerSource: "manual",
		SourceType:    SourceTypeAuditPlan,
		PlaybookID:    77,
		PlaybookName:  "生产 <b>plan</b> 方案",
		AuditProtocol: 2,
		PlanSHA256:    "sha <iframe src=//evil.example/sha>",
		PluginDigests: map[string]string{
			"gamma/plugin":   "<img src=x onerror=alert(1)>",
			"alpha/<plugin>": "<script>alert(\"alpha\")</script>",
			"beta/plugin":    "<a href=\"https://evil.example\">click</a>",
		},
		TargetSummary: "prod-web",
		StartedAt:     now,
		EndedAt:       now.Add(time.Second),
		DurationMS:    1000,
		Status:        ReportStatusCompleted,
	}

	for i := 0; i < 25; i++ {
		raw, err := RenderHTMLReport(rep)
		if err != nil {
			t.Fatalf("RenderHTMLReport failed: %v", err)
		}
		html := string(raw)
		for _, want := range []string{
			"只读体检方案",
			"方案名称：生产 &lt;b&gt;plan&lt;/b&gt; 方案",
			"方案 ID：77",
			"协议版本：2",
			"方案摘要：sha &lt;iframe src=//evil.example/sha&gt;",
			"锁定插件摘要：",
			"alpha/&lt;plugin&gt;=&lt;script&gt;alert(",
			"beta/plugin=&lt;a href=",
			"gamma/plugin=&lt;img src=x onerror=alert(1)&gt;",
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("audit plan HTML missing %q", want)
			}
		}

		alpha := strings.Index(html, "alpha/&lt;plugin&gt;=")
		beta := strings.Index(html, "beta/plugin=")
		gamma := strings.Index(html, "gamma/plugin=")
		if alpha < 0 || beta < 0 || gamma < 0 || !(alpha < beta && beta < gamma) {
			t.Fatalf("plugin digests must be sorted by plugin ID: alpha=%d beta=%d gamma=%d", alpha, beta, gamma)
		}

		for _, rawValue := range []string{
			"<b>plan</b>",
			"<iframe src=//evil.example/sha>",
			"<script>alert(\"alpha\")</script>",
			"<img src=x onerror=alert(1)>",
			"<a href=\"https://evil.example\">click</a>",
			"alpha/<plugin>",
		} {
			if strings.Contains(html, rawValue) {
				t.Fatalf("audit plan HTML must escape untrusted value %q", rawValue)
			}
		}
		for _, forbidden := range []string{"<script", "<link", "<iframe", "@import", `href="http`, `src="http`, "url(http"} {
			if strings.Contains(html, forbidden) {
				t.Fatalf("offline audit plan report must not contain %q", forbidden)
			}
		}
	}
}
