package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

// ErrSecurityAuditReportNotFound 表示安全体检报告不存在。
var ErrSecurityAuditReportNotFound = errors.New("security audit report not found")

// SecurityAuditReportSummary 表示安全体检报告列表项摘要（不含完整主机明细载荷）。
type SecurityAuditReportSummary struct {
	ReleaseID         int64     `json:"release_id,omitempty"`
	ID                int64     `json:"id"`
	TriggerSource     string    `json:"trigger_source"`
	SourceType        string    `json:"source_type,omitempty"`
	PlaybookID        int64     `json:"playbook_id,omitempty"`
	PlaybookName      string    `json:"playbook_name,omitempty"`
	ScheduledTaskID   int64     `json:"scheduled_task_id,omitempty"`
	ScheduledTaskName string    `json:"scheduled_task_name,omitempty"`
	TargetSummary     string    `json:"target_summary"`
	Status            string    `json:"status"`
	TotalHosts        int       `json:"total_hosts"`
	ScannedHosts      int       `json:"scanned_hosts"`
	UnreachableHosts  int       `json:"unreachable_hosts"`
	AverageScore      int       `json:"average_score"`
	ScoreUnavailable  bool      `json:"score_unavailable"`
	ScoredHosts       int       `json:"scored_hosts"`
	HighCount         int       `json:"high_count"`
	MediumCount       int       `json:"medium_count"`
	LowCount          int       `json:"low_count"`
	InfoCount         int       `json:"info_count"`
	PassCount         int       `json:"pass_count"`
	DurationMS        int64     `json:"duration_ms"`
	StartedAt         time.Time `json:"started_at"`
	EndedAt           time.Time `json:"ended_at"`
	CreatedAt         time.Time `json:"created_at"`
}

// GetSecurityAuditPolicy 读取持久化保存的安全体检基线规则配置（未配置时返回默认值）。
func (s *Store) GetSecurityAuditPolicy() (securityaudit.AuditPolicy, error) {
	var raw string
	err := s.db.QueryRow(`SELECT payload FROM security_audit_policy WHERE id=1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return securityaudit.DefaultAuditPolicy(), nil
	}
	if err != nil {
		return securityaudit.AuditPolicy{}, err
	}
	var policy securityaudit.AuditPolicy
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return securityaudit.AuditPolicy{}, err
	}
	return securityaudit.NormalizeAuditPolicy(policy)
}

// SaveSecurityAuditPolicy 校验并持久化保存安全体检基线规则配置。
func (s *Store) SaveSecurityAuditPolicy(policy securityaudit.AuditPolicy) error {
	normalized, err := securityaudit.NormalizeAuditPolicy(policy)
	if err != nil {
		return err
	}
	rawJSON, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(
		`INSERT INTO security_audit_policy (id, payload) VALUES (1, ?)
		 ON CONFLICT(id) DO UPDATE SET payload = excluded.payload`,
		string(rawJSON),
	)
	return err
}

// ResetSecurityAuditPolicy 重置安全体检基线规则配置并返回默认值。
func (s *Store) ResetSecurityAuditPolicy() (securityaudit.AuditPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM security_audit_policy WHERE id=1`); err != nil {
		return securityaudit.AuditPolicy{}, err
	}
	return securityaudit.DefaultAuditPolicy(), nil
}

