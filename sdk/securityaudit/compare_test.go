package securityaudit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func comparisonReport(id int64) *Report {
	return &Report{
		ID:            id,
		TriggerSource: "manual",
		SourceType:    SourceTypeAuditPlan,
		PlaybookID:    42,
		AuditProtocol: 1,
		PlanSHA256:    "plan-sha-v1",
		PluginDigests: map[string]string{"fleetkite/system-health": "digest-a"},
		ReleaseID:     7,
		ReleaseDigest: "release-digest-v1",
		Hosts:         []HostReport{},
	}
}

func hostWithFindings(id int64, ip string, findings ...Finding) HostReport {
	return HostReport{
		HostID:       id,
		Name:         "host-" + ip,
		IP:           ip,
		Port:         22,
		User:         "ops",
		Status:       HostStatusScanned,
		ScoreVersion: "baseline-v1",
		Findings:     findings,
	}
}

func checkedFinding(id, severity string) Finding {
	return Finding{ID: id, CheckID: id, Status: CheckChecked, Severity: severity, Title: "title-" + id, Summary: "secret-summary-" + id, Evidence: "secret-evidence-" + id}
}

func statusFinding(id, status, severity string) Finding {
	return Finding{ID: id, CheckID: id, Status: status, Severity: severity, Title: "title-" + id, Summary: "secret-summary-" + id, Evidence: "secret-evidence-" + id}
}

func TestCompareAuditReportsStates(t *testing.T) {
	previous := comparisonReport(100)
	previous.Hosts = []HostReport{
		hostWithFindings(2, "10.0.0.2",
			checkedFinding("a_new", SeverityPass),
			checkedFinding("b_persistent", SeverityHigh),
			checkedFinding("c_resolved", SeverityMedium),
			checkedFinding("d_incomplete", SeverityHigh),
			checkedFinding("e_disabled", SeverityHigh),
			checkedFinding("f_removed", SeverityLow),
			checkedFinding("g_info", SeverityHigh),
		),
		hostWithFindings(1, "10.0.0.1",
			checkedFinding("ssh_config", SeverityHigh),
		),
	}
	current := comparisonReport(101)
	current.Hosts = []HostReport{
		hostWithFindings(1, "10.0.0.1",
			checkedFinding("ssh_config", SeverityMedium),
		),
		hostWithFindings(2, "10.0.0.2",
			checkedFinding("a_new", SeverityHigh),
			checkedFinding("b_persistent", SeverityHigh),
			checkedFinding("c_resolved", SeverityPass),
			statusFinding("d_incomplete", CheckIncomplete, SeverityInfo),
			statusFinding("e_disabled", CheckDisabled, SeverityInfo),
			checkedFinding("g_info", SeverityInfo),
		),
	}

	got := CompareAuditReports(previous, current)
	if got == nil || got.PreviousID != 100 {
		t.Fatalf("unexpected comparison: %+v", got)
	}
	want := []AuditChange{
		{HostID: 1, ID: "ssh_config", State: AuditChangePersistent},
		{HostID: 2, ID: "a_new", State: AuditChangeNew},
		{HostID: 2, ID: "b_persistent", State: AuditChangePersistent},
		{HostID: 2, ID: "c_resolved", State: AuditChangeResolved},
		{HostID: 2, ID: "d_incomplete", State: AuditChangeIncomplete},
		{HostID: 2, ID: "e_disabled", State: AuditChangeDisabled},
		{HostID: 2, ID: "f_removed", State: AuditChangeChanged},
		{HostID: 2, ID: "g_info", State: AuditChangePersistent},
	}
	if !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("changes = %#v, want %#v", got.Changes, want)
	}
	if current.Comparison != got {
		t.Fatalf("current.Comparison was not populated")
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"secret-summary", "secret-evidence", "Evidence", "Summary"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("comparison JSON leaked %q: %s", leaked, raw)
		}
	}
}

