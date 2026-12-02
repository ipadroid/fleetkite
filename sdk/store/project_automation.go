package store

import (
	"errors"
	"time"
)

type ProjectAutomation struct {
	ProjectID       int64  `json:"project_id"`
	IntervalSeconds int64  `json:"interval_seconds"`
	NextRun         int64  `json:"next_run"`
	HookHash        []byte `json:"-"`
	CheckMode       bool   `json:"check_mode"`
	LastError       string `json:"last_error,omitempty"`
}

func (s *Store) GetProjectAutomation(id int64) (ProjectAutomation, error) {
	item := ProjectAutomation{ProjectID: id}
	err := s.db.QueryRow(`SELECT COALESCE(a.interval_seconds,0),COALESCE(a.next_run,0),a.hook_hash,
		COALESCE(a.check_mode,0),COALESCE(a.last_error,'') FROM projects p
		LEFT JOIN project_automation a ON a.project_id=p.id WHERE p.id=?`, id).
		Scan(&item.IntervalSeconds, &item.NextRun, &item.HookHash, &item.CheckMode, &item.LastError)
	return item, err
}

func (s *Store) SetProjectSchedule(id, interval int64, check bool, now time.Time) error {
	if interval < 0 || interval > 604800 || interval > 0 && interval < 60 {
		return errors.New("schedule interval must be between one minute and seven days, or zero to disable")
	}
	var next int64
	if interval > 0 {
		next = now.Unix() + interval
	}
	result, err := s.db.Exec(`INSERT INTO project_automation(project_id,interval_seconds,next_run,check_mode)
		SELECT id,?,?,? FROM projects WHERE id=?
		ON CONFLICT(project_id) DO UPDATE SET interval_seconds=excluded.interval_seconds, check_mode=excluded.check_mode,
		next_run=CASE WHEN project_automation.interval_seconds=excluded.interval_seconds THEN project_automation.next_run
			ELSE excluded.next_run END, last_error=''`, interval, next, check, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errors.New("project not found")
	}
	return err
}

func (s *Store) SetProjectWebhook(id int64, hash []byte) error {
	var digest any
	if len(hash) != 0 {
		digest = hash
	}
	result, err := s.db.Exec(`INSERT INTO project_automation(project_id,hook_hash)
		SELECT id,? FROM projects WHERE id=?
		ON CONFLICT(project_id) DO UPDATE SET hook_hash=excluded.hook_hash`, digest, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errors.New("project not found")
	}
	return err
}

func (s *Store) HasProjectWebhooks() (bool, error) {
	var found bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM project_automation WHERE hook_hash IS NOT NULL)").Scan(&found)
	return found, err
}

func (s *Store) DueProjectSchedules(now time.Time) ([]ProjectAutomation, error) {
	rows, err := s.db.Query(`SELECT project_id,interval_seconds,next_run,check_mode FROM project_automation
		WHERE interval_seconds>0 AND next_run<=? ORDER BY next_run,project_id LIMIT 32`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []ProjectAutomation
	for rows.Next() {
		var item ProjectAutomation
		if err := rows.Scan(&item.ProjectID, &item.IntervalSeconds, &item.NextRun, &item.CheckMode); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ClaimProjectSchedule(item ProjectAutomation, now time.Time) (bool, error) {
	result, err := s.db.Exec(`UPDATE project_automation SET next_run=?,last_error=''
		WHERE project_id=? AND next_run=? AND interval_seconds=? AND check_mode=?`,
		now.Unix()+item.IntervalSeconds, item.ProjectID, item.NextRun, item.IntervalSeconds, item.CheckMode)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) RecordProjectScheduleError(item ProjectAutomation, claimedAt time.Time, message string, retry bool) error {
	claimedNext := claimedAt.Unix() + item.IntervalSeconds
	next := claimedNext
	if retry {
		next = claimedAt.Unix() + 10
	}
	_, err := s.db.Exec(`UPDATE project_automation SET next_run=?,last_error=?
		WHERE project_id=? AND interval_seconds=? AND next_run=?`, next, message, item.ProjectID, item.IntervalSeconds, claimedNext)
	return err
}
