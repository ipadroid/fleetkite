package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestScheduledTaskLifecycleAndMisfireAndReentrancy(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()
	db := app.sdk.Store()

	projID, err := db.CreateProject(&store.Project{Name: "cron-target", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. PreviewCronSchedule 校验。
	badPreview, err := app.PreviewCronSchedule("invalid cron", 5)
	if err != nil || badPreview.Valid || badPreview.Error == "" {
		t.Fatalf("expected invalid preview, got %+v err=%v", badPreview, err)
	}
	okPreview, err := app.PreviewCronSchedule("  */10  *  *  *  * ", 3)
	if err != nil || !okPreview.Valid || okPreview.Normalized != "*/10 * * * *" || len(okPreview.NextRuns) != 3 {
		t.Fatalf("unexpected valid preview: %+v err=%v", okPreview, err)
	}

	// 2. 创建任务与脱敏渠道（NotifyPolicy=none 避免发起外网请求）。
	chID, err := app.CreateNotificationChannel(NotificationChannelInput{
		Name:    "Feishu Hook",
		Kind:    "feishu",
		Enabled: false,
		URL:     "https://open.feishu.cn/open-apis/bot/v2/hook/secret-token-xyz",
		Secret:  "my-feishu-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	views, err := app.ListNotificationChannels()
	if err != nil || len(views) != 1 {
		t.Fatalf("ListNotificationChannels failed: %+v err=%v", views, err)
	}
	if !views[0].HasURL || !views[0].HasSecret || strings.Contains(views[0].URLPreview, "secret-token-xyz") {
		t.Fatalf("expected masked channel view, got %+v", views[0])
	}

	taskID, err := app.CreateScheduledTask(ScheduledTaskInput{
		Name:          "Every 5m",
		Enabled:       true,
		CronExpr:      "*/5 * * * *",
		TargetType:    store.TargetTypePlaybook,
		TargetRef:     strconv.FormatInt(projID, 10),
		CheckMode:     true,
		ExtraVars:     "env: stage",
		MisfirePolicy: store.MisfirePolicyRunOnce,
		NotifyPolicy:  store.NotifyPolicyOnFailure,
		NotifyDesktop: false,
		ChannelIDs:    []int64{chID},
	})
	if err != nil {
		t.Fatal(err)
	}
	skipTaskID, err := app.CreateScheduledTask(ScheduledTaskInput{
		Name:          "Skip Misfire",
		Enabled:       true,
		CronExpr:      "*/5 * * * *",
		TargetType:    store.TargetTypePlaybook,
		TargetRef:     strconv.FormatInt(projID, 10),
		MisfirePolicy: store.MisfirePolicySkip,
		NotifyPolicy:  store.NotifyPolicyNone,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 模拟应用离线 1 小时后重启：将两条任务的 next_run 设为 1 小时前。
	past := time.Now().Add(-time.Hour)
	if _, err := db.DB().Exec(`UPDATE scheduled_tasks SET next_run=? WHERE id IN (?, ?)`, past.Unix(), taskID, skipTaskID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := db.StartupNormalizeScheduledTasks(now); err != nil {
		t.Fatal(err)
	}

	// skip 策略任务应被直接推进到未来，run_once 保留到期。
	skipTask, _ := db.GetScheduledTask(skipTaskID)
	runOnceTask, _ := db.GetScheduledTask(taskID)
	if skipTask.NextRun <= now.Unix() {
		t.Fatalf("expected skip misfire task to advance into future, got next_run=%d now=%d", skipTask.NextRun, now.Unix())
	}
	if runOnceTask.NextRun != past.Unix() {
		t.Fatalf("expected run_once misfire task to retain missed next_run, got %d", runOnceTask.NextRun)
	}

	// 3. 调度触发：run_once 仅补跑 1 次，且期间触发防重入跳过。
	var mu sync.Mutex
	var calls int
	var hooks []func(sdk.Progress)
	svc := &projectAutomationService{
		app:                  app,
		ctx:                  t.Context(),
		store:                db,
		notifyClient:         newNotificationHTTPClient(),
		activeScheduledTasks: make(map[int64]bool),
		startWithOpts: func(_ context.Context, pid int64, opts sdk.ExecutionOptions, onProgress func(sdk.Progress)) (int64, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if opts.TriggerSource != "schedule" || opts.ScheduledTaskID != taskID || !opts.CheckMode {
				t.Fatalf("unexpected execution options: %+v", opts)
			}
			execID, err := db.CreateExecution(&store.Execution{
				ProjectID:         pid,
				Status:            "running",
				Summary:           `{"ok":2,"changed":0,"failed":0}`,
				StartedAt:         now,
				HeartbeatNS:       now.UnixNano(),
				TriggerSource:     opts.TriggerSource,
				ScheduledTaskID:   opts.ScheduledTaskID,
				ScheduledTaskName: opts.ScheduledTaskName,
			})
			if err != nil {
				t.Fatal(err)
			}
			hooks = append(hooks, func(p sdk.Progress) {
				endAt := now.Add(time.Second)
				_ = db.UpdateExecution(execID, p.Status, `{"ok":2,"changed":0,"failed":0}`, &endAt)
				p.ExecutionID = execID
				onProgress(p)
			})
			return execID, nil
		},
	}

	if err := svc.runDueScheduledTasks(now); err != nil {
		t.Fatal(err)
	}
	// 再次扫描不应重复触发。
	if err := svc.runDueScheduledTasks(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 run for run_once misfire, got %d", calls)
	}

	// 强制再把 next_run 拨回过去模拟下一轮到点，但上次尚未结束 -> 应跳过（防重入）。
	if _, err := db.DB().Exec(`UPDATE scheduled_tasks SET next_run=? WHERE id=?`, now.Unix()-1, taskID); err != nil {
		t.Fatal(err)
	}
	if err := svc.runDueScheduledTasks(now); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected active execution to skip overlapping trigger, got calls=%d", calls)
	}
	afterSkip, _ := db.GetScheduledTask(taskID)
	if afterSkip.LastStatus != "skipped" {
		t.Fatalf("expected skipped status on overlap, got %q", afterSkip.LastStatus)
	}

	// 手动立即执行在有活跃任务时也应拒绝。
	if _, err := svc.runScheduledTaskNow(taskID, now); err == nil {
		t.Fatal("expected RunScheduledTaskNow to reject while active run exists")
	}

	// 结束首次执行后，再次 RunScheduledTaskNow 应成功且不修改 next_run。
	hooks[0](sdk.Progress{Type: "execution_success", Status: "success"})
	svc.wg.Wait()

	beforeManual, _ := db.GetScheduledTask(taskID)
	if _, err := svc.runScheduledTaskNow(taskID, now); err != nil {
		t.Fatal(err)
	}
	hooks[1](sdk.Progress{Type: "execution_success", Status: "success"})
	svc.wg.Wait()

	afterManual, _ := db.GetScheduledTask(taskID)
	if afterManual.NextRun != beforeManual.NextRun {
		t.Fatalf("RunScheduledTaskNow modified next_run: before=%d after=%d", beforeManual.NextRun, afterManual.NextRun)
	}
}

func TestNotificationPoliciesAndAllSevenWebhooks(t *testing.T) {
	if shouldNotifyTaskResult(store.NotifyPolicyNone, "failed", 3) {
		t.Fatal("none policy must not notify")
	}
	if shouldNotifyTaskResult(store.NotifyPolicyOnFailure, "success", 2) || !shouldNotifyTaskResult(store.NotifyPolicyOnFailure, "failed", 0) {
		t.Fatal("on_failure policy mismatch")
	}
	if shouldNotifyTaskResult(store.NotifyPolicyOnChangeOrFailure, "success", 0) || !shouldNotifyTaskResult(store.NotifyPolicyOnChangeOrFailure, "success", 1) {
		t.Fatal("on_change_or_failure policy mismatch")
	}
	if !shouldNotifyTaskResult(store.NotifyPolicyAlways, "success", 0) {
		t.Fatal("always policy must notify")
	}

	type capturedReq struct {
		path    string
		query   string
		headers http.Header
		body    string
	}
	var mu sync.Mutex
	captured := make(map[string]capturedReq)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://evil.example.test/steal", http.StatusFound)
			return
		}
		if r.URL.Path == "/slow" {
			time.Sleep(150 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			return
		}
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured[r.URL.Path] = capturedReq{
			path:    r.URL.Path,
			query:   r.URL.RawQuery,
			headers: r.Header.Clone(),
			body:    string(data),
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"code":0,"errcode":0}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	ev := NotificationEvent{
		Event:       "scheduled_task_completed",
		TaskID:      7,
		TaskName:    "Prod Check",
		TargetType:  "playbook",
		TargetName:  "Web Playbook",
		ExecutionID: 99,
		Status:      "failed",
		CheckMode:   true,
		StartedAt:   now.Format(time.RFC3339),
		EndedAt:     now.Add(time.Minute).Format(time.RFC3339),
		OK:          3,
		Changed:     1,
		Failed:      2,
		Unreachable: 1,
		Error:       strings.Repeat("E", 600),
	}

	client := newNotificationHTTPClient()
	channels := []store.NotificationChannel{
		{Kind: "feishu", Config: store.NotificationChannelConfig{URL: srv.URL + "/feishu/secret-key", Secret: "feishu-sec"}},
		{Kind: "dingtalk", Config: store.NotificationChannelConfig{URL: srv.URL + "/dingtalk?access_token=ding-tok", Secret: "ding-sec"}},
		{Kind: "wecom", Config: store.NotificationChannelConfig{URL: srv.URL + "/wecom?key=wecom-key"}},
		{Kind: "telegram", Config: store.NotificationChannelConfig{BaseURL: srv.URL, BotToken: "12345:tg-secret", ChatID: "-100999"}},
		{Kind: "slack", Config: store.NotificationChannelConfig{URL: srv.URL + "/slack/hook"}},
		{Kind: "discord", Config: store.NotificationChannelConfig{URL: srv.URL + "/discord/hook"}},
		{Kind: "custom", Config: store.NotificationChannelConfig{URL: srv.URL + "/custom", Headers: map[string]string{"X-Custom-Token": "hdr-val"}}},
	}

	for _, ch := range channels {
		if err := sendChannelNotification(context.Background(), client, ch, ev, now); err != nil {
			t.Fatalf("channel %s failed: %v", ch.Kind, err)
		}
	}

	// 验证飞书签名与消息体 + 错误截断脱敏。
	feishu := captured["/feishu/secret-key"]
	var feishuJSON map[string]any
	if err := json.Unmarshal([]byte(feishu.body), &feishuJSON); err != nil {
		t.Fatal(err)
	}
	if feishuJSON["timestamp"] != strconv.FormatInt(now.Unix(), 10) || feishuJSON["sign"] == "" {
		t.Fatalf("missing feishu signature: %+v", feishuJSON)
	}
	// 错误摘要不得超过 500 字符（600 个 E 应被截断为 <=500）。
	if strings.Contains(feishu.body, strings.Repeat("E", 505)) {
		t.Fatal("expected error summary to be truncated to <= 500 chars")
	}

	// 验证钉钉查询参数签名。
	ding := captured["/dingtalk"]
	if !strings.Contains(ding.query, "timestamp=") || !strings.Contains(ding.query, "sign=") {
		t.Fatalf("missing dingtalk query signature: %q", ding.query)
	}

	// 验证企业微信、Telegram、Slack、Discord、Custom。
	if !strings.Contains(captured["/wecom"].body, `"msgtype":"markdown"`) {
		t.Fatalf("unexpected wecom body: %s", captured["/wecom"].body)
	}
	tg := captured["/bot12345:tg-secret/sendMessage"]
	if !strings.Contains(tg.body, `"chat_id":"-100999"`) {
		t.Fatalf("unexpected telegram body: %s", tg.body)
	}
	if !strings.Contains(captured["/slack/hook"].body, `"text":`) {
		t.Fatalf("unexpected slack body: %s", captured["/slack/hook"].body)
	}
	if !strings.Contains(captured["/discord/hook"].body, `"content":`) {
		t.Fatalf("unexpected discord body: %s", captured["/discord/hook"].body)
	}
	custom := captured["/custom"]
	if custom.headers.Get("X-Custom-Token") != "hdr-val" || !strings.Contains(custom.body, `"unreachable":1`) {
		t.Fatalf("unexpected custom webhook request: headers=%v body=%s", custom.headers, custom.body)
	}

	// 重定向必须被拒绝。
	if err := sendChannelNotification(context.Background(), client, store.NotificationChannel{
		Kind:   "slack",
		Config: store.NotificationChannelConfig{URL: srv.URL + "/redirect"},
	}, ev, now); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("expected redirect rejection, got %v", err)
	}

	// 超时与错误脱敏：返回错误绝不能泄露 BotToken 或完整 URL 密钥。
	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := sendChannelNotification(shortCtx, client, store.NotificationChannel{
		Kind:   "slack",
		Config: store.NotificationChannelConfig{URL: srv.URL + "/slow?secret=top-secret-value"},
	}, ev, now)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if strings.Contains(err.Error(), "top-secret-value") {
		t.Fatalf("webhook error leaked secret query parameter: %v", err)
	}
}
