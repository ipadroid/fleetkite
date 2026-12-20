package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/cron"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

// CronPreviewResult 表示 Cron 表达式校验与未来触发时间预览结果。
type CronPreviewResult struct {
	Valid      bool     `json:"valid"`
	Error      string   `json:"error,omitempty"`
	Normalized string   `json:"normalized,omitempty"`
	NextRuns   []string `json:"next_runs"`
}

// ScheduledTaskInput 为创建/更新定时任务的前端入参。
type ScheduledTaskInput struct {
	Name          string  `json:"name"`
	Enabled       bool    `json:"enabled"`
	CronExpr      string  `json:"cron_expr"`
	TargetType    string  `json:"target_type"`
	TargetRef     string  `json:"target_ref"`
	CheckMode     bool    `json:"check_mode"`
	ExtraVars     string  `json:"extra_vars"`
	MisfirePolicy string  `json:"misfire_policy"`
	NotifyPolicy  string  `json:"notify_policy"`
	NotifyDesktop bool    `json:"notify_desktop"`
	ChannelIDs    []int64 `json:"channel_ids"`
}

// ScheduledTaskView 为返回给前端展示的定时任务视图对象。
type ScheduledTaskView struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Enabled         bool    `json:"enabled"`
	CronExpr        string  `json:"cron_expr"`
	TargetType      string  `json:"target_type"`
	TargetRef       string  `json:"target_ref"`
	TargetName      string  `json:"target_name"`
	CheckMode       bool    `json:"check_mode"`
	ExtraVars       string  `json:"extra_vars"`
	MisfirePolicy   string  `json:"misfire_policy"`
	NotifyPolicy    string  `json:"notify_policy"`
	NotifyDesktop   bool    `json:"notify_desktop"`
	ChannelIDs      []int64 `json:"channel_ids"`
	NextRun         int64   `json:"next_run"`
	LastRunAt       int64   `json:"last_run_at"`
	LastExecutionID int64   `json:"last_execution_id"`
	LastStatus      string  `json:"last_status"`
	LastError       string  `json:"last_error"`
}

