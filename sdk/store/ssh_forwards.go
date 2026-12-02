package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func (s *Store) HostSSHForwards(hostID int64) (*util.SSHForwards, error) {
	rows, err := s.db.Query("SELECT payload FROM host_ssh_forwards WHERE host_id=? ORDER BY rowid", hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []util.SSHForwardRule
	for rows.Next() {
		var payload string
		var rule util.SSHForwardRule
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(payload), &rule); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return util.NewSavedSSHForwards(rules, func(rule util.SSHForwardRule, create bool) error {
		payload, err := json.Marshal(rule)
		if err != nil {
			return err
		}
		var result sql.Result
		if create {
			result, err = s.db.Exec(`INSERT INTO host_ssh_forwards(host_id,rule_id,payload)
				SELECT id,?,? FROM hosts WHERE id=? AND (SELECT count(*) FROM host_ssh_forwards WHERE host_id=?) < 32`,
				rule.ID, string(payload), hostID, hostID)
		} else {
			result, err = s.db.Exec("UPDATE host_ssh_forwards SET payload=? WHERE host_id=? AND rule_id=?", string(payload), hostID, rule.ID)
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n == 0 {
			return errors.New("forwarding rule changed or host rule limit reached; reopen the terminal tab")
		}
		return err
	}, func(id string) error {
		_, err := s.db.Exec("DELETE FROM host_ssh_forwards WHERE host_id=? AND rule_id=?", hostID, id)
		return err
	})
}
