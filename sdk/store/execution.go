package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const ExecutionHeartbeatTimeout = 45 * time.Second
const ExecutionHistoryPageSize = 50

// Execution represents an execution record in the database
type Execution struct {
	ID                int64
	ProjectID         int64
	Status            string
	Summary           string
	LogPath           string
	StartedAt         time.Time
	EndedAt           *time.Time
	CreatedAt         time.Time
	HeartbeatNS       int64
	TriggerSource     string
	ScheduledTaskID   int64
	ScheduledTaskName string
}

// ErrExecutionNotFound is returned when an execution is not found
var ErrExecutionNotFound = errors.New("execution not found")

// CreateExecution creates a new execution record
func (s *Store) CreateExecution(ex *Execution) (int64, error) {
	triggerSource := ex.TriggerSource
	if triggerSource == "" {
		triggerSource = "manual"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.Exec(
		`INSERT INTO executions (project_id, status, summary, log_path, started_at, heartbeat_ns, trigger_source, scheduled_task_id, scheduled_task_name)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ex.ProjectID, ex.Status, ex.Summary, ex.LogPath, ex.StartedAt, ex.HeartbeatNS,
		triggerSource, ex.ScheduledTaskID, ex.ScheduledTaskName,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// UpdateExecution updates an execution record
func (s *Store) UpdateExecution(id int64, status, summary string, endedAt *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`UPDATE executions SET status=?, summary=?, ended_at=? WHERE id=?`,
		status, summary, endedAt, id,
	)
	return err
}

// FinishExecution commits the terminal status and the encrypted replay together.
func (s *Store) FinishExecution(id int64, status, summary string, endedAt time.Time, details string) error {
	sealed, err := s.seal(details)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE executions SET status=?, summary=?, ended_at=? WHERE id=?`, status, summary, endedAt, id)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated == 0 {
		return ErrExecutionNotFound
	}
	if _, err := tx.Exec(`INSERT INTO execution_details (execution_id, payload) VALUES (?, ?)
		ON CONFLICT(execution_id) DO UPDATE SET payload=excluded.payload`, id, sealed); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM execution_checkpoints WHERE execution_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveExecutionCheckpoint appends encrypted progress and refreshes the running record's heartbeat.
func (s *Store) SaveExecutionCheckpoint(id int64, at time.Time, payload string) error {
	sealed, err := s.seal(payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE executions SET heartbeat_ns=? WHERE id=? AND status='running'`, at.UnixNano(), id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return ErrExecutionNotFound
	}
	if sealed != "" {
		if _, err := tx.Exec(`INSERT INTO execution_checkpoints(execution_id, payload) VALUES (?, ?)`, id, sealed); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReadExecutionProgress reads the final replay or all saved checkpoints from one SQLite snapshot.
func (s *Store) ReadExecutionProgress(id int64) (final string, checkpoints []string, err error) {
	rows, err := s.db.Query(`SELECT COALESCE(d.payload, ''), 0 AS part FROM executions e
		LEFT JOIN execution_details d ON d.execution_id = e.id WHERE e.id = ?
		UNION ALL
		SELECT c.payload, c.id FROM execution_checkpoints c
		WHERE c.execution_id = ? AND NOT EXISTS (SELECT 1 FROM execution_details d WHERE d.execution_id = c.execution_id)
		ORDER BY part`, id, id)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", nil, err
		}
		return "", nil, ErrExecutionNotFound
	}
	var payload string
	var part int64
	if err := rows.Scan(&payload, &part); err != nil {
		return "", nil, err
	}
	final, err = s.open(payload)
	if err != nil {
		return "", nil, err
	}
	for rows.Next() {
		if err := rows.Scan(&payload, &part); err != nil {
			return "", nil, err
		}
		plain, err := s.open(payload)
		if err != nil {
			return "", nil, err
		}
		checkpoints = append(checkpoints, plain)
	}
	return final, checkpoints, rows.Err()
}

// ReadExecutionDetails returns an empty payload until a final replay exists.
func (s *Store) ReadExecutionDetails(id int64) (string, error) {
	final, _, err := s.ReadExecutionProgress(id)
	return final, err
}

const executionColumns = "id, project_id, status, summary, log_path, started_at, ended_at, created_at, heartbeat_ns, COALESCE(trigger_source, 'manual'), COALESCE(scheduled_task_id, 0), COALESCE(scheduled_task_name, '')"

func scanExecution(row interface{ Scan(...any) error }) (Execution, error) {
	var e Execution
	err := row.Scan(
		&e.ID, &e.ProjectID, &e.Status, &e.Summary, &e.LogPath, &e.StartedAt, &e.EndedAt, &e.CreatedAt, &e.HeartbeatNS,
		&e.TriggerSource, &e.ScheduledTaskID, &e.ScheduledTaskName,
	)
	if err != nil {
		return Execution{}, err
	}
	return e, nil
}

// GetExecution retrieves an execution by ID
func (s *Store) GetExecution(id int64) (*Execution, error) {
	e, err := scanExecution(s.db.QueryRow(`SELECT `+executionColumns+` FROM executions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrExecutionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ListExecutions retrieves execution records with optional project filter
func (s *Store) ListExecutions(projectID int64, limit int) ([]Execution, error) {
	var rows, err = s.db.Query(
		`SELECT `+executionColumns+` FROM executions WHERE project_id=? ORDER BY created_at DESC, id DESC LIMIT ?`,
		projectID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var execs []Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		execs = append(execs, e)
	}
	return execs, rows.Err()
}

// ListAllExecutions retrieves all execution records
func (s *Store) ListAllExecutions(limit int) ([]Execution, error) {
	var rows, err = s.db.Query(
		`SELECT `+executionColumns+` FROM executions ORDER BY created_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var execs []Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		execs = append(execs, e)
	}
	return execs, rows.Err()
}

// PageExecutions returns a page and the status counts for its project scope.
// A project ID of -1 includes all records, including ad hoc runs.
func (s *Store) PageExecutions(ctx context.Context, projectID int64, status string, page int, now time.Time) ([]Execution, map[string]int, int, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, 0, err
	}
	defer tx.Rollback()
	const effectiveStatus = `CASE WHEN status IN ('running', 'queued') AND heartbeat_ns > 0 AND heartbeat_ns < ?
		THEN 'interrupted' ELSE status END`
	from := " FROM executions WHERE 1=1"
	scope := []any{}
	if projectID >= 0 {
		from += " AND project_id=?"
		scope = append(scope, projectID)
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+effectiveStatus+", COUNT(*)"+from+" GROUP BY 1",
		append([]any{now.Add(-ExecutionHeartbeatTimeout).UnixNano()}, scope...)...)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	total := 0
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return nil, nil, 0, err
		}
		counts[state] = count
		total += count
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, nil, 0, err
	}
	if status != "" {
		total = counts[status]
		from += " AND (" + effectiveStatus + ")=?"
		scope = append(scope, now.Add(-ExecutionHeartbeatTimeout).UnixNano(), status)
	}
	page = min(max(page, 0), max(total-1, 0)/ExecutionHistoryPageSize)
	pageRows, err := tx.QueryContext(ctx, "SELECT "+executionColumns+from+" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?",
		append(scope, ExecutionHistoryPageSize, page*ExecutionHistoryPageSize)...)
	if err != nil {
		return nil, nil, 0, err
	}
	defer pageRows.Close()
	var records []Execution
	for pageRows.Next() {
		record, err := scanExecution(pageRows)
		if err != nil {
			return nil, nil, 0, err
		}
		records = append(records, record)
	}
	return records, counts, page, pageRows.Err()
}

func (s *Store) StartQueuedExecution(id int64, at time.Time) (bool, error) {
	result, err := s.db.Exec("UPDATE executions SET status='running', started_at=?, heartbeat_ns=? WHERE id=? AND status='queued'",
		at, at.UnixNano(), id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) CancelQueuedExecution(id int64, at time.Time) (bool, error) {
	result, err := s.db.Exec("UPDATE executions SET status='stopped', ended_at=? WHERE id=? AND status='queued'", at, id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) TouchQueuedExecution(id int64, at time.Time) error {
	_, err := s.db.Exec("UPDATE executions SET heartbeat_ns=? WHERE id=? AND status='queued'", at.UnixNano(), id)
	return err
}

// HasActiveExecutionForScheduledTask 检查指定定时任务当前是否有正在排队或运行中的执行记录（排除已超时的僵尸任务）。
func (s *Store) HasActiveExecutionForScheduledTask(taskID int64, now time.Time) (bool, error) {
	if taskID <= 0 {
		return false, nil
	}
	cutoff := now.Add(-ExecutionHeartbeatTimeout).UnixNano()
	var active bool
	err := s.db.QueryRow(
		`SELECT EXISTS(
			SELECT 1 FROM executions
			WHERE scheduled_task_id=? AND status IN ('queued', 'running')
			AND (heartbeat_ns = 0 OR heartbeat_ns >= ?)
		)`,
		taskID, cutoff,
	).Scan(&active)
	return active, err
}
