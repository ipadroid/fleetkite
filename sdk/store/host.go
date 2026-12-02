package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Host represents a host in the database
type Host struct {
	ID              int64
	Name            string
	Notes           string
	IP              string // Dial address (IP literal or hostname).
	Port            int
	User            string
	Password        string
	KeepPassword    bool
	AuthMode        string
	CredentialID    int64
	KeyPath         string
	GroupIDs        []int64
	Vars            string
	ProfileOS       string
	ProfileRevision int64
	CreatedAt       string
	UpdatedAt       string
}

// ErrHostNotFound is returned when a host is not found
var ErrHostNotFound = errors.New("host not found")

var (
	ErrInvalidHostAddress = errors.New("invalid host address: enter an IP address or hostname and set the port separately")
	hostnameLabel         = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	numericAddress        = regexp.MustCompile(`^[0-9.]+$`)
	ipv6Zone              = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
)

func validHostAddress(address string) bool {
	if ip, err := netip.ParseAddr(address); err == nil {
		return ip.Zone() == "" || ipv6Zone.MatchString(ip.Zone())
	}
	address = strings.TrimSuffix(address, ".")
	if len(address) > 253 || strings.Contains(address, ".") && numericAddress.MatchString(address) {
		return false
	}
	for _, label := range strings.Split(address, ".") {
		if !hostnameLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// CreateHost creates a new host
func (s *Store) CreateHost(host *Host) (int64, error) {
	encoded := *host
	encoded.IP = strings.TrimSpace(encoded.IP)
	if !validHostAddress(encoded.IP) {
		return 0, ErrInvalidHostAddress
	}
	encoded.GroupIDs = append([]int64(nil), host.Groups()...)
	var sealErr error
	encoded.Password, sealErr = s.seal(host.Password)
	if sealErr != nil {
		return 0, sealErr
	}
	encoded.Vars, sealErr = s.seal(host.Vars)
	if sealErr != nil {
		return 0, sealErr
	}
	host = &encoded

	varsStr := host.Vars
	if varsStr == "" {
		varsStr = "{}"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.Exec(
		`INSERT INTO hosts (name, notes, ip, port, user, password, key_path, vars, auth_mode, credential_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		host.Name, host.Notes, host.IP, host.Port, host.User, host.Password, host.KeyPath, varsStr, host.AuthMode, host.CredentialID,
	)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}

	// Insert group associations
	for _, gid := range host.Groups() {
		_, err := tx.Exec(
			`INSERT OR IGNORE INTO host_groups (host_id, group_id) VALUES (?, ?)`,
			id, gid,
		)
		if err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// GetHost retrieves a host by ID
func (s *Store) GetHost(id int64) (*Host, error) {
	host := &Host{}
	err := s.db.QueryRow(
		`SELECT id, name, notes, ip, port, user, password, key_path, vars, auth_mode, credential_id, profile_os, profile_revision, created_at, updated_at
		 FROM hosts WHERE id = ?`, id,
	).Scan(&host.ID, &host.Name, &host.Notes, &host.IP, &host.Port, &host.User, &host.Password,
		&host.KeyPath, &host.Vars, &host.AuthMode, &host.CredentialID, &host.ProfileOS, &host.ProfileRevision, &host.CreatedAt, &host.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrHostNotFound
	}
	if err != nil {
		return nil, err
	}
	gids, _ := s.GetHostGroups(id)
	host.GroupIDs = gids
	if err = s.decryptHost(host); err != nil {
		return nil, err
	}
	return host, nil
}

// ListHosts retrieves all hosts
func (s *Store) ListHosts() ([]Host, error) {
	rows, err := s.db.Query(
		`SELECT id, name, notes, ip, port, user, password, key_path, vars, auth_mode, credential_id, profile_os, created_at, updated_at FROM hosts`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hosts []Host
	for rows.Next() {
		var h Host
		err := rows.Scan(&h.ID, &h.Name, &h.Notes, &h.IP, &h.Port, &h.User, &h.Password, &h.KeyPath, &h.Vars, &h.AuthMode, &h.CredentialID, &h.ProfileOS, &h.CreatedAt, &h.UpdatedAt)
		if err != nil {
			return nil, err
		}
		if err = s.decryptHost(&h); err != nil {
			return nil, err
		}
		gids, _ := s.GetHostGroups(h.ID)
		h.GroupIDs = gids
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}

// UpdateHost updates an existing host
func (s *Store) UpdateHost(id int64, host *Host) error {
	encoded := *host
	encoded.IP = strings.TrimSpace(encoded.IP)
	encoded.GroupIDs = append([]int64(nil), host.Groups()...)
	var sealErr error
	encoded.Password, sealErr = s.seal(host.Password)
	if sealErr != nil {
		return sealErr
	}
	encoded.Vars, sealErr = s.seal(host.Vars)
	if sealErr != nil {
		return sealErr
	}
	host = &encoded

	varsStr := host.Vars
	if varsStr == "" {
		varsStr = "{}"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !validHostAddress(host.IP) {
		// Allow edits to other fields on older records that retain their original address.
		var previous string
		if err := tx.QueryRow(`SELECT ip FROM hosts WHERE id=?`, id).Scan(&previous); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrHostNotFound
			}
			return err
		}
		if strings.TrimSpace(previous) != host.IP {
			return ErrInvalidHostAddress
		}
		host.IP = previous
	}
	result, err := tx.Exec(
		`WITH endpoint_changed AS MATERIALIZED (
			SELECT ip IS NOT ? OR port IS NOT ? OR user IS NOT ? OR auth_mode IS NOT ? OR credential_id IS NOT ? AS changed FROM hosts WHERE id=?
		)
		UPDATE hosts SET name=?, notes=?, ip=?, port=?, user=?, password=CASE WHEN ? THEN password ELSE ? END, key_path=?, vars=?, auth_mode=?, credential_id=?,
			profile_os=CASE WHEN (SELECT changed FROM endpoint_changed) THEN '' ELSE profile_os END,
			profile_payload=CASE WHEN (SELECT changed FROM endpoint_changed) THEN '' ELSE profile_payload END,
			profile_started_ns=CASE WHEN (SELECT changed FROM endpoint_changed) THEN 0 ELSE profile_started_ns END,
			profile_revision=profile_revision+(SELECT changed FROM endpoint_changed),
			updated_at=CURRENT_TIMESTAMP WHERE id=?
			AND (?<> 'host' OR ?<>'' OR CASE WHEN ? THEN COALESCE(password,'') ELSE ? END <> '')`,
		host.IP, host.Port, host.User, host.AuthMode, host.CredentialID, id,
		host.Name, host.Notes, host.IP, host.Port, host.User, host.KeepPassword, host.Password, host.KeyPath, varsStr, host.AuthMode, host.CredentialID, id, host.AuthMode, host.KeyPath, host.KeepPassword, host.Password,
	)
	if err != nil {
		return err
	}

	// Update group associations
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM hosts WHERE id=?)`, id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrCredentialPasswordRequired
		}
		return ErrHostNotFound
	}
	if _, err := tx.Exec(`DELETE FROM host_groups WHERE host_id=?`, id); err != nil {
		return err
	}
	for _, gid := range host.Groups() {
		_, err := tx.Exec(
			`INSERT OR IGNORE INTO host_groups (host_id, group_id) VALUES (?, ?)`,
			id, gid,
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveHostProfile rejects samples for a changed endpoint or superseded by a newer sample.
func (s *Store) SaveHostProfile(ctx context.Context, id, revision, startedNS int64, osName, payload string) error {
	sealed, err := s.seal(payload)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE hosts SET profile_os=?, profile_payload=?, profile_started_ns=?
		WHERE id=? AND profile_revision=? AND profile_started_ns < ?`, osName, sealed, startedNS, id, revision, startedNS)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return err
	} else if changed == 0 {
		return errors.New("host changed or a newer profile was collected")
	}
	return nil
}

func (s *Store) ReadHostProfile(ctx context.Context, id int64) (string, error) {
	var stored string
	err := s.db.QueryRowContext(ctx, `SELECT profile_payload FROM hosts WHERE id=?`, id).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrHostNotFound
	}
	if err != nil {
		return "", err
	}
	return s.open(stored)
}

// DeleteHost deletes a host
func (s *Store) DeleteHost(id int64) error {
	_, err := s.db.Exec(`DELETE FROM hosts WHERE id=?`, id)
	return err
}

// RemoveHostFromGroup removes one association and clears stale legacy group data.
func (s *Store) RemoveHostFromGroup(hostID, groupID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`DELETE FROM host_groups WHERE host_id=? AND group_id=?`, hostID, groupID)
	if err != nil {
		return err
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	var encoded string
	var hasGroups bool
	err = tx.QueryRow(`SELECT COALESCE(vars, ''), EXISTS(SELECT 1 FROM host_groups WHERE host_id=hosts.id)
		FROM hosts WHERE id=?`, hostID).Scan(&encoded, &hasGroups)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHostNotFound
	}
	if err != nil {
		return err
	}
	if removed == 0 && hasGroups {
		return tx.Commit()
	}
	raw, err := s.open(encoded)
	if err != nil {
		return err
	}
	vars := hostVariableMap(raw)
	if _, legacyGroups := vars["groups"]; !legacyGroups {
		return tx.Commit()
	}
	if removed > 0 {
		// Rows were authoritative before deletion, so the legacy list cannot supply replacements.
		delete(vars, "groups")
	} else {
		legacy := (&Host{Vars: raw}).Groups()
		if !slices.Contains(legacy, groupID) {
			return tx.Commit()
		}
		remaining := slices.DeleteFunc(legacy, func(id int64) bool { return id == groupID })
		if len(remaining) == 0 {
			delete(vars, "groups")
		} else {
			vars["groups"], err = json.Marshal(remaining)
			if err != nil {
				return err
			}
		}
	}
	data, err := json.Marshal(vars)
	if err != nil {
		return err
	}
	encoded, err = s.seal(string(data))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE hosts SET vars=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`, encoded, hostID); err != nil {
		return err
	}
	return tx.Commit()
}

// GetHostGroups retrieves group IDs for a host
func (s *Store) GetHostGroups(hostID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT group_id FROM host_groups WHERE host_id=?`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []int64
	for rows.Next() {
		var gid int64
		if err := rows.Scan(&gid); err != nil {
			return nil, err
		}
		groups = append(groups, gid)
	}
	return groups, rows.Err()
}

// Groups returns the group IDs for a host
func (h *Host) Groups() []int64 {
	if len(h.GroupIDs) > 0 {
		return h.GroupIDs
	}
	var entries []any
	vars := hostVariableMap(h.Vars)
	if json.Unmarshal(vars["groups"], &entries) != nil {
		return nil
	}
	var groups []int64
	for _, entry := range entries {
		if id, ok := entry.(float64); ok {
			groups = append(groups, int64(id))
		}
	}
	return groups
}

func hostVariableMap(raw string) map[string]json.RawMessage {
	var vars map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &vars) == nil {
		return vars
	}
	var unquoted string
	if json.Unmarshal([]byte(raw), &unquoted) == nil && json.Unmarshal([]byte(unquoted), &vars) == nil {
		return vars
	}
	return nil
}

func (s *Store) decryptHost(value *Host) error {
	var err error
	value.Password, err = s.open(value.Password)
	if err != nil {
		return err
	}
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

// ImportHostEndpoints adds previously unknown endpoints in one transaction.
func (s *Store) ImportHostEndpoints(ctx context.Context, hosts []Host) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO hosts (name, notes, ip, port, user, password, key_path, vars)
		SELECT '', '', ?, ?, ?, '', '', '{}' WHERE NOT EXISTS (
			SELECT 1 FROM hosts WHERE ip = ? AND
			COALESCE(NULLIF(port, 0), (SELECT NULLIF(default_port, 0) FROM global_config WHERE id = 1), 22) = ?
		)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	added := 0
	for _, host := range hosts {
		result, err := stmt.ExecContext(ctx, host.IP, host.Port, host.User, host.IP, host.Port)
		if err != nil {
			return 0, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += int(count)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}
