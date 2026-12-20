package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

func TestSecurityAuditReportsCRUD(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UTC().Truncate(time.Second)
	report := &securityaudit.Report{
		TriggerSource:     "schedule",
		ScheduledTaskID:   7,
		ScheduledTaskName: "每日基线扫描",
		TargetSummary:     "分组: prod (2 台)",
		StartedAt:         now,
		EndedAt:           now.Add(2 * time.Second),
		DurationMS:        2000,
		Status:            securityaudit.ReportStatusPartial,
		TotalHosts:        2,
		ScannedHosts:      1,
		UnreachableHosts:  1,
		AverageScore:      80,
		HighCount:         1,
		PassCount:         7,
		TopRisks:          []string{"[web-1][高危] SSH 服务安全配置: 允许 root 登录"},
		Hosts: []securityaudit.HostReport{
			{
				HostID:    1,
				Name:      "web-1",
				IP:        "10.0.0.1",
				Port:      22,
				User:      "ops",
				Status:    securityaudit.HostStatusScanned,
				Score:     80,
				Grade:     securityaudit.GradeGood,
				HighCount: 1,
				PassCount: 7,
				Findings: []securityaudit.Finding{
					{ID: securityaudit.FindingSSHConfig, Severity: securityaudit.SeverityHigh, Title: "SSH 服务安全配置", Summary: "允许 root 登录"},
				},
			},
			{
				HostID: 2,
				Name:   "web-2",
				IP:     "10.0.0.2",
				Port:   22,
				User:   "ops",
				Status: securityaudit.HostStatusUnreachable,
				Error:  "dial timeout",
				Grade:  securityaudit.GradeUnreachable,
			},
		},
	}

	id, err := s.CreateSecurityAuditReport(report)
	if err != nil {
		t.Fatalf("CreateSecurityAuditReport failed: %v", err)
	}
	if id <= 0 {
		t.Fatalf("expected positive report ID, got %d", id)
	}

	list, err := s.ListSecurityAuditReports(10, 0)
	if err != nil {
		t.Fatalf("ListSecurityAuditReports failed: %v", err)
	}
	if len(list) != 1 || list[0].ID != id || list[0].AverageScore != 80 || list[0].HighCount != 1 {
		t.Fatalf("unexpected summary list: %+v", list)
	}

	got, err := s.GetSecurityAuditReport(id)
	if err != nil {
		t.Fatalf("GetSecurityAuditReport failed: %v", err)
	}
	if got.ID != id || len(got.Hosts) != 2 || got.Hosts[0].Findings[0].Severity != securityaudit.SeverityHigh {
		t.Fatalf("unexpected decoded report: %+v", got)
	}

	if err := s.DeleteSecurityAuditReport(id); err != nil {
		t.Fatalf("DeleteSecurityAuditReport failed: %v", err)
	}
	if _, err := s.GetSecurityAuditReport(id); !errors.Is(err, ErrSecurityAuditReportNotFound) {
		t.Fatalf("expected ErrSecurityAuditReportNotFound after delete, got %v", err)
	}
}

