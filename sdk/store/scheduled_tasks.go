package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/sdk/cron"
	"gopkg.in/yaml.v3"
)

const (
	TargetTypePlaybook      = "playbook"
	TargetTypeSecurityAudit = "security_audit"

	SecurityAuditScopeAll    = "all"
	SecurityAuditScopeGroups = "groups"
	SecurityAuditScopeHosts  = "hosts"

	MaxSecurityAuditTargets = 32

	MisfirePolicySkip    = "skip"
	MisfirePolicyRunOnce = "run_once"

	NotifyPolicyNone              = "none"
	NotifyPolicyOnFailure         = "on_failure"
	NotifyPolicyOnChangeOrFailure = "on_change_or_failure"
	NotifyPolicyAlways            = "always"
)

// SecurityAuditTargetRef 描述定时安全体检任务的目标主机范围与可选自定义巡检剧本 ID 或已发布方案版本 ID。
type SecurityAuditTargetRef struct {
	Scope      string  `json:"scope"`
	GroupIDs   []int64 `json:"group_ids,omitempty"`
	HostIDs    []int64 `json:"host_ids,omitempty"`
	PlaybookID int64   `json:"playbook_id,omitempty"`
	ReleaseID  int64   `json:"release_id,omitempty"`
}

// ParseSecurityAuditTargetRef 解析并校验安全体检目标范围 JSON。
func ParseSecurityAuditTargetRef(raw string) (SecurityAuditTargetRef, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return SecurityAuditTargetRef{}, errors.New("security audit target scope is required")
	}
	var ref SecurityAuditTargetRef
	if err := json.Unmarshal([]byte(trimmed), &ref); err != nil {
		return SecurityAuditTargetRef{}, fmt.Errorf("invalid security audit target_ref: %w", err)
	}
	if ref.PlaybookID < 0 {
		return SecurityAuditTargetRef{}, errors.New("invalid security audit playbook_id")
	}
	if ref.ReleaseID < 0 {
		return SecurityAuditTargetRef{}, errors.New("invalid security audit release_id")
	}
	var probe struct {
		ReleaseID json.RawMessage `json:"release_id"`
	}
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return SecurityAuditTargetRef{}, fmt.Errorf("invalid security audit target_ref: %w", err)
	}
	if len(probe.ReleaseID) > 0 {
		var releaseID int64
		if err := json.Unmarshal(probe.ReleaseID, &releaseID); err != nil || releaseID <= 0 {
			return SecurityAuditTargetRef{}, errors.New("invalid security audit release_id")
		}
		ref.ReleaseID = releaseID
	}
	if ref.PlaybookID > 0 && ref.ReleaseID > 0 {
		return SecurityAuditTargetRef{}, errors.New("security audit playbook_id and release_id are mutually exclusive")
	}
	ref.Scope = strings.TrimSpace(strings.ToLower(ref.Scope))
	switch ref.Scope {
	case SecurityAuditScopeAll:
		ref.GroupIDs = nil
		ref.HostIDs = nil
	case SecurityAuditScopeGroups:
		ref.GroupIDs = normalizeUniquePositiveIDs(ref.GroupIDs)
		ref.HostIDs = nil
		if len(ref.GroupIDs) == 0 {
			return SecurityAuditTargetRef{}, errors.New("select at least one host group for security audit")
		}
	case SecurityAuditScopeHosts:
		ref.HostIDs = normalizeUniquePositiveIDs(ref.HostIDs)
		ref.GroupIDs = nil
		if len(ref.HostIDs) == 0 || len(ref.HostIDs) > MaxSecurityAuditTargets {
			return SecurityAuditTargetRef{}, fmt.Errorf("select between 1 and %d hosts for security audit", MaxSecurityAuditTargets)
		}
	default:
		return SecurityAuditTargetRef{}, fmt.Errorf("unsupported security audit scope %q", ref.Scope)
	}
	return ref, nil
}

