package store

import (
	"encoding/json"
	"errors"
)

// Group represents a group in the database
type Group struct {
	ID        int64
	Name      string
	Vars      string
	CreatedAt string
}

// ErrGroupNotFound is returned when a group is not found
var ErrGroupNotFound = errors.New("group not found")

// CreateGroup creates a new group
func (s *Store) CreateGroup(group *Group) (int64, error) {
	encoded := *group
	var sealErr error
	encoded.Vars, sealErr = s.seal(group.Vars)
	if sealErr != nil {
		return 0, sealErr
	}
	group = &encoded

	varsJSON := group.Vars
	result, err := s.db.Exec(
		`INSERT INTO groups (name, vars) VALUES (?, ?)`,
		group.Name, varsJSON,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// GetGroup retrieves a group by ID
func (s *Store) GetGroup(id int64) (*Group, error) {
	group := &Group{}
	err := s.db.QueryRow(
		`SELECT id, name, vars, created_at FROM groups WHERE id = ?`, id,
	).Scan(&group.ID, &group.Name, &group.Vars, &group.CreatedAt)
	if err != nil {
		return nil, ErrGroupNotFound
	}
	if err = s.decryptGroup(group); err != nil {
		return nil, err
	}
	return group, nil
}

// ListGroups retrieves all groups
func (s *Store) ListGroups() ([]Group, error) {
	rows, err := s.db.Query(`SELECT id, name, vars, created_at FROM groups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []Group
	for rows.Next() {
		var g Group
		err := rows.Scan(&g.ID, &g.Name, &g.Vars, &g.CreatedAt)
		if err != nil {
			return nil, err
		}
		if err = s.decryptGroup(&g); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, rows.Err()
}

// UpdateGroup updates an existing group
func (s *Store) UpdateGroup(id int64, group *Group) error {
	encoded := *group
	var sealErr error
	encoded.Vars, sealErr = s.seal(group.Vars)
	if sealErr != nil {
		return sealErr
	}
	group = &encoded

	varsJSON := group.Vars
	_, err := s.db.Exec(
		`UPDATE groups SET name=?, vars=? WHERE id=?`,
		group.Name, varsJSON, id,
	)
	return err
}

// DeleteGroup deletes a group
func (s *Store) DeleteGroup(id int64) error {
	_, err := s.db.Exec(`DELETE FROM groups WHERE id=?`, id)
	return err
}

func (s *Store) decryptGroup(value *Group) error {
	var err error
	value.Vars, err = s.open(value.Vars)
	if err != nil {
		return err
	}
	var unquoted string
	if json.Unmarshal([]byte(value.Vars), &unquoted) == nil {
		value.Vars = unquoted
	}
	return nil
}