func TestCompareAuditReportsFirstScanAndLegacy(t *testing.T) {
	current := comparisonReport(11)
	current.Hosts = []HostReport{hostWithFindings(1, "10.0.0.1", checkedFinding("ssh_config", SeverityHigh))}
	if got := CompareAuditReports(nil, current); got != nil {
		t.Fatalf("first scan comparison = %+v, want nil", got)
	}
	if current.Comparison != nil {
		t.Fatalf("first scan must not attach a comparison")
	}
	if got := CompareAuditReports(comparisonReport(10), nil); got != nil {
		t.Fatalf("nil current comparison = %+v, want nil", got)
	}

	for _, sourceType := range []string{"", SourceTypeBuiltin, SourceTypePlaybook} {
		previous := comparisonReport(10)
		previous.SourceType = sourceType
		if got := CompareAuditReports(previous, current); got != nil {
			t.Fatalf("source type %q comparison = %+v, want nil", sourceType, got)
		}
	}

	legacyPrevious := comparisonReport(10)
	legacyPrevious.ReleaseID = 0
	legacyPrevious.ReleaseDigest = ""
	if got := CompareAuditReports(legacyPrevious, current); got != nil {
		t.Fatalf("legacy report without release metadata comparison = %+v, want nil", got)
	}
	legacyCurrent := comparisonReport(11)
	legacyCurrent.ReleaseID = 0
	if got := CompareAuditReports(comparisonReport(10), legacyCurrent); got != nil {
		t.Fatalf("legacy current report comparison = %+v, want nil", got)
	}

	otherPlan := comparisonReport(11)
	otherPlan.PlaybookID = 99
	if got := CompareAuditReports(comparisonReport(10), otherPlan); got != nil {
		t.Fatalf("different plan comparison = %+v, want nil", got)
	}
}

func TestCompareAuditReportsUsesHostIDAndNotIP(t *testing.T) {
	previous := comparisonReport(20)
	previous.Hosts = []HostReport{
		hostWithFindings(1, "10.0.0.9", checkedFinding("ssh_config", SeverityHigh)),
	}
	current := comparisonReport(21)
	current.Hosts = []HostReport{
		hostWithFindings(2, "10.0.0.9", checkedFinding("ssh_config", SeverityPass)),
		hostWithFindings(3, "10.0.0.9", checkedFinding("ssh_config", SeverityHigh)),
	}
	got := CompareAuditReports(previous, current)
	if got == nil {
		t.Fatal("expected comparison")
	}
	want := []AuditChange{
		{HostID: 1, ID: "ssh_config", State: AuditChangeChanged},
		{HostID: 3, ID: "ssh_config", State: AuditChangeNew},
	}
	if !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("same-IP hosts must not be paired: got %#v want %#v", got.Changes, want)
	}
	for _, change := range got.Changes {
		if change.State == AuditChangeResolved {
			t.Fatalf("different host IDs must never resolve: %#v", got.Changes)
		}
	}
}

func TestCompareAuditReportsUnreachableAndRemovedHost(t *testing.T) {
	previous := comparisonReport(30)
	previous.Hosts = []HostReport{
		hostWithFindings(1, "10.0.0.1", checkedFinding("ssh_config", SeverityHigh)),
		hostWithFindings(2, "10.0.0.2", checkedFinding("ssh_config", SeverityHigh)),
	}
	current := comparisonReport(31)
	unreachable := HostReport{HostID: 1, IP: "10.0.0.1", Status: HostStatusUnreachable, ScoreUnavailable: true}
	current.Hosts = []HostReport{unreachable}

	got := CompareAuditReports(previous, current)
	want := []AuditChange{
		{HostID: 1, ID: "ssh_config", State: AuditChangeIncomplete},
		{HostID: 2, ID: "ssh_config", State: AuditChangeChanged},
	}
	if got == nil || !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("unreachable/removed changes = %#v, want %#v", got, want)
	}

	// An unreachable previous host contributes no trustworthy risk baseline.
	previous = comparisonReport(32)
	previous.Hosts = []HostReport{{HostID: 1, IP: "10.0.0.1", Status: HostStatusUnreachable}}
	current = comparisonReport(33)
	current.Hosts = []HostReport{hostWithFindings(1, "10.0.0.1", checkedFinding("ssh_config", SeverityHigh))}
	got = CompareAuditReports(previous, current)
	if got == nil || !reflect.DeepEqual(got.Changes, []AuditChange{{HostID: 1, ID: "ssh_config", State: AuditChangeNew}}) {
		t.Fatalf("new risk after unreachable previous = %#v", got)
	}
}