// NotificationChannelInput 为创建/更新通知渠道的前端入参。
type NotificationChannelInput struct {
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	Enabled     bool              `json:"enabled"`
	URL         string            `json:"url"`
	Secret      string            `json:"secret"`
	ClearSecret bool              `json:"clear_secret,omitempty"`
	BotToken    string            `json:"bot_token"`
	ChatID      string            `json:"chat_id"`
	BaseURL     string            `json:"base_url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

// NotificationChannelView 为严格脱敏后的通知渠道视图（禁止包含明文凭据与完整 Webhook URL）。
type NotificationChannelView struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Enabled    bool     `json:"enabled"`
	HasURL     bool     `json:"has_url"`
	URLPreview string   `json:"url_preview"`
	HasSecret  bool     `json:"has_secret"`
	HasToken   bool     `json:"has_token"`
	ChatID     string   `json:"chat_id,omitempty"`
	HeaderKeys []string `json:"header_keys,omitempty"`
}

// PreviewCronSchedule 校验 5 位 Cron 表达式并返回本机时区未来触发时间（RFC3339）。
func (a *App) PreviewCronSchedule(expr string, count int) (CronPreviewResult, error) {
	sched, err := cron.Parse(expr)
	if err != nil {
		return CronPreviewResult{
			Valid:    false,
			Error:    err.Error(),
			NextRuns: []string{},
		}, nil
	}
	runs, err := cron.NextN(sched.String(), time.Now(), count)
	if err != nil {
		return CronPreviewResult{
			Valid:      false,
			Error:      err.Error(),
			Normalized: sched.String(),
			NextRuns:   []string{},
		}, nil
	}
	formatted := make([]string, 0, len(runs))
	for _, r := range runs {
		formatted = append(formatted, r.Format(time.RFC3339))
	}
	return CronPreviewResult{
		Valid:      true,
		Normalized: sched.String(),
		NextRuns:   formatted,
	}, nil
}

// ListScheduledTasks 列出所有定时任务并附带关联剧本项目名称。
func (a *App) ListScheduledTasks() ([]ScheduledTaskView, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	tasks, err := a.sdk.Store().ListScheduledTasks()
	if err != nil {
		return nil, err
	}
	return a.toScheduledTaskViews(tasks)
}

// ListProjectScheduledTasks 列出指定剧本项目关联的定时任务。
func (a *App) ListProjectScheduledTasks(projectID int64) ([]ScheduledTaskView, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	tasks, err := a.sdk.Store().ListProjectScheduledTasks(projectID)
	if err != nil {
		return nil, err
	}
	return a.toScheduledTaskViews(tasks)
}

func (a *App) toScheduledTaskViews(tasks []store.ScheduledTask) ([]ScheduledTaskView, error) {
	projects, err := a.sdk.Store().ListProjects()
	if err != nil {
		return nil, err
	}
	projectNames := make(map[string]string, len(projects))
	for _, p := range projects {
		projectNames[strconv.FormatInt(p.ID, 10)] = p.Name
	}
	groups, err := a.sdk.Store().ListGroups()
	if err != nil {
		return nil, err
	}
	groupNames := make(map[int64]string, len(groups))
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}

	views := make([]ScheduledTaskView, 0, len(tasks))
	for _, t := range tasks {
		targetName := projectNames[t.TargetRef]
		if t.TargetType == store.TargetTypeSecurityAudit {
			targetName = formatSecurityAuditTargetName(t.TargetRef, groupNames, projectNames)
		} else if targetName == "" && t.TargetType == store.TargetTypePlaybook {
			targetName = fmt.Sprintf("Project #%s", t.TargetRef)
		}
		channels := t.ChannelIDs
		if channels == nil {
			channels = []int64{}
		}
		views = append(views, ScheduledTaskView{
			ID:              t.ID,
			Name:            t.Name,
			Enabled:         t.Enabled,
			CronExpr:        t.CronExpr,
			TargetType:      t.TargetType,
			TargetRef:       t.TargetRef,
			TargetName:      targetName,
			CheckMode:       t.CheckMode,
			ExtraVars:       t.ExtraVars,
			MisfirePolicy:   t.MisfirePolicy,
			NotifyPolicy:    t.NotifyPolicy,
			NotifyDesktop:   t.NotifyDesktop,
			ChannelIDs:      channels,
			NextRun:         t.NextRun,
			LastRunAt:       t.LastRunAt,
			LastExecutionID: t.LastExecutionID,
			LastStatus:      t.LastStatus,
			LastError:       t.LastError,
		})
	}
	return views, nil
}

// CreateScheduledTask 创建一条定时任务。
func (a *App) CreateScheduledTask(input ScheduledTaskInput) (int64, error) {
	if a.sdk == nil {
		return 0, errors.New("SDK not initialized")
	}
	id, err := a.sdk.Store().CreateScheduledTask(&store.ScheduledTask{
		Name:          input.Name,
		Enabled:       input.Enabled,
		CronExpr:      input.CronExpr,
		TargetType:    input.TargetType,
		TargetRef:     input.TargetRef,
		CheckMode:     input.CheckMode,
		ExtraVars:     input.ExtraVars,
		MisfirePolicy: input.MisfirePolicy,
		NotifyPolicy:  input.NotifyPolicy,
		NotifyDesktop: input.NotifyDesktop,
		ChannelIDs:    input.ChannelIDs,
	}, time.Now())
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"task_id": id})
	}
	return id, err
}

// UpdateScheduledTask 更新定时任务配置。
func (a *App) UpdateScheduledTask(id int64, input ScheduledTaskInput) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	err := a.sdk.Store().UpdateScheduledTask(id, &store.ScheduledTask{
		Name:          input.Name,
		Enabled:       input.Enabled,
		CronExpr:      input.CronExpr,
		TargetType:    input.TargetType,
		TargetRef:     input.TargetRef,
		CheckMode:     input.CheckMode,
		ExtraVars:     input.ExtraVars,
		MisfirePolicy: input.MisfirePolicy,
		NotifyPolicy:  input.NotifyPolicy,
		NotifyDesktop: input.NotifyDesktop,
		ChannelIDs:    input.ChannelIDs,
	}, time.Now())
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"task_id": id})
	}
	return err
}

// ToggleScheduledTask 启用或暂停定时任务。
func (a *App) ToggleScheduledTask(id int64, enabled bool) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	err := a.sdk.Store().ToggleScheduledTask(id, enabled, time.Now())
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"task_id": id})
	}
	return err
}

// DeleteScheduledTask 删除定时任务。
func (a *App) DeleteScheduledTask(id int64) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	err := a.sdk.Store().DeleteScheduledTask(id)
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"task_id": id})
	}
	return err
}

// RunScheduledTaskNow 手动立即执行定时任务一次，不修改其 next_run。
func (a *App) RunScheduledTaskNow(id int64) (int64, error) {
	if a.sdk == nil {
		return 0, errors.New("SDK not initialized")
	}
	svc := a.ensureSchedulerService()
	return svc.runScheduledTaskNow(id, time.Now())
}

// ListNotificationChannels 列出脱敏后的通知渠道配置。
func (a *App) ListNotificationChannels() ([]NotificationChannelView, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	channels, err := a.sdk.Store().ListNotificationChannels()
	if err != nil {
		return nil, err
	}
	views := make([]NotificationChannelView, 0, len(channels))
	for _, ch := range channels {
		headerKeys := make([]string, 0, len(ch.Config.Headers))
		for k := range ch.Config.Headers {
			headerKeys = append(headerKeys, k)
		}
		slices.Sort(headerKeys)

		urlPreview := store.MaskWebhookURL(ch.Config.URL)
		if ch.Kind == "telegram" {
			urlPreview = "telegram://bot***/sendMessage"
		}
		views = append(views, NotificationChannelView{
			ID:         ch.ID,
			Name:       ch.Name,
			Kind:       ch.Kind,
			Enabled:    ch.Enabled,
			HasURL:     strings.TrimSpace(ch.Config.URL) != "",
			URLPreview: urlPreview,
			HasSecret:  strings.TrimSpace(ch.Config.Secret) != "",
			HasToken:   strings.TrimSpace(ch.Config.BotToken) != "",
			ChatID:     ch.Config.ChatID,
			HeaderKeys: headerKeys,
		})
	}
	return views, nil
}

// CreateNotificationChannel 创建加密保存的通知渠道。
func (a *App) CreateNotificationChannel(input NotificationChannelInput) (int64, error) {
	if a.sdk == nil {
		return 0, errors.New("SDK not initialized")
	}
	id, err := a.sdk.Store().CreateNotificationChannel(&store.NotificationChannel{
		Name:    input.Name,
		Kind:    input.Kind,
		Enabled: input.Enabled,
		Config: store.NotificationChannelConfig{
			URL:      input.URL,
			Secret:   input.Secret,
			BotToken: input.BotToken,
			ChatID:   input.ChatID,
			BaseURL:  input.BaseURL,
			Headers:  input.Headers,
		},
	})
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"channel_id": id})
	}
	return id, err
}

// UpdateNotificationChannel 更新通知渠道配置（留空保留原敏感字段）。
func (a *App) UpdateNotificationChannel(id int64, input NotificationChannelInput) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	err := a.sdk.Store().UpdateNotificationChannel(id, &store.NotificationChannel{
		Name:    input.Name,
		Kind:    input.Kind,
		Enabled: input.Enabled,
		Config: store.NotificationChannelConfig{
			URL:      input.URL,
			Secret:   input.Secret,
			BotToken: input.BotToken,
			ChatID:   input.ChatID,
			BaseURL:  input.BaseURL,
			Headers:  input.Headers,
		},
	}, input.ClearSecret)
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"channel_id": id})
	}
	return err
}

// DeleteNotificationChannel 删除通知渠道。
func (a *App) DeleteNotificationChannel(id int64) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	err := a.sdk.Store().DeleteNotificationChannel(id)
	if err == nil {
		a.emitEvent("scheduled:updated", map[string]any{"channel_id": id})
	}
	return err
}

// TestNotificationChannel 发送一条测试消息验证通知渠道连通性与签名配置。
func (a *App) TestNotificationChannel(id int64) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	ch, err := a.sdk.Store().GetNotificationChannel(id)
	if err != nil {
		return err
	}
	now := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), notificationHTTPTimeout)
	defer cancel()

	client := newNotificationHTTPClient()
	if a.automation != nil && a.automation.notifyClient != nil {
		client = a.automation.notifyClient
	}
	return sendChannelNotification(ctx, client, *ch, NotificationEvent{
		Event:       "notification_channel_test",
		TaskID:      0,
		TaskName:    "测试通知 (Connectivity Check)",
		TargetType:  store.TargetTypePlaybook,
		TargetName:  ch.Name,
		ExecutionID: 0,
		Status:      "success",
		CheckMode:   true,
		StartedAt:   now.Format(time.RFC3339),
		EndedAt:     now.Format(time.RFC3339),
		OK:          1,
	}, now)
}

func (a *App) ensureSchedulerService() *projectAutomationService {
	if a.automation != nil {
		return a.automation
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return &projectAutomationService{
		app:   a,
		ctx:   ctx,
		store: a.sdk.Store(),
		startWithOpts: func(runCtx context.Context, id int64, opts sdk.ExecutionOptions, onProgress func(sdk.Progress)) (int64, error) {
			return a.sdk.Runner().StartWithOptions(runCtx, id, opts, func(p sdk.Progress) {
				a.emitEvent("execution:progress", p)
				if onProgress != nil {
					onProgress(p)
				}
			})
		},
		runSecurityAudit: func(runCtx context.Context, hostIDs []int64, opts sdk.SecurityAuditOptions, onProgress func(securityaudit.Progress)) (*securityaudit.Report, error) {
			return a.sdk.RunSecurityAudit(runCtx, hostIDs, opts, func(p securityaudit.Progress) {
				a.emitEvent("security:progress", p)
				if onProgress != nil {
					onProgress(p)
				}
			})
		},
		notifyClient:         newNotificationHTTPClient(),
		activeScheduledTasks: make(map[int64]bool),
	}
}

func (s *projectAutomationService) isScheduledTaskActive(taskID int64, now time.Time) (bool, error) {
	s.mu.Lock()
	inMem := s.activeScheduledTasks != nil && s.activeScheduledTasks[taskID]
	s.mu.Unlock()
	if inMem {
		return true, nil
	}
	return s.store.HasActiveExecutionForScheduledTask(taskID, now)
}

func (s *projectAutomationService) setScheduledTaskActive(taskID int64, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeScheduledTasks == nil {
		s.activeScheduledTasks = make(map[int64]bool)
	}
	if active {
		s.activeScheduledTasks[taskID] = true
	} else {
		delete(s.activeScheduledTasks, taskID)
	}
}

func (s *projectAutomationService) runDueScheduledTasks(now time.Time) error {
	tasks, err := s.store.DueScheduledTasks(now)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if s.ctx != nil && s.ctx.Err() != nil {
			return nil
		}
		sched, err := cron.Parse(task.CronExpr)
		if err != nil {
			_ = s.store.UpdateScheduledTaskRunResult(task.ID, 0, 0, "failed", truncateRunes(err.Error(), maxNotificationErrRunes))
			continue
		}
		nextTime, err := sched.Next(now)
		if err != nil {
			_ = s.store.UpdateScheduledTaskRunResult(task.ID, 0, 0, "failed", truncateRunes(err.Error(), maxNotificationErrRunes))
			continue
		}

		active, err := s.isScheduledTaskActive(task.ID, now)
		if err != nil {
			return err
		}
		if active {
			claimed, err := s.store.ClaimScheduledTask(task.ID, task.NextRun, nextTime.Unix())
			if err != nil {
				return err
			}
			if claimed {
				_ = s.store.UpdateScheduledTaskRunResult(task.ID, 0, 0, "skipped", "skipped: previous run is still active")
				s.emitScheduledUpdated(task.ID, 0, "skipped")
			}
			continue
		}

		claimed, err := s.store.ClaimScheduledTask(task.ID, task.NextRun, nextTime.Unix())
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}

		if _, err := s.submitScheduledTaskExecution(task, now, nextTime.Unix(), false); err != nil {
			log.Printf("submit scheduled task %d: %v", task.ID, err)
		}
	}
	return nil
}

func (s *projectAutomationService) runScheduledTaskNow(taskID int64, now time.Time) (int64, error) {
	task, err := s.store.GetScheduledTask(taskID)
	if err != nil {
		return 0, err
	}
	active, err := s.isScheduledTaskActive(task.ID, now)
	if err != nil {
		return 0, err
	}
	if active {
		return 0, errors.New("scheduled task already has an active run")
	}
	return s.submitScheduledTaskExecution(*task, now, task.NextRun, true)
}

func (s *projectAutomationService) submitScheduledTaskExecution(task store.ScheduledTask, now time.Time, claimedNextRun int64, manualNow bool) (int64, error) {
	if task.TargetType == store.TargetTypeSecurityAudit {
		return s.submitScheduledSecurityAudit(task, now)
	}
	if task.TargetType != store.TargetTypePlaybook {
		err := fmt.Errorf("unsupported scheduled task target type %q", task.TargetType)
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", err.Error())
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}
	projectID, err := strconv.ParseInt(task.TargetRef, 10, 64)
	if err != nil || projectID <= 0 {
		err := errors.New("invalid playbook project reference")
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", err.Error())
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}
	extraVars, err := store.ParseExtraVarsYAML(task.ExtraVars)
	if err != nil {
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", truncateRunes(err.Error(), maxNotificationErrRunes))
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}

	opts := sdk.ExecutionOptions{
		Queue:             true,
		CheckMode:         task.CheckMode,
		ExtraVars:         extraVars,
		TriggerSource:     "schedule",
		ScheduledTaskID:   task.ID,
		ScheduledTaskName: task.Name,
	}

	s.setScheduledTaskActive(task.ID, true)
	queuedDone := make(chan struct{})
	var once sync.Once
	progressHook := func(p sdk.Progress) {
		if !isTerminalProgressType(p.Type) {
			return
		}
		once.Do(func() {
			s.setScheduledTaskActive(task.ID, false)
			s.wg.Add(1)
			go func(progress sdk.Progress) {
				defer s.wg.Done()
				// 等待入队状态先落库，防止极快结束的执行结果被滞后的 "queued" 覆盖。
				<-queuedDone
				s.finalizeScheduledExecution(task, progress)
			}(p)
		})
	}

	var execID int64
	if s.startWithOpts != nil {
		execID, err = s.startWithOpts(s.ctx, projectID, opts, progressHook)
	} else if s.start != nil {
		execID, err = s.start(s.ctx, projectID, task.CheckMode)
	} else {
		err = errors.New("execution runner is unavailable")
	}

	if err != nil {
		close(queuedDone)
		s.setScheduledTaskActive(task.ID, false)
		errText := truncateRunes(err.Error(), maxNotificationErrRunes)
		if !manualNow && errors.Is(err, sdk.ErrExecutionQueueFull) {
			retryAt := now.Unix() + 10
			if retryAt < claimedNextRun {
				_, _ = s.store.ClaimScheduledTask(task.ID, claimedNextRun, retryAt)
			}
			_ = s.store.UpdateScheduledTaskRunResult(task.ID, 0, 0, "skipped", errText)
			s.emitScheduledUpdated(task.ID, 0, "skipped")
			return 0, err
		}
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", errText)
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}

	_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), execID, "queued", "")
	s.emitScheduledUpdated(task.ID, execID, "queued")
	close(queuedDone)
	return execID, nil
}

func isTerminalProgressType(typ string) bool {
	switch typ {
	case "execution_success", "execution_finished", "execution_failed", "execution_stopped":
		return true
	default:
		return false
	}
}

func (s *projectAutomationService) finalizeScheduledExecution(task store.ScheduledTask, p sdk.Progress) {
	status := p.Status
	errMsg := truncateRunes(p.Err, maxNotificationErrRunes)
	var okCount, changedCount, failedCount, unreachableCount int
	var startedAt, endedAt string
	runAt := time.Now().Unix()

	if p.ExecutionID > 0 {
		if exec, err := s.store.GetExecution(p.ExecutionID); err == nil && exec != nil {
			if exec.Status != "" {
				status = exec.Status
			}
			if !exec.StartedAt.IsZero() {
				runAt = exec.StartedAt.Unix()
				startedAt = exec.StartedAt.Format(time.RFC3339)
			}
			if exec.EndedAt != nil && !exec.EndedAt.IsZero() {
				endedAt = exec.EndedAt.Format(time.RFC3339)
			}
			var summary sdk.ExecutionSummary
			if exec.Summary != "" && json.Unmarshal([]byte(exec.Summary), &summary) == nil {
				okCount = summary.OK
				changedCount = summary.Changed
				failedCount = summary.Failed
				if summary.Result != nil {
					unreachableCount = summary.Result.Unreachable
				}
				if summary.FailureReason != "" {
					errMsg = truncateRunes(summary.FailureReason, maxNotificationErrRunes)
				}
			}
		}
	}
	if status == "" {
		status = "failed"
	}
	if endedAt == "" {
		endedAt = time.Now().Format(time.RFC3339)
	}

	if err := s.store.UpdateScheduledTaskRunResult(task.ID, runAt, p.ExecutionID, status, errMsg); err != nil {
		log.Printf("update scheduled task %d result: %v", task.ID, err)
	}
	s.emitScheduledUpdated(task.ID, p.ExecutionID, status)

	if !shouldNotifyTaskResult(task.NotifyPolicy, status, changedCount) {
		return
	}

	targetName := fmt.Sprintf("Project #%s", task.TargetRef)
	if pid, err := strconv.ParseInt(task.TargetRef, 10, 64); err == nil {
		if proj, err := s.store.GetProject(pid); err == nil && proj != nil {
			targetName = proj.Name
		}
	}

	if task.NotifyDesktop {
		dispatchDesktopNotification(s.app, DesktopNotificationPayload{
			TaskID:      task.ID,
			TaskName:    task.Name,
			TargetName:  targetName,
			ExecutionID: p.ExecutionID,
			Status:      status,
			CheckMode:   task.CheckMode,
			SummaryText: fmt.Sprintf("ok=%d changed=%d failed=%d", okCount, changedCount, failedCount),
			Error:       errMsg,
			Timestamp:   endedAt,
		})
	}

	channels, err := s.store.ListEnabledChannelsForTask(task.ID)
	if err != nil {
		log.Printf("list channels for scheduled task %d: %v", task.ID, err)
		return
	}
	if len(channels) == 0 {
		return
	}

	ev := NotificationEvent{
		Event:       "scheduled_task_completed",
		TaskID:      task.ID,
		TaskName:    task.Name,
		TargetType:  task.TargetType,
		TargetName:  targetName,
		ExecutionID: p.ExecutionID,
		Status:      status,
		CheckMode:   task.CheckMode,
		StartedAt:   startedAt,
		EndedAt:     endedAt,
		OK:          okCount,
		Changed:     changedCount,
		Failed:      failedCount,
		Unreachable: unreachableCount,
		Error:       errMsg,
	}

	client := s.notifyClient
	if client == nil {
		client = newNotificationHTTPClient()
	}

	var chWg sync.WaitGroup
	for _, ch := range channels {
		ch := ch
		chWg.Add(1)
		go func() {
			defer chWg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), notificationHTTPTimeout)
			defer cancel()
			if err := sendChannelNotification(ctx, client, ch, ev, time.Now()); err != nil {
				log.Printf("notify channel %d (%s) for task %d: %v", ch.ID, ch.Kind, task.ID, err)
			}
		}()
	}
	chWg.Wait()
}

func shouldNotifyTaskResult(policy, status string, changed int) bool {
	switch policy {
	case store.NotifyPolicyNone:
		return false
	case store.NotifyPolicyOnFailure:
		return status != "success"
	case store.NotifyPolicyOnChangeOrFailure:
		return status != "success" || changed > 0
	case store.NotifyPolicyAlways:
		return true
	default:
		return status != "success"
	}
}

func formatSecurityAuditTargetName(rawRef string, groupNames map[int64]string, projectNames map[string]string) string {
	ref, err := store.ParseSecurityAuditTargetRef(rawRef)
	if err != nil {
		return "安全体检"
	}
	base := "安全体检"
	switch ref.Scope {
	case store.SecurityAuditScopeAll:
		base = "安全体检 · 全部主机"
	case store.SecurityAuditScopeGroups:
		names := make([]string, 0, len(ref.GroupIDs))
		for _, gid := range ref.GroupIDs {
			if name := groupNames[gid]; name != "" {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			base = "安全体检 · 分组: " + strings.Join(names, ", ")
		} else {
			base = fmt.Sprintf("安全体检 · %d 个分组", len(ref.GroupIDs))
		}
	case store.SecurityAuditScopeHosts:
		base = fmt.Sprintf("安全体检 · %d 台主机", len(ref.HostIDs))
	}
	if ref.ReleaseID > 0 {
		return fmt.Sprintf("%s [只读方案版本 #%d]", base, ref.ReleaseID)
	}
	if ref.PlaybookID > 0 {
		pbName := projectNames[strconv.FormatInt(ref.PlaybookID, 10)]
		if pbName == "" {
			pbName = fmt.Sprintf("#%d", ref.PlaybookID)
		}
		return fmt.Sprintf("%s [自定义剧本: %s]", base, pbName)
	}
	return base
}

func (s *projectAutomationService) submitScheduledSecurityAudit(task store.ScheduledTask, now time.Time) (int64, error) {
	ref, err := store.ParseSecurityAuditTargetRef(task.TargetRef)
	if err != nil {
		errText := truncateRunes(err.Error(), maxNotificationErrRunes)
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", errText)
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}
	hostIDs, targetSummary, err := s.store.ResolveSecurityAuditHostIDs(ref)
	if ref.ReleaseID > 0 && (err != nil || len(hostIDs) == 0) {
		blocked := fmt.Errorf("只读体检版本 #%d 的资产范围无效，请核对目标和数量上限", ref.ReleaseID)
		s.finalizeScheduledSecurityAudit(task, "只读体检", nil, blocked, now)
		return 0, blocked
	}
	if err != nil {
		errText := truncateRunes(err.Error(), maxNotificationErrRunes)
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", errText)
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}
	if len(hostIDs) == 0 {
		err := errors.New("所选目标范围内暂无可体检主机")
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", err.Error())
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}
	runFn := s.runSecurityAudit
	if runFn == nil && s.app != nil && s.app.sdk != nil {
		runFn = func(runCtx context.Context, ids []int64, opts sdk.SecurityAuditOptions, onProgress func(securityaudit.Progress)) (*securityaudit.Report, error) {
			return s.app.sdk.RunSecurityAudit(runCtx, ids, opts, onProgress)
		}
	}
	if runFn == nil {
		err := errors.New("security audit runner is unavailable")
		_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "failed", err.Error())
		s.emitScheduledUpdated(task.ID, 0, "failed")
		return 0, err
	}

	s.setScheduledTaskActive(task.ID, true)
	_ = s.store.UpdateScheduledTaskRunResult(task.ID, now.Unix(), 0, "running", "")
	s.emitScheduledUpdated(task.ID, 0, "running")

	runCtx := s.ctx
	if runCtx == nil {
		runCtx = context.Background()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.setScheduledTaskActive(task.ID, false)

		opts := sdk.SecurityAuditOptions{
			TriggerSource:     "schedule",
			ScheduledTaskID:   task.ID,
			ScheduledTaskName: task.Name,
			TargetSummary:     targetSummary,
			PlaybookID:        ref.PlaybookID,
			ReleaseID:         ref.ReleaseID,
		}
		report, runErr := runFn(runCtx, hostIDs, opts, func(p securityaudit.Progress) {
			if s.app != nil {
				s.app.emitEvent("security:progress", p)
			}
		})
		if ref.ReleaseID > 0 && runErr != nil {
			targetSummary = fmt.Sprintf("只读体检版本 #%d", ref.ReleaseID)
			// Never forward an underlying plugin, SSH, storage or schema error.
			runErr = fmt.Errorf("只读体检版本 #%d 运行失败，请检查版本、依赖授权及资产配置", ref.ReleaseID)
		}
		s.finalizeScheduledSecurityAudit(task, targetSummary, report, runErr, now)
	}()
	return 0, nil
}

func shouldNotifySecurityAudit(policy string, report *securityaudit.Report, runErr error) bool {
	// 通知触发条件保持原有范围：未能评分、部分完成或已确认高风险标注不额外扩大外发。
	hasHighOrUnreachable := runErr != nil || report == nil || report.UnreachableHosts > 0 || report.HighCount > 0
	hasMedium := report != nil && report.MediumCount > 0
	switch policy {
	case store.NotifyPolicyNone:
		return false
	case store.NotifyPolicyOnFailure:
		return hasHighOrUnreachable
	case store.NotifyPolicyOnChangeOrFailure:
		return hasHighOrUnreachable || hasMedium
	case store.NotifyPolicyAlways:
		return true
	default:
		return hasHighOrUnreachable
	}
}

// securityAuditKnownRiskText 在失败或未能评分时保留已确认的高/中危风险说明。
func securityAuditKnownRiskText(scoreUnavailable bool, report *securityaudit.Report) string {
	if scoreUnavailable {
		return fmt.Sprintf("已知风险: 高危 %d · 中危 %d", report.HighCount, report.MediumCount)
	}
	return fmt.Sprintf("高危 %d · 中危 %d", report.HighCount, report.MediumCount)
}

func securityAuditNotificationSummary(report *securityaudit.Report, scoreUnavailable bool, scoredHosts int) string {
	parts := []string{
		securityScoreText(scoreUnavailable, report.AverageScore, scoredHosts, report.TotalHosts),
		securityAuditKnownRiskText(scoreUnavailable, report),
		fmt.Sprintf("已扫描 %d/%d 台", report.ScannedHosts, report.TotalHosts),
	}
	if report.UnreachableHosts > 0 {
		parts = append(parts, fmt.Sprintf("不可达 %d/%d 台", report.UnreachableHosts, report.TotalHosts))
	}
	if report.Status == securityaudit.ReportStatusPartial && !scoreUnavailable && report.UnreachableHosts == 0 {
		parts = append(parts, "部分完成")
	}
	return strings.Join(parts, " · ")
}

func securityAuditErrorSummary(runErr error, report *securityaudit.Report) string {
	base := truncateRunes(runErr.Error(), maxNotificationErrRunes)
	if report == nil {
		return base
	}
	scoreUnavailable, scoredHosts := resolveSecurityScore(report.ScoreUnavailable, report.ScoredHosts, report.ScannedHosts)
	note := securityAuditNotificationSummary(report, scoreUnavailable, scoredHosts)
	if base == "" {
		return truncateRunes(note, maxNotificationErrRunes)
	}
	limit := maxNotificationErrRunes - utf8.RuneCountInString(note) - 3
	if limit < 20 {
		limit = 20
	}
	return truncateRunes(base, limit) + " · " + note
}

func (s *projectAutomationService) finalizeScheduledSecurityAudit(
	task store.ScheduledTask,
	targetSummary string,
	report *securityaudit.Report,
	runErr error,
	submittedAt time.Time,
) {
	status := "success"
	errMsg := ""
	var reportID int64
	runAt := submittedAt.Unix()
	startedAt := submittedAt.Format(time.RFC3339)
	endedAt := time.Now().Format(time.RFC3339)

	if report != nil {
		reportID = report.ID
		if !report.StartedAt.IsZero() {
			runAt = report.StartedAt.Unix()
			startedAt = report.StartedAt.Format(time.RFC3339)
		}
		if !report.EndedAt.IsZero() {
			endedAt = report.EndedAt.Format(time.RFC3339)
		}
		if report.TargetSummary != "" {
			targetSummary = report.TargetSummary
		}
	}

	var scoreUnavailable bool
	var scoredHosts int
	if report != nil {
		scoreUnavailable, scoredHosts = resolveSecurityScore(report.ScoreUnavailable, report.ScoredHosts, report.ScannedHosts)
	}

	switch {
	case runErr != nil:
		status = "failed"
		errMsg = securityAuditErrorSummary(runErr, report)
	case report == nil:
		status = "failed"
		errMsg = "安全体检未生成报告"
	case report.ReleaseID > 0 && report.Status == securityaudit.ReportStatusCompleted && report.ScannedHosts > 0 && scoreUnavailable:
		// The read-only runner marks this combination only when no checks apply.
		status = "success"
		errMsg = "无适用检查项，未评分"
	case report.Status == securityaudit.ReportStatusFailed || report.Status == securityaudit.ReportStatusPartial ||
		report.ScannedHosts == 0 || report.UnreachableHosts > 0 || scoreUnavailable:
		status = "failed"
		errMsg = securityAuditNotificationSummary(report, scoreUnavailable, scoredHosts)
	case report.HighCount > 0:
		status = "risk"
		errMsg = fmt.Sprintf("发现 %d 项高危风险 · %s · 中危 %d",
			report.HighCount, securityScoreText(false, report.AverageScore, scoredHosts, report.TotalHosts), report.MediumCount)
	default:
		status = "success"
	}

	if err := s.store.UpdateScheduledTaskRunResult(task.ID, runAt, reportID, status, errMsg); err != nil {
		log.Printf("update scheduled security audit task %d result: %v", task.ID, err)
	}
	s.emitScheduledUpdated(task.ID, reportID, status)
	if s.app != nil && reportID > 0 {
		s.app.emitEvent("security:updated", map[string]any{"report_id": reportID})
	}

	if !shouldNotifySecurityAudit(task.NotifyPolicy, report, runErr) {
		return
	}

	var secSummary *SecurityNotificationSummary
	summaryText := errMsg
	var unreachable int
	var failed int
	if report != nil {
		unreachable = report.UnreachableHosts
		failed = report.HighCount
		secSummary = &SecurityNotificationSummary{
			ScoreUnavailable: scoreUnavailable,
			ScoredHosts:      scoredHosts,
			AverageScore:     report.AverageScore,
			TotalHosts:       report.TotalHosts,
			ScannedHosts:     report.ScannedHosts,
			UnreachableHosts: report.UnreachableHosts,
			HighCount:        report.HighCount,
			MediumCount:      report.MediumCount,
			LowCount:         report.LowCount,
			TopRisks:         report.TopRisks,
		}
		summaryText = securityAuditNotificationSummary(report, scoreUnavailable, scoredHosts)
		if report.ReleaseID > 0 {
			secSummary.ReleaseID = report.ReleaseID
			secSummary.TopRisks = nil
			targetSummary = fmt.Sprintf("只读体检版本 #%d · %d 台", report.ReleaseID, report.TotalHosts)
		}
	}

	if task.NotifyDesktop {
		dispatchDesktopNotification(s.app, DesktopNotificationPayload{
			TaskID:      task.ID,
			TaskName:    task.Name,
			TargetName:  targetSummary,
			ExecutionID: reportID,
			Status:      status,
			SummaryText: summaryText,
			Error:       errMsg,
			Timestamp:   endedAt,
		})
	}

	channels, err := s.store.ListEnabledChannelsForTask(task.ID)
	if err != nil {
		log.Printf("list channels for scheduled security audit task %d: %v", task.ID, err)
		return
	}
	if len(channels) == 0 {
		return
	}

	ev := NotificationEvent{
		Event:           "security_audit_completed",
		TaskID:          task.ID,
		TaskName:        task.Name,
		TargetType:      store.TargetTypeSecurityAudit,
		TargetName:      targetSummary,
		ExecutionID:     reportID,
		Status:          status,
		StartedAt:       startedAt,
		EndedAt:         endedAt,
		Failed:          failed,
		Unreachable:     unreachable,
		SecuritySummary: secSummary,
		Error:           errMsg,
	}

	client := s.notifyClient
	if client == nil {
		client = newNotificationHTTPClient()
	}
	var chWg sync.WaitGroup
	for _, ch := range channels {
		ch := ch
		chWg.Add(1)
		go func() {
			defer chWg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), notificationHTTPTimeout)
			defer cancel()
			if err := sendChannelNotification(ctx, client, ch, ev, time.Now()); err != nil {
				log.Printf("notify channel %d (%s) for security audit task %d: %v", ch.ID, ch.Kind, task.ID, err)
			}
		}()
	}
	chWg.Wait()
}

func (s *projectAutomationService) emitScheduledUpdated(taskID, execID int64, status string) {
	if s.app == nil {
		return
	}
	s.app.emitEvent("scheduled:updated", map[string]any{
		"task_id":      taskID,
		"execution_id": execID,
		"status":       status,
	})
}
