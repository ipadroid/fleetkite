package sdk

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestWorkspaceBackupPreservesScheduledTasksAndChannels(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	backupDir := t.TempDir()

	source, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()

	projID, err := source.CreateProject(&Project{Name: "backup-cron-proj", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	chID, err := source.Store().CreateNotificationChannel(&store.NotificationChannel{
		Name:    "Ops DingTalk",
		Kind:    "dingtalk",
		Enabled: true,
		Config: store.NotificationChannelConfig{
			URL:    "https://oapi.dingtalk.com/robot/send?access_token=secret-token",
			Secret: "SEC-backup-secret",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := source.Store().CreateScheduledTask(&store.ScheduledTask{
		Name:          "Backup Cron",
		Enabled:       true,
		CronExpr:      "15 3 * * 1-5",
		TargetType:    store.TargetTypePlaybook,
		TargetRef:     strconv.FormatInt(projID, 10),
		CheckMode:     true,
		ExtraVars:     "env: prod",
		MisfirePolicy: store.MisfirePolicyRunOnce,
		NotifyPolicy:  store.NotifyPolicyAlways,
		NotifyDesktop: true,
		ChannelIDs:    []int64{chID},
	}, time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	auditTaskID, err := source.Store().CreateScheduledTask(&store.ScheduledTask{
		Name:          "Backup Security Audit",
		Enabled:       true,
		CronExpr:      "0 2 * * *",
		TargetType:    store.TargetTypeSecurityAudit,
		TargetRef:     `{"scope":"all"}`,
		MisfirePolicy: store.MisfirePolicySkip,
		NotifyPolicy:  store.NotifyPolicyOnFailure,
		NotifyDesktop: true,
		ChannelIDs:    []int64{chID},
	}, time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	auditReportID, err := source.Store().CreateSecurityAuditReport(&securityaudit.Report{
		TriggerSource:     "schedule",
		ScheduledTaskID:   auditTaskID,
		ScheduledTaskName: "Backup Security Audit",
		TargetSummary:     "全部主机 (1 台)",
		StartedAt:         time.Date(2026, 4, 1, 2, 0, 0, 0, time.UTC),
		EndedAt:           time.Date(2026, 4, 1, 2, 0, 5, 0, time.UTC),
		DurationMS:        5000,
		Status:            securityaudit.ReportStatusCompleted,
		TotalHosts:        1,
		ScannedHosts:      1,
		AverageScore:      92,
		TopRisks:          []string{},
		Hosts:             []securityaudit.HostReport{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Store().SaveSecurityAuditPolicy(securityaudit.AuditPolicy{
		DisabledChecks:          []string{securityaudit.FindingPendingUpdates},
		AllowedPorts:            []int{6379},
		SSHBruteforceHigh:       180,
		SSHBruteforceMedium:     25,
		DiskHighPercent:         92,
		DiskMediumPercent:       82,
		MemHighPercent:          96,
		MemMediumPercent:        86,
		HighCPUPercent:          88,
		ExposedPortsMediumCount: 12,
	}); err != nil {
		t.Fatal(err)
	}

	const passphrase = "backup-passphrase-123456"
	backupPath := filepath.Join(backupDir, "scheduled.fkbackup")
	if err := source.WriteWorkspaceBackup(ctx, backupPath, passphrase); err != nil {
		t.Fatal(err)
	}

	restoredDir, err := RestoreWorkspaceBackup(ctx, backupPath, backupDir, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := New(restoredDir)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	gotTask, err := restored.Store().GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.Name != "Backup Cron" || gotTask.CronExpr != "15 3 * * 1-5" || len(gotTask.ChannelIDs) != 1 || gotTask.ChannelIDs[0] != chID {
		t.Fatalf("restored task mismatch: %+v", gotTask)
	}
	gotAuditTask, err := restored.Store().GetScheduledTask(auditTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuditTask.TargetType != store.TargetTypeSecurityAudit || gotAuditTask.TargetRef != `{"scope":"all"}` {
		t.Fatalf("restored security audit task mismatch: %+v", gotAuditTask)
	}
	gotReport, err := restored.Store().GetSecurityAuditReport(auditReportID)
	if err != nil {
		t.Fatal(err)
	}
	if gotReport.AverageScore != 92 || gotReport.ScheduledTaskName != "Backup Security Audit" {
		t.Fatalf("restored security audit report mismatch: %+v", gotReport)
	}
	gotCh, err := restored.Store().GetNotificationChannel(chID)
	if err != nil {
		t.Fatal(err)
	}
	if gotCh.Config.URL != "https://oapi.dingtalk.com/robot/send?access_token=secret-token" || gotCh.Config.Secret != "SEC-backup-secret" {
		t.Fatalf("restored encrypted channel mismatch: %+v", gotCh)
	}
	gotPolicy, err := restored.Store().GetSecurityAuditPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if gotPolicy.SSHBruteforceHigh != 180 || len(gotPolicy.AllowedPorts) != 1 || gotPolicy.AllowedPorts[0] != 6379 {
		t.Fatalf("restored security audit policy mismatch: %+v", gotPolicy)
	}
}