func TestCompareAuditReportsSnapshotMismatchMarksChanged(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Report)
	}{
		{"release digest", func(r *Report) { r.ReleaseDigest = "release-digest-v2" }},
		{"release id", func(r *Report) { r.ReleaseID = 8 }},
		{"plan sha", func(r *Report) { r.PlanSHA256 = "plan-sha-v2" }},
		{"protocol", func(r *Report) { r.AuditProtocol = 2 }},
		{"plugin digest", func(r *Report) { r.PluginDigests = map[string]string{"fleetkite/system-health": "digest-b"} }},
		{"plugin digest added", func(r *Report) { r.PluginDigests["extra/plugin"] = "digest-c" }},
		{"score version", func(r *Report) {
			for i := range r.Hosts {
				r.Hosts[i].ScoreVersion = "baseline-v2"
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			previous := comparisonReport(40)
			previous.Hosts = []HostReport{
				hostWithFindings(1, "10.0.0.1",
					checkedFinding("resolved_check", SeverityHigh),
					checkedFinding("persistent_check", SeverityHigh),
				),
			}
			current := comparisonReport(41)
			current.Hosts = []HostReport{
				hostWithFindings(1, "10.0.0.1",
					checkedFinding("resolved_check", SeverityPass),
					checkedFinding("persistent_check", SeverityHigh),
					checkedFinding("new_check", SeverityHigh),
				),
			}
			tc.mutate(current)
			got := CompareAuditReports(previous, current)
			if got == nil || len(got.Changes) != 3 {
				t.Fatalf("unexpected changes: %#v", got)
			}
			for _, change := range got.Changes {
				if change.State != AuditChangeChanged {
					t.Fatalf("%s mismatch change %+v cannot be %q", tc.name, change, change.State)
				}
			}
		})
	}
}

func TestCompareAuditReportsStableOrder(t *testing.T) {
	previous := comparisonReport(50)
	previous.Hosts = []HostReport{
		hostWithFindings(9, "10.0.0.9", checkedFinding("z", SeverityHigh), checkedFinding("a", SeverityHigh)),
		hostWithFindings(3, "10.0.0.3", checkedFinding("b", SeverityHigh)),
	}
	current := comparisonReport(51)
	current.Hosts = []HostReport{
		hostWithFindings(9, "10.0.0.9", checkedFinding("a", SeverityHigh), checkedFinding("z", SeverityHigh)),
		hostWithFindings(3, "10.0.0.3", checkedFinding("b", SeverityHigh)),
	}
	got := CompareAuditReports(previous, current)
	want := []AuditChange{
		{HostID: 3, ID: "b", State: AuditChangePersistent},
		{HostID: 9, ID: "a", State: AuditChangePersistent},
		{HostID: 9, ID: "z", State: AuditChangePersistent},
	}
	if got == nil || !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("order unstable: %#v", got)
	}
}

