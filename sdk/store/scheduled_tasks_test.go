package store

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestScheduledTasksAndEncryptedChannels(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	projID, err := s.CreateProject(&Project{Name: "web-deploy", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 创建通知渠道并校验落盘密文。
	chID, err := s.CreateNotificationChannel(&NotificationChannel{
		Name:    "Ops Feishu",
		Kind:    "feishu",
		Enabled: true,
		Config: NotificationChannelConfig{
			URL:    "https://open.feishu.cn/open-apis/bot/v2/hook/super-secret-hook",
			Secret: "feishu-sign-secret",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var rawSealed string
	if err := s.DB().QueryRow(`SELECT config_sealed FROM notification_channels WHERE id=?`, chID).Scan(&rawSealed); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rawSealed, encryptedPrefix) {
		t.Fatalf("expected encrypted prefix, got %q", rawSealed)
	}
	if strings.Contains(rawSealed, "super-secret-hook") || strings.Contains(rawSealed, "feishu-sign-secret") {
		t.Fatal("plaintext secret leaked in config_sealed")
	}

	// 2. 编辑渠道时留空保持原值。
	if err := s.UpdateNotificationChannel(chID, &NotificationChannel{
		Name:    "Ops Feishu Renamed",
		Kind:    "feishu",
		Enabled: true,
		Config:  NotificationChannelConfig{},
	}, false); err != nil {
		t.Fatal(err)
	}
	gotCh, err := s.GetNotificationChannel(chID)
	if err != nil {
		t.Fatal(err)
	}
	if gotCh.Name != "Ops Feishu Renamed" || gotCh.Config.URL != "https://open.feishu.cn/open-apis/bot/v2/hook/super-secret-hook" || gotCh.Config.Secret != "feishu-sign-secret" {
		t.Fatalf("leave-blank preserve failed: %+v", gotCh)
	}

	// 3. 非 HTTPS 外部 URL 必须拒绝，本地回环允许。
	if _, err := s.CreateNotificationChannel(&NotificationChannel{
		Name:   "Bad HTTP",
		Kind:   "slack",
		Config: NotificationChannelConfig{URL: "http://example.com/hook"},
	}); err == nil {
		t.Fatal("expected non-localhost http URL to be rejected")
	}
	if _, err := s.CreateNotificationChannel(&NotificationChannel{
		Name:   "Local HTTP",
		Kind:   "custom",
		Config: NotificationChannelConfig{URL: "http://127.0.0.1:8080/hook", Headers: map[string]string{"X-Api-Key": "tok123"}},
	}); err != nil {
		t.Fatalf("expected localhost http URL to pass, got %v", err)
	}

	// 4. 创建定时任务并关联渠道。
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	taskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:          "Hourly Check",
		Enabled:       true,
		CronExpr:      "0 * * * *",
		TargetType:    TargetTypePlaybook,
		TargetRef:     strconv.FormatInt(projID, 10),
		CheckMode:     true,
		ExtraVars:     "env: prod",
		MisfirePolicy: MisfirePolicyRunOnce,
		NotifyPolicy:  NotifyPolicyOnChangeOrFailure,
		NotifyDesktop: true,
		ChannelIDs:    []int64{chID},
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	gotTask, err := s.GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.NextRun != now.Add(time.Hour).Unix() || len(gotTask.ChannelIDs) != 1 || gotTask.ChannelIDs[0] != chID {
		t.Fatalf("unexpected task state: %+v", gotTask)
	}

	// 5. 缺少 credentials.key 时重启库应阻止重建密钥。
	s.Close()
	dbBytes, err := os.ReadFile(filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dbBytes), "super-secret-hook") || strings.Contains(string(dbBytes), "feishu-sign-secret") {
		t.Fatal("database file retained plaintext channel secret")
	}
	if err := os.Remove(filepath.Join(dir, "credentials.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("expected New to fail when credentials.key is removed while notification_channels has sealed data")
	}
}

func TestProjectCascadeAndChannelCleanup(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	projID, err := s.CreateProject(&Project{Name: "cascade-proj", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	chID, err := s.CreateNotificationChannel(&NotificationChannel{
		Name:    "Slack",
		Kind:    "slack",
		Enabled: true,
		Config:  NotificationChannelConfig{URL: "https://hooks.slack.com/services/T/B/X"},
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "Nightly",
		Enabled:    true,
		CronExpr:   "0 2 * * *",
		TargetType: TargetTypePlaybook,
		TargetRef:  strconv.FormatInt(projID, 10),
		ChannelIDs: []int64{chID},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteProject(projID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetScheduledTask(taskID); err != ErrScheduledTaskNotFound {
		t.Fatalf("expected task to be deleted on project deletion, got %v", err)
	}
	var linkCount int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM scheduled_task_channels WHERE task_id=?`, taskID).Scan(&linkCount); err != nil {
		t.Fatal(err)
	}
	if linkCount != 0 {
		t.Fatalf("expected channel links to be cleaned up, got %d", linkCount)
	}
}

func TestMigrateLegacyProjectSchedulesIdempotent(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	projID, err := s.CreateProject(&Project{Name: "legacy-proj", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	if err := s.SetProjectSchedule(projID, 300, true, now); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("test-token"))
	if err := s.SetProjectWebhook(projID, digest[:]); err != nil {
		t.Fatal(err)
	}

	if err := s.MigrateLegacyProjectSchedules(now); err != nil {
		t.Fatal(err)
	}
	// 再次执行应幂等，不产生重复任务。
	if err := s.MigrateLegacyProjectSchedules(now); err != nil {
		t.Fatal(err)
	}

	tasks, err := s.ListProjectScheduledTasks(projID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].CronExpr != "*/5 * * * *" || !tasks[0].CheckMode {
		t.Fatalf("unexpected migrated tasks: %+v", tasks)
	}
	auto, err := s.GetProjectAutomation(projID)
	if err != nil {
		t.Fatal(err)
	}
	if auto.IntervalSeconds != 0 || auto.NextRun != 0 || len(auto.HookHash) == 0 {
		t.Fatalf("expected interval cleared and webhook preserved, got %+v", auto)
	}
}

func TestExecutionTriggerSourcePersistence(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	projID, err := s.CreateProject(&Project{Name: "source-proj", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	execID, err := s.CreateExecution(&Execution{
		ProjectID:         projID,
		Status:            "queued",
		Summary:           "{}",
		StartedAt:         now,
		HeartbeatNS:       now.UnixNano(),
		TriggerSource:     "schedule",
		ScheduledTaskID:   42,
		ScheduledTaskName: "Daily Audit",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetExecution(execID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TriggerSource != "schedule" || got.ScheduledTaskID != 42 || got.ScheduledTaskName != "Daily Audit" {
		t.Fatalf("unexpected execution trigger metadata: %+v", got)
	}
	active, err := s.HasActiveExecutionForScheduledTask(42, now)
	if err != nil || !active {
		t.Fatalf("expected active execution for task 42, got active=%v err=%v", active, err)
	}
	// 超过心跳超时后不应误判为活跃，避免历史残留卡死新调度。
	staleActive, err := s.HasActiveExecutionForScheduledTask(42, now.Add(ExecutionHeartbeatTimeout+time.Second))
	if err != nil || staleActive {
		t.Fatalf("expected stale execution not to block, got active=%v err=%v", staleActive, err)
	}
}
