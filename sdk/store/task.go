package store

import (
	"database/sql"
	"errors"
)

// Task represents a task in the database
type Task struct {
	ID           int64
	PlaybookID   int64
	PlayID       *int64 // optional, pointer for null
	Name         string
	ActionType   string
	ActionArgs   string // JSON
	When         string
	Tags         string // comma-separated
	Loop         string
	Retries      int
	Delay        int
	IgnoreErrors bool
	Order        int
}

// ErrTaskNotFound is returned when a task is not found
var ErrTaskNotFound = errors.New("task not found")

// CreateTask creates a new task
func (s *Store) CreateTask(task *Task) (int64, error) {
	encoded := *task
	var sealErr error
	encoded.ActionArgs, sealErr = s.seal(task.ActionArgs)
	if sealErr != nil {
		return 0, sealErr
	}
	task = &encoded

	result, err := s.db.Exec(
		`INSERT INTO tasks (playbook_id, play_id, name, action_type, action_args, when_cond, tags, loop_text, retries, delay, ignore_errors, sort_order)
		 SELECT id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM projects WHERE id=? AND audit_protocol=0`,
		task.PlayID, task.Name, task.ActionType, task.ActionArgs,
		task.When, task.Tags, task.Loop, task.Retries, task.Delay, task.IgnoreErrors, task.Order, task.PlaybookID,
	)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		return 0, ErrProjectNotFound
	}
	return result.LastInsertId()
}

// GetTask retrieves a task by ID
func (s *Store) GetTask(id int64) (*Task, error) {
	t := &Task{}
	var playID sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, playbook_id, play_id, name, action_type, action_args, when_cond, tags, loop_text, retries, delay, ignore_errors, sort_order
		 FROM tasks WHERE id=? AND `+ordinaryPlaybookOwner, id,
	).Scan(&t.ID, &t.PlaybookID, &playID, &t.Name, &t.ActionType, &t.ActionArgs,
		&t.When, &t.Tags, &t.Loop, &t.Retries, &t.Delay, &t.IgnoreErrors, &t.Order)
	if err == sql.ErrNoRows {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	if playID.Valid {
		t.PlayID = &playID.Int64
	}
	if err = s.decryptTask(t); err != nil {
		return nil, err
	}
	return t, nil
}

// ListTasks retrieves all tasks for a playbook
func (s *Store) ListTasks(playbookID int64) ([]Task, error) {
	rows, err := s.db.Query(
		`SELECT id, playbook_id, play_id, name, action_type, action_args, when_cond, tags, loop_text, retries, delay, ignore_errors, sort_order
		 FROM tasks WHERE playbook_id=? AND `+ordinaryPlaybookOwner+` ORDER BY sort_order`, playbookID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []Task
	for rows.Next() {
		var t Task
		var playID sql.NullInt64
		err := rows.Scan(&t.ID, &t.PlaybookID, &playID, &t.Name, &t.ActionType, &t.ActionArgs,
			&t.When, &t.Tags, &t.Loop, &t.Retries, &t.Delay, &t.IgnoreErrors, &t.Order)
		if err != nil {
			return nil, err
		}
		if playID.Valid {
			t.PlayID = &playID.Int64
		}
		if err = s.decryptTask(&t); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

// UpdateTask updates an existing task
func (s *Store) UpdateTask(id int64, task *Task) error {
	encoded := *task
	var sealErr error
	encoded.ActionArgs, sealErr = s.seal(task.ActionArgs)
	if sealErr != nil {
		return sealErr
	}
	task = &encoded

	_, err := s.db.Exec(
		`UPDATE tasks SET play_id=?, name=?, action_type=?, action_args=?, when_cond=?, tags=?, loop_text=?, retries=?, delay=?, ignore_errors=?, sort_order=? WHERE id=? AND `+ordinaryPlaybookOwner,
		task.PlayID, task.Name, task.ActionType, task.ActionArgs, task.When, task.Tags,
		task.Loop, task.Retries, task.Delay, task.IgnoreErrors, task.Order, id,
	)
	return err
}

// DeleteTask deletes a task
func (s *Store) DeleteTask(id int64) error {
	_, err := s.db.Exec(`DELETE FROM tasks WHERE id=? AND `+ordinaryPlaybookOwner, id)
	return err
}

func (s *Store) decryptTask(value *Task) error {
	var err error
	value.ActionArgs, err = s.open(value.ActionArgs)
	if err != nil {
		return err
	}
	return nil
}