func TestAuditComparisonReportJSONAndHTML(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	rep := comparisonReport(601)
	rep.StartedAt = now
	rep.EndedAt = now.Add(time.Second)
	rep.DurationMS = 1000
	rep.Status = ReportStatusCompleted
	rep.TargetSummary = "prod"
	rep.TotalHosts = 1
	rep.ScannedHosts = 1
	rep.AverageScore = 90
	rep.Hosts = []HostReport{
		hostWithFindings(7, "10.0.0.7",
			checkedFinding(`<script>alert("id")</script>`, SeverityHigh),
			checkedFinding("resolved_check", SeverityPass),
		),
	}
	rep.Hosts[0].SecurityScore = nil
	rep.ReleaseDigest = "digest <img src=x onerror=alert(1)>"
	rep.Comparison = &AuditComparison{
		PreviousID: 600,
		Changes: []AuditChange{
			{HostID: 7, ID: `<script>alert("id")</script>`, State: "<svg onload=alert(1)>"},
			{HostID: 7, ID: "resolved_check", State: AuditChangeResolved},
			{HostID: 7, ID: "persistent_check", State: AuditChangePersistent},
			{HostID: 8, ID: "incomplete_check", State: AuditChangeIncomplete},
			{HostID: 8, ID: "disabled_check", State: AuditChangeDisabled},
			{HostID: 9, ID: "new_check", State: AuditChangeNew},
			{HostID: 9, ID: "changed_check", State: AuditChangeChanged},
		},
	}

	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["release_id"] != float64(7) || payload["release_digest"] != rep.ReleaseDigest {
		t.Fatalf("release metadata JSON missing: %s", raw)
	}
	cmp, ok := payload["comparison"].(map[string]any)
	if !ok || cmp["previous_id"] != float64(600) {
		t.Fatalf("comparison JSON missing: %s", raw)
	}

	html := renderHTMLReportForTest(t, *rep)
	for _, want := range []string{
		"发布版 ID：7",
		"发布版摘要：digest &lt;img src=x onerror=alert(1)&gt;",
		"与上次体检对比",
		"上次报告 ID：600",
		"新增", "持续", "已解决", "缺测", "停用", "口径变化",
		"data-state=\"resolved\"",
		"主机 #7",
		"7",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("comparison HTML missing %q", want)
		}
	}
	for _, escaped := range []string{"digest <img", "<script>alert(\"id\")</script>", "<svg onload=alert(1)>"} {
		if strings.Contains(html, escaped) {
			t.Fatalf("comparison HTML must escape %q", escaped)
		}
	}
	for _, forbidden := range []string{"<script", "<link", "<iframe", "@import", "href=\"http", "src=\"http", "url(http"} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("comparison HTML must stay offline, found %q", forbidden)
		}
	}

	legacy := Report{ID: 602, TriggerSource: "manual", SourceType: SourceTypePlaybook, TargetSummary: "legacy", StartedAt: now, EndedAt: now, Status: ReportStatusCompleted, Hosts: []HostReport{hostWithFindings(1, "10.0.0.1", checkedFinding("ssh_config", SeverityHigh))}}
	legacyJSON, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"release_id", "release_digest", "comparison"} {
		if strings.Contains(string(legacyJSON), "\""+key+"\"") {
			t.Fatalf("legacy report JSON must omit %q: %s", key, legacyJSON)
		}
	}
	legacyHTML := renderHTMLReportForTest(t, legacy)
	if !strings.Contains(legacyHTML, "传统推断评分") {
		t.Fatalf("legacy playbook HTML missing traditional inferred scoring notice")
	}
	if strings.Contains(legacyHTML, "与上次体检对比") || strings.Contains(legacyHTML, "发布版 ID") {
		t.Fatalf("legacy report HTML must not show new release/comparison metadata")
	}
}

func TestAuditComparisonRequiresExplicitCheckAndSameRules(t *testing.T) {
	prev, curr := comparisonReport(50), comparisonReport(51)
	prev.Hosts = []HostReport{hostWithFindings(1, "host", checkedFinding("a", SeverityHigh))}
	curr.Hosts = []HostReport{hostWithFindings(1, "host", statusFinding("a", "", SeverityPass))}
	if c := CompareAuditReports(prev, curr); len(c.Changes) != 1 || c.Changes[0].State != AuditChangeIncomplete {
		t.Fatalf("missing check status should not resolve a risk: %+v", c)
	}
	prev.Hosts[0].Findings[0].Severity = SeverityPass
	curr.Hosts[0].Findings[0].Status = CheckChecked
	curr.ReleaseDigest = "another snapshot"
	if c := CompareAuditReports(prev, curr); len(c.Changes) != 1 || c.Changes[0].State != AuditChangeChanged {
		t.Fatalf("snapshot change hidden by pass: %+v", c)
	}
}