func TestScheduledTaskSecurityAuditTargetAndResolve(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	gProd, err := s.CreateGroup(&Group{Name: "prod", Vars: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	gStage, err := s.CreateGroup(&Group{Name: "stage", Vars: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	h1, err := s.CreateHost(&Host{Name: "p1", IP: "10.0.1.1", Port: 22, User: "ops", KeyPath: "/tmp/k", GroupIDs: []int64{gProd}})
	if err != nil {
		t.Fatal(err)
	}
	h2, err := s.CreateHost(&Host{Name: "p2", IP: "10.0.1.2", Port: 22, User: "ops", KeyPath: "/tmp/k", GroupIDs: []int64{gProd, gStage}})
	if err != nil {
		t.Fatal(err)
	}
	h3, err := s.CreateHost(&Host{Name: "s1", IP: "10.0.2.1", Port: 22, User: "ops", KeyPath: "/tmp/k", GroupIDs: []int64{gStage}})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	// 1. all 范围定时任务
	allRef, _ := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll})
	allTaskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:          "All Hosts Audit",
		Enabled:       true,
		CronExpr:      "0 3 * * *",
		TargetType:    TargetTypeSecurityAudit,
		TargetRef:     allRef,
		MisfirePolicy: MisfirePolicySkip,
		NotifyPolicy:  NotifyPolicyOnFailure,
		NotifyDesktop: true,
	}, now)
	if err != nil {
		t.Fatalf("create all-scope security audit task failed: %v", err)
	}
	gotAll, err := s.GetScheduledTask(allTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotAll.TargetType != TargetTypeSecurityAudit {
		t.Fatalf("unexpected target type: %+v", gotAll)
	}

	// 2. groups 范围去重展开
	grpRef, _ := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeGroups, GroupIDs: []int64{gProd, gStage}})
	ids, summary, err := s.ResolveSecurityAuditHostIDs(SecurityAuditTargetRef{Scope: SecurityAuditScopeGroups, GroupIDs: []int64{gProd, gStage}})
	if err != nil {
		t.Fatalf("ResolveSecurityAuditHostIDs groups failed: %v", err)
	}
	if len(ids) != 3 || ids[0] != h1 || ids[1] != h2 || ids[2] != h3 {
		t.Fatalf("expected deduplicated 3 hosts [%d %d %d], got %+v", h1, h2, h3, ids)
	}
	if summary == "" {
		t.Fatal("expected non-empty target summary")
	}

	// 3. hosts 范围创建与校验失败用例
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "Bad Group",
		Enabled:    true,
		CronExpr:   "0 3 * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  `{"scope":"groups","group_ids":[99999]}`,
	}, now); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("expected ErrGroupNotFound, got %v", err)
	}

	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "Bad Host",
		Enabled:    true,
		CronExpr:   "0 3 * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  `{"scope":"hosts","host_ids":[99999]}`,
	}, now); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("expected ErrHostNotFound, got %v", err)
	}

	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "Valid Group Audit",
		Enabled:    true,
		CronExpr:   "0 4 * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  grpRef,
	}, now); err != nil {
		t.Fatalf("expected valid group security audit task, got %v", err)
	}

	// 4. 带 PlaybookID 的安全体检定时任务：校验项目存在性并往返保留。
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "Missing Playbook Audit",
		Enabled:    true,
		CronExpr:   "0 4 * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  `{"scope":"all","playbook_id":99999}`,
	}, now); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound for invalid playbook_id, got %v", err)
	}

	projID, err := s.CreateProject(&Project{Name: "custom-audit-proj", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	pbRef, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, PlaybookID: projID})
	if err != nil {
		t.Fatalf("FormatSecurityAuditTargetRef failed: %v", err)
	}
	pbTaskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "Playbook Security Audit",
		Enabled:    true,
		CronExpr:   "0 5 * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  pbRef,
	}, now)
	if err != nil {
		t.Fatalf("create playbook security audit task failed: %v", err)
	}
	gotPB, err := s.GetScheduledTask(pbTaskID)
	if err != nil {
		t.Fatal(err)
	}
	parsedPB, err := ParseSecurityAuditTargetRef(gotPB.TargetRef)
	if err != nil || parsedPB.PlaybookID != projID {
		t.Fatalf("expected preserved playbook_id %d, got %+v err=%v", projID, parsedPB, err)
	}
}

func TestSecurityAuditPolicyStoreCRUD(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// 未保存时返回默认值
	def, err := s.GetSecurityAuditPolicy()
	if err != nil {
		t.Fatalf("GetSecurityAuditPolicy default failed: %v", err)
	}
	if def.SSHBruteforceHigh != 200 || def.DiskHighPercent != 90 || len(def.AllowedPorts) != 0 {
		t.Fatalf("unexpected default policy: %+v", def)
	}

	// 保存非法策略应报错
	if err := s.SaveSecurityAuditPolicy(securityaudit.AuditPolicy{AllowedPorts: []int{99999}}); err == nil {
		t.Fatal("expected SaveSecurityAuditPolicy to reject invalid port")
	}

	// 保存并读取合法策略
	custom := securityaudit.AuditPolicy{
		DisabledChecks:          []string{securityaudit.FindingPendingUpdates},
		AllowedPorts:            []int{6379, 80},
		SSHBruteforceHigh:       150,
		SSHBruteforceMedium:     15,
		DiskHighPercent:         92,
		DiskMediumPercent:       82,
		MemHighPercent:          96,
		MemMediumPercent:        86,
		HighCPUPercent:          88,
		ExposedPortsMediumCount: 10,
	}
	if err := s.SaveSecurityAuditPolicy(custom); err != nil {
		t.Fatalf("SaveSecurityAuditPolicy failed: %v", err)
	}
	loaded, err := s.GetSecurityAuditPolicy()
	if err != nil {
		t.Fatalf("GetSecurityAuditPolicy failed: %v", err)
	}
	if loaded.SSHBruteforceHigh != 150 || len(loaded.AllowedPorts) != 2 || loaded.AllowedPorts[0] != 80 || loaded.AllowedPorts[1] != 6379 {
		t.Fatalf("unexpected loaded policy: %+v", loaded)
	}

	// 重置恢复默认
	reset, err := s.ResetSecurityAuditPolicy()
	if err != nil {
		t.Fatalf("ResetSecurityAuditPolicy failed: %v", err)
	}
	if reset.SSHBruteforceHigh != 200 || len(reset.DisabledChecks) != 0 || len(reset.AllowedPorts) != 0 {
		t.Fatalf("unexpected reset policy: %+v", reset)
	}
}

