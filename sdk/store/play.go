package store

import (
	"database/sql"
	"errors"
)

// Play represents a play in the database
type Play struct {
	ID         int64
	PlaybookID int64
	Name       string
	Hosts      string
	Vars       string // JSON
	Order      int
}

// ErrPlayNotFound is returned when a play is not found
var ErrPlayNotFound = errors.New("play not found")

// CreatePlay creates a new play
func (s *Store) CreatePlay(play *Play) (int64, error) {
	encoded := *play
	var sealErr error
	encoded.Vars, sealErr = s.seal(play.Vars)
	if sealErr != nil {
		return 0, sealErr
	}
	play = &encoded

	result, err := s.db.Exec(
		`INSERT INTO plays (playbook_id, name, hosts, vars, sort_order) SELECT id, ?, ?, ?, ? FROM projects WHERE id=? AND audit_protocol=0`,
		play.Name, play.Hosts, play.Vars, play.Order, play.PlaybookID,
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

// GetPlay retrieves a play by ID
func (s *Store) GetPlay(id int64) (*Play, error) {
	p := &Play{}
	err := s.db.QueryRow(
		`SELECT id, playbook_id, name, hosts, vars, sort_order FROM plays WHERE id=? AND `+ordinaryPlaybookOwner, id,
	).Scan(&p.ID, &p.PlaybookID, &p.Name, &p.Hosts, &p.Vars, &p.Order)
	if err == sql.ErrNoRows {
		return nil, ErrPlayNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = s.decryptPlay(p); err != nil {
		return nil, err
	}
	return p, nil
}

// ListPlays retrieves all plays for a playbook
func (s *Store) ListPlays(playbookID int64) ([]Play, error) {
	rows, err := s.db.Query(
		`SELECT id, playbook_id, name, hosts, vars, sort_order FROM plays WHERE playbook_id=? AND `+ordinaryPlaybookOwner+` ORDER BY sort_order`, playbookID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var plays []Play
	for rows.Next() {
		var p Play
		err := rows.Scan(&p.ID, &p.PlaybookID, &p.Name, &p.Hosts, &p.Vars, &p.Order)
		if err != nil {
			return nil, err
		}
		if err = s.decryptPlay(&p); err != nil {
			return nil, err
		}
		plays = append(plays, p)
	}
	return plays, rows.Err()
}

// UpdatePlay updates an existing play
func (s *Store) UpdatePlay(id int64, play *Play) error {
	encoded := *play
	var sealErr error
	encoded.Vars, sealErr = s.seal(play.Vars)
	if sealErr != nil {
		return sealErr
	}
	play = &encoded

	_, err := s.db.Exec(
		`UPDATE plays SET name=?, hosts=?, vars=?, sort_order=? WHERE id=? AND `+ordinaryPlaybookOwner,
		play.Name, play.Hosts, play.Vars, play.Order, id,
	)
	return err
}

// DeletePlay deletes a play
func (s *Store) DeletePlay(id int64) error {
	_, err := s.db.Exec(`DELETE FROM plays WHERE id=? AND `+ordinaryPlaybookOwner, id)
	return err
}

func (s *Store) decryptPlay(value *Play) error {
	var err error
	value.Vars, err = s.open(value.Vars)
	if err != nil {
		return err
	}
	return nil
}
