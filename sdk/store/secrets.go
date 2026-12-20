package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const encryptedPrefix = "$MINISTORE$v1$"

var protectedColumns = map[string][]string{
	"hosts": {"password", "vars"}, "global_config": {"default_password"},
	"vault_settings": {"passphrase"},
	"projects":       {"config"}, "groups": {"vars"}, "plays": {"vars"}, "tasks": {"action_args"},
	"audit_plan_releases": {"payload"},
}

// GetVaultPassphrase returns the saved desktop Vault passphrase, if present.
func (s *Store) GetVaultPassphrase() (string, error) {
	var value string
	err := s.db.QueryRow("SELECT passphrase FROM vault_settings WHERE id = 1").Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.open(value)
}

// SetVaultPassphrase encrypts the passphrase at rest. An empty value removes it.
func (s *Store) SetVaultPassphrase(passphrase string) error {
	if passphrase == "" {
		_, err := s.db.Exec("DELETE FROM vault_settings WHERE id = 1")
		return err
	}
	value, err := s.seal(passphrase)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT OR REPLACE INTO vault_settings (id, passphrase) VALUES (1, ?)", value)
	return err
}

func (s *Store) initSecrets() error {
	keyPath := filepath.Join(s.dataDir, "credentials.key")
	key, err := os.ReadFile(keyPath)
	if os.IsNotExist(err) {
		// Never generate a replacement key for an already encrypted database.
		var protectedData bool
		if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM execution_details)
			OR EXISTS(SELECT 1 FROM execution_checkpoints)
			OR EXISTS(SELECT 1 FROM hosts WHERE profile_payload <> '')
			OR EXISTS(SELECT 1 FROM ssh_credentials WHERE password <> '' OR key_passphrase <> '')
			OR EXISTS(SELECT 1 FROM host_ssh_proxies WHERE password <> '')
			OR EXISTS(SELECT 1 FROM notification_channels WHERE config_sealed <> '')
			OR EXISTS(SELECT 1 FROM terminal_presets)
			OR EXISTS(SELECT 1 FROM terminal_macros)`).Scan(&protectedData); err != nil {
			return err
		}
		if protectedData {
			return fmt.Errorf("credentials.key is missing; restore the original key")
		}
		for table, columns := range protectedColumns {
			for _, column := range columns {
				var n int
				if err := s.db.QueryRow("SELECT count(*) FROM "+table+" WHERE "+column+" LIKE ?", encryptedPrefix+"%").Scan(&n); err != nil {
					return err
				}
				if n > 0 {
					return fmt.Errorf("credentials.key is missing; restore the original key")
				}
			}
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return err
		}
		f, e := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, err = f.Write(key)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	} else if err != nil {
		return err
	}
	if len(key) != 32 {
		return fmt.Errorf("invalid credentials key")
	}
	if err = os.Chmod(keyPath, 0600); err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	s.secrets, err = cipher.NewGCM(block)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	migrated := false
	for table, columns := range protectedColumns {
		for _, column := range columns {
			rows, err := tx.Query("SELECT id, COALESCE(" + column + ", '') FROM " + table)
			if err != nil {
				return err
			}
			type row struct {
				id    int64
				value string
			}
			var entries []row
			for rows.Next() {
				var r row
				if err = rows.Scan(&r.id, &r.value); err != nil {
					rows.Close()
					return err
				}
				entries = append(entries, r)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			for _, r := range entries {
				if strings.HasPrefix(r.value, encryptedPrefix) {
					if _, err = s.open(r.value); err != nil {
						return fmt.Errorf("cannot decrypt %s.%s: %w", table, column, err)
					}
					continue
				}
				if r.value == "" {
					continue
				}
				value, err := s.seal(r.value)
				if err != nil {
					return err
				}
				if _, err = tx.Exec("UPDATE "+table+" SET "+column+"=? WHERE id=?", value, r.id); err != nil {
					return err
				}
				migrated = true
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Rebuild old pages so plaintext is not left in SQLite's free list.
	if migrated {
		_, err = s.db.Exec("VACUUM")
	}
	return err
}
func (s *Store) seal(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	nonce := make([]byte, s.secrets.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	encrypted := s.secrets.Seal(nonce, nonce, []byte(value), []byte(encryptedPrefix))
	return encryptedPrefix + base64.StdEncoding.EncodeToString(encrypted), nil
}
func (s *Store) open(value string) (string, error) {
	if !strings.HasPrefix(value, encryptedPrefix) {
		return value, nil
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, encryptedPrefix))
	if err != nil {
		return "", err
	}
	n := s.secrets.NonceSize()
	if len(data) < n {
		return "", fmt.Errorf("invalid encrypted value")
	}
	plain, err := s.secrets.Open(nil, data[:n], data[n:], []byte(encryptedPrefix))
	if err != nil {
		return "", fmt.Errorf("credential authentication failed")
	}
	return string(plain), nil
}
