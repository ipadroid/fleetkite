package store

import (
	"errors"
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
