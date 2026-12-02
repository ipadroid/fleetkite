package store

import (
	"database/sql"
	"errors"
)

type SSHProxy struct {
	Protocol, Address, Username, Password string
}

func (s *Store) GetSSHProxy(hostID int64) (SSHProxy, error) {
	var proxy SSHProxy
	err := s.db.QueryRow(`SELECT COALESCE(p.protocol,''), COALESCE(p.address,''), COALESCE(p.username,''), COALESCE(p.password,'')
		FROM hosts h LEFT JOIN host_ssh_proxies p ON p.host_id=h.id WHERE h.id=?`, hostID).
		Scan(&proxy.Protocol, &proxy.Address, &proxy.Username, &proxy.Password)
	if errors.Is(err, sql.ErrNoRows) {
		return proxy, ErrHostNotFound
	}
	if err == nil {
		proxy.Password, err = s.open(proxy.Password)
	}
	return proxy, err
}

func (s *Store) SaveSSHProxy(hostID int64, proxy SSHProxy, keepPassword bool) error {
	if proxy.Protocol == "" {
		_, err := s.db.Exec("DELETE FROM host_ssh_proxies WHERE host_id=?", hostID)
		return err
	}
	password, err := s.seal(proxy.Password)
	if err != nil {
		return err
	}
	result, err := s.db.Exec(`INSERT INTO host_ssh_proxies(host_id,protocol,address,username,password)
		SELECT id,?,?,?,? FROM hosts WHERE id=?
		ON CONFLICT(host_id) DO UPDATE SET protocol=excluded.protocol,address=excluded.address,username=excluded.username,
		password=CASE WHEN ? AND protocol=excluded.protocol AND address=excluded.address AND username=excluded.username
		THEN password ELSE excluded.password END`, proxy.Protocol, proxy.Address, proxy.Username, password, hostID, keepPassword)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err == nil && updated == 0 {
		return ErrHostNotFound
	}
	return err
}

func (s *Store) GetTerminalPresets() (string, error) {
	var payload string
	err := s.db.QueryRow("SELECT payload FROM terminal_presets WHERE id=1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "[]", nil
	}
	if err != nil {
		return "", err
	}
	return s.open(payload)
}

func (s *Store) SaveTerminalPresets(payload string) error {
	encoded, err := s.seal(payload)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO terminal_presets(id,payload) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, encoded)
	return err
}

func (s *Store) GetQuickCommands() (string, error) {
	return s.terminalCollection("SELECT payload FROM quick_commands WHERE id=1")
}

func (s *Store) SaveQuickCommands(payload string) error {
	return s.saveTerminalCollection(`INSERT INTO quick_commands(id,payload) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, payload)
}

func (s *Store) GetAutoRespondRules() (string, error) {
	return s.terminalCollection("SELECT payload FROM auto_respond_rules WHERE id=1")
}

func (s *Store) SaveAutoRespondRules(payload string) error {
	return s.saveTerminalCollection(`INSERT INTO auto_respond_rules(id,payload) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, payload)
}

func (s *Store) GetTerminalMacros() (string, error) {
	return s.terminalCollection("SELECT payload FROM terminal_macros WHERE id=1")
}

func (s *Store) SaveTerminalMacros(payload string) error {
	return s.saveTerminalCollection(`INSERT INTO terminal_macros(id,payload) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, payload)
}

func (s *Store) terminalCollection(query string) (string, error) {
	var payload string
	err := s.db.QueryRow(query).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.open(payload)
}

func (s *Store) saveTerminalCollection(query, payload string) error {
	encoded, err := s.seal(payload)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(query, encoded)
	return err
}

func (s *Store) InitializeQuickCommands(payload string) error {
	return s.saveTerminalCollection(`INSERT INTO quick_commands(id,payload) VALUES(1,?)
		ON CONFLICT(id) DO NOTHING`, payload)
}
