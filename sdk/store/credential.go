package store

import (
	"database/sql"
	"errors"
)

type SSHCredential struct {
	ID                                                int64
	Name, User, Method, Password, KeyPath             string
	KeyPassphrase                                     string
	UseSSHAgent, HasKeyPassphrase, ClearKeyPassphrase bool
	LinkedHosts                                       int
}

var (
	ErrCredentialNotFound         = errors.New("SSH credential not found")
	ErrCredentialInUse            = errors.New("SSH credential is still in use")
	ErrCredentialPasswordRequired = errors.New("enter a password for this SSH credential")
	ErrHostCredentialUnavailable  = errors.New("the host has no individually stored SSH password or key to save")
)

// ListSSHCredentials does not read encrypted password values.
func (s *Store) ListSSHCredentials() ([]SSHCredential, error) {
	rows, err := s.db.Query(`SELECT id, name, user, method, key_path, use_ssh_agent, key_passphrase<>'',
		(SELECT COUNT(*) FROM hosts WHERE credential_id=ssh_credentials.id)
		FROM ssh_credentials ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []SSHCredential{}
	for rows.Next() {
		var item SSHCredential
		if err := rows.Scan(&item.ID, &item.Name, &item.User, &item.Method, &item.KeyPath, &item.UseSSHAgent, &item.HasKeyPassphrase, &item.LinkedHosts); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) GetSSHCredential(id int64) (SSHCredential, error) {
	var item SSHCredential
	err := s.db.QueryRow(`SELECT id, name, user, method, password, key_path, use_ssh_agent, key_passphrase FROM ssh_credentials WHERE id=?`, id).
		Scan(&item.ID, &item.Name, &item.User, &item.Method, &item.Password, &item.KeyPath, &item.UseSSHAgent, &item.KeyPassphrase)
	if errors.Is(err, sql.ErrNoRows) {
		return item, ErrCredentialNotFound
	}
	if err != nil {
		return item, err
	}
	item.Password, err = s.open(item.Password)
	if err != nil {
		return item, err
	}
	item.KeyPassphrase, err = s.open(item.KeyPassphrase)
	item.HasKeyPassphrase = item.KeyPassphrase != ""
	return item, err
}

func (s *Store) CreateSSHCredential(item SSHCredential) (int64, error) {
	sealed, err := s.seal(item.Password)
	if err != nil {
		return 0, err
	}
	item.KeyPassphrase, err = s.seal(item.KeyPassphrase)
	if err != nil {
		return 0, err
	}
	item.Password = sealed
	return insertSSHCredential(s.db, item)
}

func insertSSHCredential(db interface {
	Exec(string, ...any) (sql.Result, error)
}, item SSHCredential) (int64, error) {
	result, err := db.Exec(`INSERT INTO ssh_credentials(name,user,method,password,key_path,use_ssh_agent,key_passphrase) VALUES(?,?,?,?,?,?,?)`,
		item.Name, item.User, item.Method, item.Password, item.KeyPath, item.UseSSHAgent, item.KeyPassphrase)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) UpdateSSHCredential(item SSHCredential) error {
	sealed, err := s.seal(item.Password)
	if err != nil {
		return err
	}
	passphrase, err := s.seal(item.KeyPassphrase)
	if err != nil {
		return err
	}
	result, err := s.db.Exec(`UPDATE ssh_credentials SET name=?, user=?, method=?, key_path=?, use_ssh_agent=?,
		password=CASE WHEN ?='key' THEN '' WHEN ?='' THEN password ELSE ? END,
		key_passphrase=CASE WHEN ? OR ?='' THEN '' WHEN ?<>'' THEN ? WHEN key_path=? THEN key_passphrase ELSE '' END
		WHERE id=? AND (?='key' OR ?<>'' OR password<>'')`,
		item.Name, item.User, item.Method, item.KeyPath, item.UseSSHAgent, item.Method, sealed, sealed,
		item.ClearKeyPassphrase, item.KeyPath, passphrase, passphrase, item.KeyPath, item.ID, item.Method, sealed)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil || rows > 0 {
		return err
	}
	var exists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM ssh_credentials WHERE id=?)`, item.ID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrCredentialPasswordRequired
	}
	return ErrCredentialNotFound
}

func (s *Store) DeleteSSHCredential(id int64) error {
	result, err := s.db.Exec(`DELETE FROM ssh_credentials WHERE id=? AND NOT EXISTS (SELECT 1 FROM hosts WHERE credential_id=?)`, id, id)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil || rows > 0 {
		return err
	}
	var inUse bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM hosts WHERE credential_id=?)`, id).Scan(&inUse); err != nil {
		return err
	}
	if inUse {
		return ErrCredentialInUse
	}
	return ErrCredentialNotFound
}

// BindSSHCredential changes the entire selection atomically and preserves host-specific fields.
func (s *Store) BindSSHCredential(hostIDs []int64, credentialID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range hostIDs {
		if err := bindSSHCredential(tx, id, credentialID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func bindSSHCredential(tx *sql.Tx, hostID, credentialID int64) error {
	result, err := tx.Exec(`UPDATE hosts SET credential_id=?, auth_mode='credential', updated_at=CURRENT_TIMESTAMP,
		profile_revision=profile_revision+1 WHERE id=?`, credentialID, hostID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrHostNotFound
	}
	return nil
}

// SaveHostAsSSHCredential copies an existing host's encrypted password and binds the new record together.
func (s *Store) SaveHostAsSSHCredential(hostID int64, name string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	item := SSHCredential{Name: name}
	var mode string
	err = tx.QueryRow(`SELECT CASE WHEN user='' THEN COALESCE((SELECT default_user FROM global_config WHERE id=1), 'root') ELSE user END,
		COALESCE(password,''), COALESCE(key_path,''), auth_mode FROM hosts WHERE id=?`, hostID).
		Scan(&item.User, &item.Password, &item.KeyPath, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrHostNotFound
	}
	if err != nil {
		return 0, err
	}
	if mode == "credential" || mode == "global" || item.User == "" || (item.Password == "" && item.KeyPath == "") {
		return 0, ErrHostCredentialUnavailable
	}
	switch {
	case item.Password != "" && item.KeyPath != "":
		item.Method = "both"
	case item.Password != "":
		item.Method = "password"
	default:
		item.Method = "key"
	}
	id, err := insertSSHCredential(tx, item)
	if err != nil {
		return 0, err
	}
	if err := bindSSHCredential(tx, hostID, id); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}