func TestSecurityAuditReportScoreMetadataPersistence(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UTC().Truncate(time.Second)
	cases := []struct {
		name             string
		scoreUnavailable bool
		scoredHosts      int
		averageScore     int
	}{
		{name: "genuine zero score", scoreUnavailable: false, scoredHosts: 1, averageScore: 0},
		{name: "score unavailable", scoreUnavailable: true, scoredHosts: 0, averageScore: 0},
		{name: "partially scored", scoreUnavailable: false, scoredHosts: 2, averageScore: 87},
	}
	type expected struct {
		id               int64
		scoreUnavailable bool
		scoredHosts      int
		averageScore     int
	}
	wants := make([]expected, 0, len(cases))
	for _, tc := range cases {
		id, err := s.CreateSecurityAuditReport(&securityaudit.Report{
			TriggerSource:    "manual",
			TargetSummary:    tc.name,
			StartedAt:        now,
			EndedAt:          now.Add(time.Second),
			Status:           securityaudit.ReportStatusCompleted,
			TotalHosts:       2,
			ScannedHosts:     2,
			AverageScore:     tc.averageScore,
			ScoreUnavailable: tc.scoreUnavailable,
			ScoredHosts:      tc.scoredHosts,
			TopRisks:         []string{},
			Hosts:            []securityaudit.HostReport{},
		})
		if err != nil {
			t.Fatalf("CreateSecurityAuditReport(%s) failed: %v", tc.name, err)
		}
		wants = append(wants, expected{id: id, scoreUnavailable: tc.scoreUnavailable, scoredHosts: tc.scoredHosts, averageScore: tc.averageScore})
	}

	list, err := s.ListSecurityAuditReports(10, 0)
	if err != nil {
		t.Fatalf("ListSecurityAuditReports failed: %v", err)
	}
	if len(list) != len(wants) {
		t.Fatalf("expected %d summaries, got %d: %+v", len(wants), len(list), list)
	}
	byID := make(map[int64]SecurityAuditReportSummary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	for _, want := range wants {
		summary, ok := byID[want.id]
		if !ok {
			t.Fatalf("summary %d missing from list", want.id)
		}
		if summary.AverageScore != want.averageScore || summary.ScoreUnavailable != want.scoreUnavailable || summary.ScoredHosts != want.scoredHosts {
			t.Fatalf("unexpected summary for %d: %+v", want.id, summary)
		}
		raw, err := json.Marshal(summary)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if _, ok := fields["score_unavailable"]; !ok {
			t.Fatalf("summary JSON omitted score_unavailable: %s", raw)
		}
		if _, ok := fields["scored_hosts"]; !ok {
			t.Fatalf("summary JSON omitted scored_hosts: %s", raw)
		}

		got, err := s.GetSecurityAuditReport(want.id)
		if err != nil {
			t.Fatalf("GetSecurityAuditReport(%d) failed: %v", want.id, err)
		}
		if got.AverageScore != want.averageScore || got.ScoreUnavailable != want.scoreUnavailable || got.ScoredHosts != want.scoredHosts {
			t.Fatalf("unexpected report for %d: %+v", want.id, got)
		}
	}
}

func TestSecurityAuditReportScoreMetadataLegacyUpgrade(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	createLegacy := func(averageScore int) int64 {
		t.Helper()
		id, err := s.CreateSecurityAuditReport(&securityaudit.Report{
			TriggerSource: "manual",
			TargetSummary: "legacy",
			StartedAt:     now,
			EndedAt:       now.Add(time.Second),
			Status:        securityaudit.ReportStatusCompleted,
			TotalHosts:    1,
			ScannedHosts:  1,
			AverageScore:  averageScore,
			TopRisks:      []string{},
			Hosts:         []securityaudit.HostReport{},
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	zeroID := createLegacy(0)
	scoredID := createLegacy(73)
	opaqueID := createLegacy(41)
	if _, err := s.DB().Exec("UPDATE security_audit_reports SET payload=? WHERE id=?", "legacy-payload-not-decrypted", opaqueID); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"score_unavailable", "scored_hosts"} {
		if _, err := s.DB().Exec("ALTER TABLE security_audit_reports DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatalf("opening legacy store failed: %v", err)
	}
	list, err := s.ListSecurityAuditReports(10, 0)
	if err != nil {
		t.Fatalf("listing legacy reports failed: %v", err)
	}
	byID := make(map[int64]SecurityAuditReportSummary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	for _, want := range []struct {
		id      int64
		average int
	}{{zeroID, 0}, {scoredID, 73}, {opaqueID, 41}} {
		item, ok := byID[want.id]
		if !ok {
			t.Fatalf("legacy summary %d missing from list", want.id)
		}
		if item.AverageScore != want.average || item.ScoreUnavailable || item.ScoredHosts != 0 {
			t.Fatalf("legacy summary %d changed during upgrade: %+v", want.id, item)
		}
	}
	for _, want := range []struct {
		id      int64
		average int
	}{{zeroID, 0}, {scoredID, 73}} {
		got, err := s.GetSecurityAuditReport(want.id)
		if err != nil {
			t.Fatalf("reading legacy report %d failed: %v", want.id, err)
		}
		if got.AverageScore != want.average || got.ScoreUnavailable || got.ScoredHosts != 0 {
			t.Fatalf("legacy report %d changed during upgrade: %+v", want.id, got)
		}
	}
	newID, err := s.CreateSecurityAuditReport(&securityaudit.Report{
		TriggerSource:    "manual",
		TargetSummary:    "upgraded",
		StartedAt:        now,
		EndedAt:          now.Add(time.Second),
		Status:           securityaudit.ReportStatusCompleted,
		ScoreUnavailable: true,
		TopRisks:         []string{},
		Hosts:            []securityaudit.HostReport{},
	})
	if err != nil {
		t.Fatalf("creating report after upgrade failed: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatalf("reopening migrated store failed: %v", err)
	}
	defer s.Close()
	list, err = s.ListSecurityAuditReports(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	byID = make(map[int64]SecurityAuditReportSummary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	if item := byID[zeroID]; item.AverageScore != 0 || item.ScoreUnavailable || item.ScoredHosts != 0 {
		t.Fatalf("legacy zero score was not preserved: %+v", item)
	}
	if item := byID[newID]; !item.ScoreUnavailable || item.ScoredHosts != 0 || item.AverageScore != 0 {
		t.Fatalf("persisted score metadata mismatch: %+v", item)
	}
	gotNew, err := s.GetSecurityAuditReport(newID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotNew.ScoreUnavailable || gotNew.ScoredHosts != 0 || gotNew.AverageScore != 0 {
		t.Fatalf("persisted report metadata mismatch: %+v", gotNew)
	}
}

func TestSecurityAuditReportScoreMetadataBackupRestoreCompatibility(t *testing.T) {
	snapshotAndRestore := func(t *testing.T, source *Store, restoredDir string) *Store {
		t.Helper()
		if err := os.MkdirAll(restoredDir, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := source.DB().Exec("VACUUM INTO ?", filepath.Join(restoredDir, "fleetkite.db")); err != nil {
			t.Fatalf("snapshot database failed: %v", err)
		}
		key, err := os.ReadFile(filepath.Join(source.DataDir(), "credentials.key"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(restoredDir, "credentials.key"), key, 0600); err != nil {
			t.Fatal(err)
		}
		if err := source.Close(); err != nil {
			t.Fatal(err)
		}
		restored, err := New(restoredDir)
		if err != nil {
			t.Fatalf("opening restored store failed: %v", err)
		}
		return restored
	}

	now := time.Now().UTC().Truncate(time.Second)
	create := func(t *testing.T, s *Store, averageScore int, scoreUnavailable bool, scoredHosts int) int64 {
		t.Helper()
		id, err := s.CreateSecurityAuditReport(&securityaudit.Report{
			TriggerSource:    "schedule",
			TargetSummary:    "backup",
			StartedAt:        now,
			EndedAt:          now.Add(time.Second),
			Status:           securityaudit.ReportStatusCompleted,
			TotalHosts:       3,
			ScannedHosts:     3,
			AverageScore:     averageScore,
			ScoreUnavailable: scoreUnavailable,
			ScoredHosts:      scoredHosts,
			TopRisks:         []string{},
			Hosts:            []securityaudit.HostReport{},
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	source, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	unavailableID := create(t, source, 0, true, 0)
	zeroID := create(t, source, 0, false, 1)
	scoredID := create(t, source, 91, false, 3)
	restored := snapshotAndRestore(t, source, filepath.Join(t.TempDir(), "restored-new"))
	list, err := restored.ListSecurityAuditReports(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[int64]SecurityAuditReportSummary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	for _, want := range []struct {
		id               int64
		averageScore     int
		scoreUnavailable bool
		scoredHosts      int
	}{
		{unavailableID, 0, true, 0},
		{zeroID, 0, false, 1},
		{scoredID, 91, false, 3},
	} {
		item, ok := byID[want.id]
		if !ok {
			t.Fatalf("restored summary %d missing", want.id)
		}
		if item.AverageScore != want.averageScore || item.ScoreUnavailable != want.scoreUnavailable || item.ScoredHosts != want.scoredHosts {
			t.Fatalf("restored summary %d mismatch: %+v", want.id, item)
		}
	}
	gotUnavailable, err := restored.GetSecurityAuditReport(unavailableID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotUnavailable.ScoreUnavailable || gotUnavailable.ScoredHosts != 0 || gotUnavailable.AverageScore != 0 {
		t.Fatalf("restored unavailable report mismatch: %+v", gotUnavailable)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}

	legacy, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	legacyZeroID := create(t, legacy, 0, false, 0)
	legacyScoreID := create(t, legacy, 77, false, 0)
	for _, column := range []string{"score_unavailable", "scored_hosts"} {
		if _, err := legacy.DB().Exec("ALTER TABLE security_audit_reports DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	upgraded := snapshotAndRestore(t, legacy, filepath.Join(t.TempDir(), "restored-legacy"))
	defer upgraded.Close()
	list, err = upgraded.ListSecurityAuditReports(10, 0)
	if err != nil {
		t.Fatalf("listing restored legacy reports failed: %v", err)
	}
	byID = make(map[int64]SecurityAuditReportSummary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	for _, want := range []struct {
		id      int64
		average int
	}{{legacyZeroID, 0}, {legacyScoreID, 77}} {
		item, ok := byID[want.id]
		if !ok {
			t.Fatalf("restored legacy summary %d missing", want.id)
		}
		if item.AverageScore != want.average || item.ScoreUnavailable || item.ScoredHosts != 0 {
			t.Fatalf("restored legacy summary %d mismatch: %+v", want.id, item)
		}
	}
	newID := create(t, upgraded, 0, true, 0)
	gotNew, err := upgraded.GetSecurityAuditReport(newID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotNew.ScoreUnavailable || gotNew.ScoredHosts != 0 || gotNew.AverageScore != 0 {
		t.Fatalf("new report after legacy restore mismatch: %+v", gotNew)
	}
}

func TestPublishedAuditScopeNeverTruncated(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i <= MaxSecurityAuditTargets; i++ {
		if _, err := s.CreateHost(&Host{Name: "fixture", IP: "127.0.0.1", User: "ops", Port: 1000 + i}); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []SecurityAuditTargetRef{
		{Scope: "all", ReleaseID: 1},
		{Scope: "hosts", HostIDs: []int64{1, 9999}, ReleaseID: 1},
	} {
		if ids, _, err := s.ResolveSecurityAuditHostIDs(target); err == nil || len(ids) > 0 {
			t.Fatalf("partial scope accepted: %v", ids)
		}
	}
	if ids, _, err := s.ResolveSecurityAuditHostIDs(SecurityAuditTargetRef{Scope: "all"}); err != nil || len(ids) != MaxSecurityAuditTargets {
		t.Fatal("legacy scope changed", err)
	}
}
