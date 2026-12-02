package store

import (
	"database/sql"
	"errors"
)

// Role represents a role in the database
type Role struct {
	ID        int64
	Name      string
	TasksPath string
	VarsPath  string
	CreatedAt string
}

// ErrRoleNotFound is returned when a role is not found
var ErrRoleNotFound = errors.New("role not found")

// CreateRole creates a new role
func (s *Store) CreateRole(role *Role) (int64, error) {
	result, err := s.db.Exec(
		`INSERT INTO roles (name, tasks_path, vars_path) VALUES (?, ?, ?)`,
		role.Name, role.TasksPath, role.VarsPath,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// GetRole retrieves a role by ID
func (s *Store) GetRole(id int64) (*Role, error) {
	r := &Role{}
	err := s.db.QueryRow(
		`SELECT id, name, tasks_path, vars_path, created_at FROM roles WHERE id=?`, id,
	).Scan(&r.ID, &r.Name, &r.TasksPath, &r.VarsPath, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrRoleNotFound
	}
	return r, err
}

// ListRoles retrieves all roles
func (s *Store) ListRoles() ([]Role, error) {
	rows, err := s.db.Query(`SELECT id, name, tasks_path, vars_path, created_at FROM roles`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var roles []Role
	for rows.Next() {
		var r Role
		err := rows.Scan(&r.ID, &r.Name, &r.TasksPath, &r.VarsPath, &r.CreatedAt)
		if err != nil {
			return nil, err
		}
		roles = append(roles, r)
	}
	return roles, rows.Err()
}

// UpdateRole updates an existing role
func (s *Store) UpdateRole(id int64, role *Role) error {
	_, err := s.db.Exec(
		`UPDATE roles SET name=?, tasks_path=?, vars_path=? WHERE id=?`,
		role.Name, role.TasksPath, role.VarsPath, id,
	)
	return err
}

// DeleteRole deletes a role
func (s *Store) DeleteRole(id int64) error {
	_, err := s.db.Exec(`DELETE FROM roles WHERE id=?`, id)
	return err
}
