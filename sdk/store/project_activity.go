package store

import (
	"errors"
	"strings"
)

// ProjectActivity is the compact desktop list projection. It deliberately
// excludes execution logs, project YAML and scheduler parameters.
type ProjectActivity struct {
	ProjectID     int64  `json:"project_id"`
	Pinned        bool   `json:"pinned"`
	LastStatus    string `json:"last_status"`
	ScheduleCount int    `json:"schedule_count"`
}

func (s *Store) ListProjectActivity() ([]ProjectActivity, error) {
	rows, err := s.db.Query(`
    SELECT p.id, p.pinned,
           COALESCE((SELECT status FROM executions WHERE project_id=p.id
                     ORDER BY created_at DESC, id DESC LIMIT 1), ''),
           COALESCE(t.total, 0)
    FROM projects p LEFT JOIN (
        SELECT target_ref, COUNT(*) AS total FROM scheduled_tasks
        WHERE target_type=? GROUP BY target_ref
    ) t ON t.target_ref=CAST(p.id AS TEXT)
    WHERE p.audit_protocol=0`, TargetTypePlaybook)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ProjectActivity{}
	for rows.Next() {
		var item ProjectActivity
		if err := rows.Scan(&item.ProjectID, &item.Pinned, &item.LastStatus, &item.ScheduleCount); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// Pinning is UI state and must not change project content or the edit order.
func (s *Store) SetProjectPinned(id int64, pinned bool) error {
	res, err := s.db.Exec("UPDATE projects SET pinned=? WHERE id=? AND audit_protocol=0", pinned, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrProjectNotFound
	}
	return err
}

// RenameProject compares the displayed name and never rewrites the encrypted playbook.
func (s *Store) RenameProject(id int64, previous, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("project name is required")
	}
	res, err := s.db.Exec("UPDATE projects SET name=?, updated_at=CURRENT_TIMESTAMP WHERE id=? AND name=? AND audit_protocol=0", name, id, previous)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return errors.New("PROJECT_EDIT_CONFLICT")
	}
	return err
}