// CreateSecurityAuditReport 保存一份安全体检报告并加密存储明细载荷。
func (s *Store) CreateSecurityAuditReport(report *securityaudit.Report) (int64, error) {
	if report == nil {
		return 0, errors.New("security audit report is required")
	}
	sourceType := report.SourceType
	if sourceType == "" {
		if report.PlaybookID > 0 {
			sourceType = securityaudit.SourceTypePlaybook
		} else {
			sourceType = securityaudit.SourceTypeBuiltin
		}
	}
	rawJSON, err := json.Marshal(report)
	if err != nil {
		return 0, err
	}
	sealedPayload, err := s.seal(string(rawJSON))
	if err != nil {
		return 0, err
	}
	triggerSource := report.TriggerSource
	if triggerSource == "" {
		triggerSource = "manual"
	}
	status := report.Status
	if status == "" {
		status = securityaudit.ReportStatusCompleted
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(
		`INSERT INTO security_audit_reports (
			release_id, trigger_source, source_type, playbook_id, playbook_name,
			scheduled_task_id, scheduled_task_name, target_summary,
			status, total_hosts, scanned_hosts, unreachable_hosts, average_score,
			score_unavailable, scored_hosts,
			high_count, medium_count, low_count, info_count, pass_count,
			payload, started_at, ended_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		report.ReleaseID, triggerSource, sourceType, report.PlaybookID, report.PlaybookName,
		report.ScheduledTaskID, report.ScheduledTaskName, report.TargetSummary,
		status, report.TotalHosts, report.ScannedHosts, report.UnreachableHosts, report.AverageScore,
		report.ScoreUnavailable, report.ScoredHosts,
		report.HighCount, report.MediumCount, report.LowCount, report.InfoCount, report.PassCount,
		sealedPayload, report.StartedAt, report.EndedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetSecurityAuditReport 读取并解密单份完整安全体检报告。
func (s *Store) GetSecurityAuditReport(id int64) (*securityaudit.Report, error) {
	var sealedPayload string
	var startedAt, endedAt time.Time
	var triggerSource, sourceType, playbookName, taskName, targetSummary, status string
	var playbookID, taskID int64
	var totalHosts, scannedHosts, unreachableHosts, avgScore int
	var scoreUnavailable bool
	var scoredHosts int
	var highCount, mediumCount, lowCount, infoCount, passCount int

	err := s.db.QueryRow(
		`SELECT trigger_source, COALESCE(source_type, 'builtin'), COALESCE(playbook_id, 0), COALESCE(playbook_name, ''),
			scheduled_task_id, scheduled_task_name, target_summary,
			status, total_hosts, scanned_hosts, unreachable_hosts, average_score,
			score_unavailable, scored_hosts,
			high_count, medium_count, low_count, info_count, pass_count,
			payload, started_at, ended_at
		FROM security_audit_reports WHERE id=?`,
		id,
	).Scan(
		&triggerSource, &sourceType, &playbookID, &playbookName,
		&taskID, &taskName, &targetSummary,
		&status, &totalHosts, &scannedHosts, &unreachableHosts, &avgScore,
		&scoreUnavailable, &scoredHosts,
		&highCount, &mediumCount, &lowCount, &infoCount, &passCount,
		&sealedPayload, &startedAt, &endedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSecurityAuditReportNotFound
	}
	if err != nil {
		return nil, err
	}

	plain, err := s.open(sealedPayload)
	if err != nil {
		return nil, err
	}
	var report securityaudit.Report
	if err := json.Unmarshal([]byte(plain), &report); err != nil {
		return nil, err
	}
	report.ID = id
	if report.TriggerSource == "" {
		report.TriggerSource = triggerSource
	}
	if report.SourceType == "" {
		report.SourceType = sourceType
	}
	if report.PlaybookID == 0 {
		report.PlaybookID = playbookID
	}
	if report.PlaybookName == "" {
		report.PlaybookName = playbookName
	}
	if report.ScheduledTaskID == 0 {
		report.ScheduledTaskID = taskID
	}
	if report.ScheduledTaskName == "" {
		report.ScheduledTaskName = taskName
	}
	if report.TargetSummary == "" {
		report.TargetSummary = targetSummary
	}
	if report.Status == "" {
		report.Status = status
	}
	if !report.ScoreUnavailable {
		report.ScoreUnavailable = scoreUnavailable
	}
	if report.ScoredHosts == 0 {
		report.ScoredHosts = scoredHosts
	}
	if report.StartedAt.IsZero() {
		report.StartedAt = startedAt
	}
	if report.EndedAt.IsZero() {
		report.EndedAt = endedAt
	}
	if report.DurationMS == 0 && !report.EndedAt.Before(report.StartedAt) {
		report.DurationMS = report.EndedAt.Sub(report.StartedAt).Milliseconds()
	}
	if report.TopRisks == nil {
		report.TopRisks = []string{}
	}
	if report.Hosts == nil {
		report.Hosts = []securityaudit.HostReport{}
	}
	return &report, nil
}

// ListSecurityAuditReports 分页列出安全体检报告摘要列表（不读取大载荷 payload）。
func (s *Store) ListSecurityAuditReports(limit, offset int) ([]SecurityAuditReportSummary, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := s.db.Query(
		`SELECT id, release_id, trigger_source, COALESCE(source_type, 'builtin'), COALESCE(playbook_id, 0), COALESCE(playbook_name, ''),
			scheduled_task_id, scheduled_task_name, target_summary,
			status, total_hosts, scanned_hosts, unreachable_hosts, average_score,
			score_unavailable, scored_hosts,
			high_count, medium_count, low_count, info_count, pass_count,
			started_at, ended_at, created_at
		FROM security_audit_reports
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?`,
		limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]SecurityAuditReportSummary, 0)
	for rows.Next() {
		var item SecurityAuditReportSummary
		if err := rows.Scan(
			&item.ID, &item.ReleaseID, &item.TriggerSource, &item.SourceType, &item.PlaybookID, &item.PlaybookName,
			&item.ScheduledTaskID, &item.ScheduledTaskName, &item.TargetSummary,
			&item.Status, &item.TotalHosts, &item.ScannedHosts, &item.UnreachableHosts, &item.AverageScore,
			&item.ScoreUnavailable, &item.ScoredHosts,
			&item.HighCount, &item.MediumCount, &item.LowCount, &item.InfoCount, &item.PassCount,
			&item.StartedAt, &item.EndedAt, &item.CreatedAt,
		); err != nil {
			return nil, err
		}
		if !item.EndedAt.Before(item.StartedAt) {
			item.DurationMS = item.EndedAt.Sub(item.StartedAt).Milliseconds()
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

// DeleteSecurityAuditReport 删除指定安全体检报告。
func (s *Store) DeleteSecurityAuditReport(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM security_audit_reports WHERE id=?`, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrSecurityAuditReportNotFound
	}
	return nil
}

// PreviousPublishedAudit looks only at the last published run of this plan.
// Trial runs and historical legacy payloads are never scanned or re-scored.
func (s *Store) PreviousPublishedAudit(planID int64) (*securityaudit.Report, error) {
	var id int64
	err := s.db.QueryRow("SELECT id FROM security_audit_reports WHERE playbook_id=? AND release_id > 0 ORDER BY id DESC LIMIT 1", planID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	report, err := s.GetSecurityAuditReport(id)
	if errors.Is(err, ErrSecurityAuditReportNotFound) {
		return nil, nil
	}
	return report, err
}