// FormatSecurityAuditTargetRef 校验并规范化生成安全体检目标范围 JSON。
func FormatSecurityAuditTargetRef(ref SecurityAuditTargetRef) (string, error) {
	raw, err := json.Marshal(ref)
	if err != nil {
		return "", err
	}
	normalized, err := ParseSecurityAuditTargetRef(string(raw))
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func normalizeUniquePositiveIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

var (
	// ErrScheduledTaskNotFound 表示定时任务不存在。
	ErrScheduledTaskNotFound = errors.New("scheduled task not found")
	// ErrNotificationChannelNotFound 表示通知渠道不存在。
	ErrNotificationChannelNotFound = errors.New("notification channel not found")
)

// ScheduledTask 表示一条定时任务记录。
type ScheduledTask struct {
	ID              int64
	Name            string
	Enabled         bool
	CronExpr        string
	TargetType      string
	TargetRef       string
	CheckMode       bool
	ExtraVars       string
	MisfirePolicy   string
	NotifyPolicy    string
	NotifyDesktop   bool
	NextRun         int64
	LastRunAt       int64
	LastExecutionID int64
	LastStatus      string
	LastError       string
	ChannelIDs      []int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// NotificationChannelConfig 保存各类型通知渠道的加密配置载荷。
type NotificationChannelConfig struct {
	URL      string            `json:"url,omitempty"`
	Secret   string            `json:"secret,omitempty"`
	BotToken string            `json:"bot_token,omitempty"`
	ChatID   string            `json:"chat_id,omitempty"`
	BaseURL  string            `json:"base_url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
}

// NotificationChannel 表示一条通知渠道记录（Config 为解密后的内部结构，禁止直接暴露给前端）。
type NotificationChannel struct {
	ID        int64
	Name      string
	Kind      string
	Enabled   bool
	Config    NotificationChannelConfig
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ParseExtraVarsYAML 校验并解析运行时变量（仅允许单个 YAML/JSON 映射，最大 1 MiB）。
func ParseExtraVarsYAML(value string) (map[string]any, error) {
	if len(value) > 1<<20 {
		return nil, errors.New("run variables exceed 1 MiB")
	}
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var variables map[string]any
	decoder := yaml.NewDecoder(strings.NewReader(value))
	var extra yaml.Node
	if decoder.Decode(&variables) != nil || variables == nil || decoder.Decode(&extra) != io.EOF {
		return nil, errors.New("run variables must contain a single YAML or JSON mapping")
	}
	return variables, nil
}

// ValidateWebhookURL 校验通知渠道 Webhook URL：仅允许 https:// 或本机回环 http://。
func ValidateWebhookURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("webhook URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid webhook URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return errors.New("webhook URL must include a host")
	}
	if scheme == "https" {
		return nil
	}
	if scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1") {
		return nil
	}
	return errors.New("webhook URL must use https:// (http:// is only allowed for localhost/127.0.0.1/::1)")
}

// MaskWebhookURL 对 Webhook URL 的查询参数与末端路径密钥做脱敏展示。
func MaskWebhookURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "***"
	}
	uCopy := *u
	uCopy.User = nil
	uCopy.Fragment = ""
	if u.RawQuery != "" {
		uCopy.RawQuery = ""
		return uCopy.String() + "?***"
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	if p == "" || p == "/" {
		uCopy.RawPath = ""
		uCopy.Path = "/***"
		return uCopy.String()
	}
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		uCopy.RawPath = ""
		uCopy.Path = p[:idx+1] + "***"
		return uCopy.String()
	}
	uCopy.RawPath = ""
	uCopy.Path = "/***"
	return uCopy.String()
}

func normalizeScheduledTask(task *ScheduledTask) (*cron.Schedule, []int64, error) {
	if task == nil {
		return nil, nil, errors.New("scheduled task is required")
	}
	name := strings.TrimSpace(task.Name)
	if name == "" || len([]rune(name)) > 120 {
		return nil, nil, errors.New("task name must be between 1 and 120 characters")
	}
	task.Name = name

	if strings.TrimSpace(task.TargetType) == "" {
		task.TargetType = TargetTypePlaybook
	}
	switch task.TargetType {
	case TargetTypePlaybook:
		projectID, err := strconv.ParseInt(strings.TrimSpace(task.TargetRef), 10, 64)
		if err != nil || projectID <= 0 {
			return nil, nil, errors.New("valid playbook project is required")
		}
		task.TargetRef = strconv.FormatInt(projectID, 10)
	case TargetTypeSecurityAudit:
		ref, err := ParseSecurityAuditTargetRef(task.TargetRef)
		if err != nil {
			return nil, nil, err
		}
		formatted, err := FormatSecurityAuditTargetRef(ref)
		if err != nil {
			return nil, nil, err
		}
		task.TargetRef = formatted
		task.CheckMode = false
		task.ExtraVars = ""
	default:
		return nil, nil, fmt.Errorf("unsupported target type %q", task.TargetType)
	}

	sched, err := cron.Parse(task.CronExpr)
	if err != nil {
		return nil, nil, err
	}
	task.CronExpr = sched.String()

	if _, err := ParseExtraVarsYAML(task.ExtraVars); err != nil {
		return nil, nil, err
	}

	if strings.TrimSpace(task.MisfirePolicy) == "" {
		task.MisfirePolicy = MisfirePolicySkip
	}
	switch task.MisfirePolicy {
	case MisfirePolicySkip, MisfirePolicyRunOnce:
	default:
		return nil, nil, fmt.Errorf("invalid misfire policy %q", task.MisfirePolicy)
	}

	if strings.TrimSpace(task.NotifyPolicy) == "" {
		task.NotifyPolicy = NotifyPolicyOnFailure
	}
	switch task.NotifyPolicy {
	case NotifyPolicyNone, NotifyPolicyOnFailure, NotifyPolicyOnChangeOrFailure, NotifyPolicyAlways:
	default:
		return nil, nil, fmt.Errorf("invalid notify policy %q", task.NotifyPolicy)
	}

	channelIDs := make([]int64, 0, len(task.ChannelIDs))
	seen := make(map[int64]bool, len(task.ChannelIDs))
	for _, cid := range task.ChannelIDs {
		if cid > 0 && !seen[cid] {
			seen[cid] = true
			channelIDs = append(channelIDs, cid)
		}
	}
	return sched, channelIDs, nil
}

func (s *Store) verifyTaskTargetAndChannelsTx(tx *sql.Tx, targetType, targetRef string, channelIDs []int64) error {
	switch targetType {
	case TargetTypePlaybook:
		projectID, err := strconv.ParseInt(targetRef, 10, 64)
		if err != nil || projectID <= 0 {
			return errors.New("valid playbook project is required")
		}
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE id=? AND audit_protocol=0)`, projectID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrProjectNotFound
		}
	case TargetTypeSecurityAudit:
		ref, err := ParseSecurityAuditTargetRef(targetRef)
		if err != nil {
			return err
		}
		switch ref.Scope {
		case SecurityAuditScopeGroups:
			validGroups := 0
			for _, gid := range ref.GroupIDs {
				var gExists bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM groups WHERE id=?)`, gid).Scan(&gExists); err != nil {
					return err
				}
				if gExists {
					validGroups++
				}
			}
			if validGroups == 0 {
				return ErrGroupNotFound
			}
		case SecurityAuditScopeHosts:
			for _, hid := range ref.HostIDs {
				var hExists bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM hosts WHERE id=?)`, hid).Scan(&hExists); err != nil {
					return err
				}
				if !hExists {
					return fmt.Errorf("%w: %d", ErrHostNotFound, hid)
				}
			}
		}
		if ref.PlaybookID > 0 {
			var pExists bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE id=? AND audit_protocol=0)`, ref.PlaybookID).Scan(&pExists); err != nil {
				return err
			}
			if !pExists {
				return ErrProjectNotFound
			}
		}
		if ref.ReleaseID > 0 {
			var rExists bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM audit_plan_releases WHERE id=?)`, ref.ReleaseID).Scan(&rExists); err != nil {
				return err
			}
			if !rExists {
				return fmt.Errorf("%w: %d", ErrAuditPlanReleaseNotFound, ref.ReleaseID)
			}
		}
	default:
		return fmt.Errorf("unsupported target type %q", targetType)
	}
	for _, cid := range channelIDs {
		var chExists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM notification_channels WHERE id=?)`, cid).Scan(&chExists); err != nil {
			return err
		}
		if !chExists {
			return fmt.Errorf("%w: %d", ErrNotificationChannelNotFound, cid)
		}
	}
	return nil
}

// ResolveSecurityAuditHostIDs 根据安全体检目标范围解析去重后的主机 ID 列表（最多 32 台）与目标摘要文本。
func (s *Store) ResolveSecurityAuditHostIDs(ref SecurityAuditTargetRef) ([]int64, string, error) {
	normalized, err := FormatSecurityAuditTargetRef(ref)
	if err != nil {
		return nil, "", err
	}
	ref, err = ParseSecurityAuditTargetRef(normalized)
	if err != nil {
		return nil, "", err
	}

	// A published run must never report a silently truncated asset scope.
	limit := MaxSecurityAuditTargets
	if ref.ReleaseID > 0 {
		limit++
	}
	switch ref.Scope {
	case SecurityAuditScopeAll:
		rows, err := s.db.Query(`SELECT id FROM hosts ORDER BY id ASC LIMIT ?`, limit)
		if err != nil {
			return nil, "", err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, "", err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return nil, "", err
		}
		if len(ids) > MaxSecurityAuditTargets {
			return nil, "", fmt.Errorf("select at most %d assets for a published audit", MaxSecurityAuditTargets)
		}
		var totalCount int
		_ = s.db.QueryRow(`SELECT COUNT(1) FROM hosts`).Scan(&totalCount)
		summary := fmt.Sprintf("全部主机 (%d 台)", len(ids))
		if totalCount > MaxSecurityAuditTargets {
			summary = fmt.Sprintf("全部主机 (取前 %d/%d 台)", len(ids), totalCount)
		}
		return ids, summary, nil

	case SecurityAuditScopeGroups:
		var groupNames []string
		for _, gid := range ref.GroupIDs {
			var gName string
			if err := s.db.QueryRow(`SELECT name FROM groups WHERE id=?`, gid).Scan(&gName); err == nil && gName != "" {
				groupNames = append(groupNames, gName)
			}
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(ref.GroupIDs)), ",")
		args := make([]any, 0, len(ref.GroupIDs)+1)
		for _, gid := range ref.GroupIDs {
			args = append(args, gid)
		}
		args = append(args, limit)
		rows, err := s.db.Query(
			`SELECT DISTINCT hg.host_id FROM host_groups hg
			JOIN hosts h ON h.id = hg.host_id
			WHERE hg.group_id IN (`+placeholders+`)
			ORDER BY hg.host_id ASC LIMIT ?`,
			args...,
		)
		if err != nil {
			return nil, "", err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, "", err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return nil, "", err
		}
		if len(ids) > MaxSecurityAuditTargets {
			return nil, "", fmt.Errorf("select at most %d assets for a published audit", MaxSecurityAuditTargets)
		}
		groupLabel := strings.Join(groupNames, ", ")
		if groupLabel == "" {
			groupLabel = fmt.Sprintf("%d 个分组", len(ref.GroupIDs))
		}
		return ids, fmt.Sprintf("分组: %s (%d 台)", groupLabel, len(ids)), nil

	case SecurityAuditScopeHosts:
		placeholders := strings.TrimRight(strings.Repeat("?,", len(ref.HostIDs)), ",")
		args := make([]any, 0, len(ref.HostIDs))
		for _, hid := range ref.HostIDs {
			args = append(args, hid)
		}
		rows, err := s.db.Query(
			`SELECT id FROM hosts WHERE id IN (`+placeholders+`) ORDER BY id ASC`,
			args...,
		)
		if err != nil {
			return nil, "", err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, "", err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return nil, "", err
		}
		if ref.ReleaseID > 0 && len(ids) != len(ref.HostIDs) {
			return nil, "", errors.New("selected audit assets no longer exist")
		}
		return ids, fmt.Sprintf("指定 %d 台主机", len(ids)), nil

	default:
		return nil, "", fmt.Errorf("unsupported security audit scope %q", ref.Scope)
	}
}

// CreateScheduledTask 创建定时任务并计算首次触发时间。
func (s *Store) CreateScheduledTask(task *ScheduledTask, now time.Time) (int64, error) {
	sched, channelIDs, err := normalizeScheduledTask(task)
	if err != nil {
		return 0, err
	}

	var nextRun int64
	if task.Enabled {
		next, err := sched.Next(now)
		if err != nil {
			return 0, err
		}
		nextRun = next.Unix()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if err := s.verifyTaskTargetAndChannelsTx(tx, task.TargetType, task.TargetRef, channelIDs); err != nil {
		return 0, err
	}

	res, err := tx.Exec(
		`INSERT INTO scheduled_tasks (
			name, enabled, cron_expr, target_type, target_ref, check_mode, extra_vars,
			misfire_policy, notify_policy, notify_desktop, next_run
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.Name, boolToInt(task.Enabled), task.CronExpr, task.TargetType, task.TargetRef,
		boolToInt(task.CheckMode), task.ExtraVars, task.MisfirePolicy, task.NotifyPolicy,
		boolToInt(task.NotifyDesktop), nextRun,
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, cid := range channelIDs {
		if _, err := tx.Exec(`INSERT INTO scheduled_task_channels (task_id, channel_id) VALUES (?, ?)`, id, cid); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// UpdateScheduledTask 更新定时任务配置与关联通知渠道（保留最近执行状态元数据）。
func (s *Store) UpdateScheduledTask(id int64, task *ScheduledTask, now time.Time) error {
	sched, channelIDs, err := normalizeScheduledTask(task)
	if err != nil {
		return err
	}

	var nextRun int64
	if task.Enabled {
		next, err := sched.Next(now)
		if err != nil {
			return err
		}
		nextRun = next.Unix()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := s.verifyTaskTargetAndChannelsTx(tx, task.TargetType, task.TargetRef, channelIDs); err != nil {
		return err
	}

	res, err := tx.Exec(
		`UPDATE scheduled_tasks SET
			name=?, enabled=?, cron_expr=?, target_type=?, target_ref=?, check_mode=?,
			extra_vars=?, misfire_policy=?, notify_policy=?, notify_desktop=?, next_run=?,
			updated_at=CURRENT_TIMESTAMP
		WHERE id=?`,
		task.Name, boolToInt(task.Enabled), task.CronExpr, task.TargetType, task.TargetRef,
		boolToInt(task.CheckMode), task.ExtraVars, task.MisfirePolicy, task.NotifyPolicy,
		boolToInt(task.NotifyDesktop), nextRun, id,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrScheduledTaskNotFound
	}
	if _, err := tx.Exec(`DELETE FROM scheduled_task_channels WHERE task_id=?`, id); err != nil {
		return err
	}
	for _, cid := range channelIDs {
		if _, err := tx.Exec(`INSERT INTO scheduled_task_channels (task_id, channel_id) VALUES (?, ?)`, id, cid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ToggleScheduledTask 启用或暂停定时任务，并在启用时重新计算下次触发时间。
func (s *Store) ToggleScheduledTask(id int64, enabled bool, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var cronExpr string
	err := s.db.QueryRow(`SELECT cron_expr FROM scheduled_tasks WHERE id=? AND `+normalScheduledTaskTarget, id).Scan(&cronExpr)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrScheduledTaskNotFound
	}
	if err != nil {
		return err
	}
	var nextRun int64
	if enabled {
		sched, err := cron.Parse(cronExpr)
		if err != nil {
			return err
		}
		next, err := sched.Next(now)
		if err != nil {
			return err
		}
		nextRun = next.Unix()
	}
	_, err = s.db.Exec(
		`UPDATE scheduled_tasks SET enabled=?, next_run=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		boolToInt(enabled), nextRun, id,
	)
	return err
}

// DeleteScheduledTask 删除定时任务及其渠道关联关系。
func (s *Store) DeleteScheduledTask(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM scheduled_task_channels WHERE task_id=?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM scheduled_tasks WHERE id=?`, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrScheduledTaskNotFound
	}
	return tx.Commit()
}

const scheduledTaskColumns = `id, name, enabled, cron_expr, target_type, target_ref, check_mode, extra_vars,
	misfire_policy, notify_policy, notify_desktop, next_run, last_run_at, last_execution_id, last_status, last_error,
	created_at, updated_at`

// normalScheduledTaskTarget hides tasks targeting read-only audit plans from ordinary scheduling paths.
const normalScheduledTaskTarget = `(target_type <> 'playbook' OR EXISTS (
	SELECT 1 FROM projects p WHERE p.id = CAST(scheduled_tasks.target_ref AS INTEGER) AND p.audit_protocol = 0
))`

func scanScheduledTask(row interface{ Scan(...any) error }) (ScheduledTask, error) {
	var t ScheduledTask
	var enabledInt, checkInt, desktopInt int
	err := row.Scan(
		&t.ID, &t.Name, &enabledInt, &t.CronExpr, &t.TargetType, &t.TargetRef,
		&checkInt, &t.ExtraVars, &t.MisfirePolicy, &t.NotifyPolicy, &desktopInt,
		&t.NextRun, &t.LastRunAt, &t.LastExecutionID, &t.LastStatus, &t.LastError,
		&t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return ScheduledTask{}, err
	}
	t.Enabled = enabledInt != 0
	t.CheckMode = checkInt != 0
	t.NotifyDesktop = desktopInt != 0
	return t, nil
}

func (s *Store) attachChannelIDs(tasks []ScheduledTask) error {
	if len(tasks) == 0 {
		return nil
	}
	rows, err := s.db.Query(`SELECT task_id, channel_id FROM scheduled_task_channels ORDER BY task_id, channel_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	mapping := make(map[int64][]int64)
	for rows.Next() {
		var tid, cid int64
		if err := rows.Scan(&tid, &cid); err != nil {
			return err
		}
		mapping[tid] = append(mapping[tid], cid)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range tasks {
		tasks[i].ChannelIDs = slices.Clone(mapping[tasks[i].ID])
		if tasks[i].ChannelIDs == nil {
			tasks[i].ChannelIDs = []int64{}
		}
	}
	return nil
}

// GetScheduledTask 读取单条定时任务及其关联通知渠道 ID。
func (s *Store) GetScheduledTask(id int64) (*ScheduledTask, error) {
	t, err := scanScheduledTask(s.db.QueryRow(`SELECT `+scheduledTaskColumns+` FROM scheduled_tasks WHERE id=? AND `+normalScheduledTaskTarget, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScheduledTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []ScheduledTask{t}
	if err := s.attachChannelIDs(list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// ListScheduledTasks 列出全部定时任务。
func (s *Store) ListScheduledTasks() ([]ScheduledTask, error) {
	rows, err := s.db.Query(`SELECT ` + scheduledTaskColumns + ` FROM scheduled_tasks WHERE ` + normalScheduledTaskTarget + ` ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []ScheduledTask
	for rows.Next() {
		t, err := scanScheduledTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachChannelIDs(tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

// ListProjectScheduledTasks 列出绑定到指定剧本项目的定时任务。
func (s *Store) ListProjectScheduledTasks(projectID int64) ([]ScheduledTask, error) {
	rows, err := s.db.Query(
		`SELECT `+scheduledTaskColumns+` FROM scheduled_tasks WHERE target_type=? AND target_ref=? AND `+normalScheduledTaskTarget+` ORDER BY id DESC`,
		TargetTypePlaybook, strconv.FormatInt(projectID, 10),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []ScheduledTask
	for rows.Next() {
		t, err := scanScheduledTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachChannelIDs(tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

// DueScheduledTasks 查询当前时刻已到期的启用定时任务。
func (s *Store) DueScheduledTasks(now time.Time) ([]ScheduledTask, error) {
	rows, err := s.db.Query(
		`SELECT `+scheduledTaskColumns+` FROM scheduled_tasks
		WHERE enabled=1 AND next_run > 0 AND next_run <= ? AND `+normalScheduledTaskTarget+`
		ORDER BY next_run ASC, id ASC LIMIT 32`,
		now.Unix(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []ScheduledTask
	for rows.Next() {
		t, err := scanScheduledTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tasks, nil
}

// ClaimScheduledTask 通过乐观锁原子认领一次触发并推进 next_run。
func (s *Store) ClaimScheduledTask(id int64, expectedNextRun, newNextRun int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(
		`UPDATE scheduled_tasks SET next_run=?, updated_at=CURRENT_TIMESTAMP WHERE id=? AND enabled=1 AND next_run=? AND `+normalScheduledTaskTarget,
		newNextRun, id, expectedNextRun,
	)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	return count == 1, err
}

// UpdateScheduledTaskRunResult 回写定时任务的最近执行时间、关联执行 ID 与状态摘要。
func (s *Store) UpdateScheduledTaskRunResult(id int64, runAt, execID int64, status, lastError string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`UPDATE scheduled_tasks SET
			last_run_at=CASE WHEN ?>0 THEN ? ELSE last_run_at END,
			last_execution_id=CASE WHEN ?>0 THEN ? ELSE last_execution_id END,
			last_status=?, last_error=?, updated_at=CURRENT_TIMESTAMP
		WHERE id=?`,
		runAt, runAt, execID, execID, status, lastError, id,
	)
	return err
}

// StartupNormalizeScheduledTasks 在调度器启动时根据 misfire_policy 规范化已到期的任务。
func (s *Store) StartupNormalizeScheduledTasks(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT id, cron_expr, misfire_policy, next_run FROM scheduled_tasks WHERE enabled=1 AND ` + normalScheduledTaskTarget)
	if err != nil {
		return err
	}
	type item struct {
		id     int64
		expr   string
		policy string
		next   int64
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.expr, &it.policy, &it.next); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	nowUnix := now.Unix()
	for _, it := range items {
		// 对 next_run==0 或错过触发且策略为 skip 的任务，直接推进到下一个未来触发时刻。
		if it.next <= 0 || (it.next <= nowUnix && it.policy != MisfirePolicyRunOnce) {
			sched, err := cron.Parse(it.expr)
			if err != nil {
				continue
			}
			nextTime, err := sched.Next(now)
			if err != nil {
				continue
			}
			if _, err := s.db.Exec(
				`UPDATE scheduled_tasks SET next_run=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
				nextTime.Unix(), it.id,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

// MigrateLegacyProjectSchedules 幂等将旧版 project_automation 固定间隔定时迁移到 scheduled_tasks。
func (s *Store) MigrateLegacyProjectSchedules(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`
		SELECT pa.project_id, pa.interval_seconds, pa.check_mode, p.name
		FROM project_automation pa
		JOIN projects p ON p.id = pa.project_id
		WHERE p.audit_protocol = 0 AND pa.interval_seconds > 0
		ORDER BY pa.project_id ASC
	`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		projectID int64
		interval  int64
		checkMode int
		name      string
	}
	var legacy []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.projectID, &r.interval, &r.checkMode, &r.name); err != nil {
			rows.Close()
			return err
		}
		legacy = append(legacy, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, r := range legacy {
		expr := cron.IntervalToCron(r.interval)
		sched, err := cron.Parse(expr)
		if err != nil {
			return err
		}
		next, err := sched.Next(now)
		if err != nil {
			return err
		}
		taskName := r.name + " (迁移定时)"
		if _, err := tx.Exec(
			`INSERT INTO scheduled_tasks (
				name, enabled, cron_expr, target_type, target_ref, check_mode, extra_vars,
				misfire_policy, notify_policy, notify_desktop, next_run
			) VALUES (?, 1, ?, ?, ?, ?, '', ?, ?, 1, ?)`,
			taskName, sched.String(), TargetTypePlaybook, strconv.FormatInt(r.projectID, 10),
			r.checkMode, MisfirePolicySkip, NotifyPolicyOnFailure, next.Unix(),
		); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`UPDATE project_automation SET interval_seconds=0, next_run=0 WHERE project_id=?`,
			r.projectID,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func validateChannelInput(kind string, cfg *NotificationChannelConfig) error {
	switch kind {
	case "feishu", "dingtalk", "wecom", "slack", "discord", "custom":
		if err := ValidateWebhookURL(cfg.URL); err != nil {
			return err
		}
		cfg.URL = strings.TrimSpace(cfg.URL)
		if kind == "custom" && len(cfg.Headers) > 0 {
			cleaned := make(map[string]string, len(cfg.Headers))
			for k, v := range cfg.Headers {
				hk := strings.TrimSpace(k)
				if hk == "" || strings.ContainsAny(hk, "\r\n:") {
					return fmt.Errorf("invalid header name %q", k)
				}
				if strings.ContainsAny(v, "\r\n") {
					return fmt.Errorf("invalid header value for %q", hk)
				}
				cleaned[hk] = v
			}
			cfg.Headers = cleaned
		}
	case "telegram":
		cfg.BotToken = strings.TrimSpace(cfg.BotToken)
		cfg.ChatID = strings.TrimSpace(cfg.ChatID)
		cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
		if cfg.BotToken == "" {
			return errors.New("telegram bot_token is required")
		}
		if cfg.ChatID == "" {
			return errors.New("telegram chat_id is required")
		}
		if cfg.BaseURL != "" {
			if err := ValidateWebhookURL(cfg.BaseURL); err != nil {
				return fmt.Errorf("telegram base_url: %w", err)
			}
		}
	default:
		return fmt.Errorf("unsupported notification channel kind %q", kind)
	}
	return nil
}

// CreateNotificationChannel 加密保存一条新的通知渠道配置。
func (s *Store) CreateNotificationChannel(ch *NotificationChannel) (int64, error) {
	if ch == nil {
		return 0, errors.New("notification channel is required")
	}
	name := strings.TrimSpace(ch.Name)
	if name == "" || len([]rune(name)) > 80 {
		return 0, errors.New("channel name must be between 1 and 80 characters")
	}
	kind := strings.TrimSpace(strings.ToLower(ch.Kind))
	cfg := ch.Config
	if err := validateChannelInput(kind, &cfg); err != nil {
		return 0, err
	}
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		return 0, err
	}
	sealed, err := s.seal(string(rawJSON))
	if err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(
		`INSERT INTO notification_channels (name, kind, enabled, config_sealed) VALUES (?, ?, ?, ?)`,
		name, kind, boolToInt(ch.Enabled), sealed,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateNotificationChannel 更新通知渠道；同类型下敏感字段留空则自动保留已有密文中的原值。
func (s *Store) UpdateNotificationChannel(id int64, ch *NotificationChannel, clearSecret bool) error {
	if ch == nil {
		return errors.New("notification channel is required")
	}
	name := strings.TrimSpace(ch.Name)
	if name == "" || len([]rune(name)) > 80 {
		return errors.New("channel name must be between 1 and 80 characters")
	}
	kind := strings.TrimSpace(strings.ToLower(ch.Kind))

	existing, err := s.GetNotificationChannel(id)
	if err != nil {
		return err
	}

	cfg := ch.Config
	if existing.Kind == kind {
		if strings.TrimSpace(cfg.URL) == "" {
			cfg.URL = existing.Config.URL
		}
		if strings.TrimSpace(cfg.Secret) == "" && !clearSecret {
			cfg.Secret = existing.Config.Secret
		}
		if strings.TrimSpace(cfg.BotToken) == "" {
			cfg.BotToken = existing.Config.BotToken
		}
		if strings.TrimSpace(cfg.BaseURL) == "" {
			cfg.BaseURL = existing.Config.BaseURL
		}
		if kind == "custom" {
			if cfg.Headers == nil {
				cfg.Headers = existing.Config.Headers
			} else if len(existing.Config.Headers) > 0 {
				merged := make(map[string]string, len(cfg.Headers))
				for k, v := range cfg.Headers {
					hk := strings.TrimSpace(k)
					if hk == "" {
						continue
					}
					if v == "" {
						if prev, ok := existing.Config.Headers[hk]; ok {
							merged[hk] = prev
						}
					} else {
						merged[hk] = v
					}
				}
				cfg.Headers = merged
			}
		}
	}

	if err := validateChannelInput(kind, &cfg); err != nil {
		return err
	}
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	sealed, err := s.seal(string(rawJSON))
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(
		`UPDATE notification_channels SET name=?, kind=?, enabled=?, config_sealed=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		name, kind, boolToInt(ch.Enabled), sealed, id,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotificationChannelNotFound
	}
	return nil
}

// DeleteNotificationChannel 删除通知渠道并清理关联表。
func (s *Store) DeleteNotificationChannel(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM scheduled_task_channels WHERE channel_id=?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM notification_channels WHERE id=?`, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotificationChannelNotFound
	}
	return tx.Commit()
}

func (s *Store) decodeNotificationChannel(id int64, name, kind string, enabledInt int, sealed string, created, updated time.Time) (NotificationChannel, error) {
	plain, err := s.open(sealed)
	if err != nil {
		return NotificationChannel{}, err
	}
	var cfg NotificationChannelConfig
	if strings.TrimSpace(plain) != "" {
		if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
			return NotificationChannel{}, fmt.Errorf("decode notification channel config: %w", err)
		}
	}
	return NotificationChannel{
		ID:        id,
		Name:      name,
		Kind:      kind,
		Enabled:   enabledInt != 0,
		Config:    cfg,
		CreatedAt: created,
		UpdatedAt: updated,
	}, nil
}

// GetNotificationChannel 读取并解密单个通知渠道。
func (s *Store) GetNotificationChannel(id int64) (*NotificationChannel, error) {
	var name, kind, sealed string
	var enabledInt int
	var created, updated time.Time
	err := s.db.QueryRow(
		`SELECT name, kind, enabled, config_sealed, created_at, updated_at FROM notification_channels WHERE id=?`,
		id,
	).Scan(&name, &kind, &enabledInt, &sealed, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotificationChannelNotFound
	}
	if err != nil {
		return nil, err
	}
	ch, err := s.decodeNotificationChannel(id, name, kind, enabledInt, sealed, created, updated)
	if err != nil {
		return nil, err
	}
	return &ch, nil
}

// ListNotificationChannels 列出全部通知渠道（由调用方对前端做脱敏映射）。
func (s *Store) ListNotificationChannels() ([]NotificationChannel, error) {
	rows, err := s.db.Query(
		`SELECT id, name, kind, enabled, config_sealed, created_at, updated_at FROM notification_channels ORDER BY id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []NotificationChannel
	for rows.Next() {
		var id int64
		var name, kind, sealed string
		var enabledInt int
		var created, updated time.Time
		if err := rows.Scan(&id, &name, &kind, &enabledInt, &sealed, &created, &updated); err != nil {
			return nil, err
		}
		ch, err := s.decodeNotificationChannel(id, name, kind, enabledInt, sealed, created, updated)
		if err != nil {
			return nil, err
		}
		list = append(list, ch)
	}
	return list, rows.Err()
}

// ListEnabledChannelsForTask 返回指定定时任务关联且启用的通知渠道。
func (s *Store) ListEnabledChannelsForTask(taskID int64) ([]NotificationChannel, error) {
	rows, err := s.db.Query(
		`SELECT c.id, c.name, c.kind, c.enabled, c.config_sealed, c.created_at, c.updated_at
		FROM notification_channels c
		JOIN scheduled_task_channels stc ON stc.channel_id = c.id
		WHERE stc.task_id = ? AND c.enabled = 1
		ORDER BY c.id ASC`,
		taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []NotificationChannel
	for rows.Next() {
		var id int64
		var name, kind, sealed string
		var enabledInt int
		var created, updated time.Time
		if err := rows.Scan(&id, &name, &kind, &enabledInt, &sealed, &created, &updated); err != nil {
			return nil, err
		}
		ch, err := s.decodeNotificationChannel(id, name, kind, enabledInt, sealed, created, updated)
		if err != nil {
			return nil, err
		}
		list = append(list, ch)
	}
	return list, rows.Err()
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
