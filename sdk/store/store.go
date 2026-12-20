package store

import (
	"crypto/cipher"
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// GlobalConfig represents global default settings (store-local type)
type GlobalConfig struct {
	DefaultPort         int
	DefaultUser         string
	DefaultPassword     string
	DefaultKeyPath      string
	DefaultBecome       bool
	DefaultBecomeMethod string
	DefaultBecomeUser   string
	LogLevel            string
	LogFile             string
	WorkspaceDir        string
	Concurrency         int
	TimeoutSeconds      int
}

// Store is the SQLite data layer
type Store struct {
	db      *sql.DB
	dataDir string
	mu      sync.RWMutex
	secrets cipher.AEAD
}

// New creates a new Store
func New(dataDir string) (*Store, error) {
	// Ensure directory exists
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}

	if err := os.Chmod(dataDir, 0700); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dataDir, "fleetkite.db")
	f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	if err = os.Chmod(dbPath, 0600); err != nil {
		return nil, err
	}

	absoluteDB, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	sqlitePath := filepath.ToSlash(absoluteDB)
	if strings.HasPrefix(sqlitePath, "//") {
		// SQLite URI paths encode UNC paths with an empty authority.
		sqlitePath = "//" + sqlitePath
	}
	dsn := "file:" + (&url.URL{Path: sqlitePath}).EscapedPath() + "?_pragma=busy_timeout(5000)&_pragma=secure_delete(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	// Initialize schema
	if err := initSchema(db); err != nil {
		db.Close()
		return nil, err
	}

	s := &Store{db: db, dataDir: dataDir}
	if err := s.initSecrets(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// DB returns the underlying database connection
func (s *Store) DB() *sql.DB { return s.db }

// DataDir returns the base data directory
func (s *Store) DataDir() string { return s.dataDir }

// Close closes the database connection
func (s *Store) Close() error {
	return s.db.Close()
}

// GetGlobalConfig retrieves the global configuration
func (s *Store) GetGlobalConfig() (*GlobalConfig, error) {
	cfg := &GlobalConfig{}
	err := s.db.QueryRow(
		`SELECT default_port, default_user, default_password, default_key_path,
		 default_become, default_become_method, default_become_user, log_level, log_file,
		 COALESCE(workspace_dir, ''), concurrency, timeout_seconds
		 FROM global_config WHERE id = 1`,
	).Scan(&cfg.DefaultPort, &cfg.DefaultUser, &cfg.DefaultPassword, &cfg.DefaultKeyPath,
		&cfg.DefaultBecome, &cfg.DefaultBecomeMethod, &cfg.DefaultBecomeUser, &cfg.LogLevel, &cfg.LogFile,
		&cfg.WorkspaceDir, &cfg.Concurrency, &cfg.TimeoutSeconds)
	if err == sql.ErrNoRows {
		return &GlobalConfig{
			DefaultPort:         22,
			DefaultUser:         "root",
			DefaultBecomeMethod: "sudo",
			LogLevel:            "info",
			WorkspaceDir:        "",
			Concurrency:         5,
			TimeoutSeconds:      60,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.DefaultPassword, err = s.open(cfg.DefaultPassword)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// UpdateGlobalConfig saves the global configuration
func (s *Store) UpdateGlobalConfig(cfg *GlobalConfig) error {
	if cfg.Concurrency < 0 || cfg.TimeoutSeconds < 0 || int64(cfg.TimeoutSeconds) > math.MaxInt64/int64(time.Second) {
		return fmt.Errorf("invalid concurrency or timeout")
	}
	password, err := s.seal(cfg.DefaultPassword)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT OR REPLACE INTO global_config
		 (id, default_port, default_user, default_password, default_key_path,
		  default_become, default_become_method, default_become_user, log_level, log_file, workspace_dir, concurrency, timeout_seconds)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		 COALESCE(NULLIF(?, 0), (SELECT concurrency FROM global_config WHERE id = 1), 5),
		 COALESCE(NULLIF(?, 0), (SELECT timeout_seconds FROM global_config WHERE id = 1), 60))`,
		cfg.DefaultPort, cfg.DefaultUser, password, cfg.DefaultKeyPath,
		cfg.DefaultBecome, cfg.DefaultBecomeMethod, cfg.DefaultBecomeUser, cfg.LogLevel, cfg.LogFile,
		cfg.WorkspaceDir, cfg.Concurrency, cfg.TimeoutSeconds,
	)
	return err
}

func initSchema(db *sql.DB) error {
	schema := `
	CREATE TABLE IF NOT EXISTS vault_settings (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		passphrase TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS groups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		vars TEXT DEFAULT '{}',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS hosts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		notes TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL,
		port INTEGER DEFAULT 22,
		` + "user" + ` TEXT NOT NULL DEFAULT 'root',
		password TEXT,
		key_path TEXT,
		vars TEXT DEFAULT '{}',
		profile_os TEXT NOT NULL DEFAULT '',
		profile_payload TEXT NOT NULL DEFAULT '',
		profile_started_ns INTEGER NOT NULL DEFAULT 0,
		profile_revision INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS host_groups (
		host_id INTEGER,
		group_id INTEGER,
		PRIMARY KEY (host_id, group_id)
	);

	CREATE TABLE IF NOT EXISTS host_ssh_proxies (
		host_id INTEGER PRIMARY KEY,
		protocol TEXT NOT NULL,
		address TEXT NOT NULL,
		username TEXT NOT NULL,
		password TEXT NOT NULL
	);
	CREATE TRIGGER IF NOT EXISTS delete_host_ssh_proxy AFTER DELETE ON hosts
	BEGIN DELETE FROM host_ssh_proxies WHERE host_id=OLD.id; END;

	CREATE TABLE IF NOT EXISTS host_ssh_forwards (
		host_id INTEGER NOT NULL,
		rule_id TEXT NOT NULL,
		payload TEXT NOT NULL,
		PRIMARY KEY (host_id, rule_id)
	);
	CREATE TRIGGER IF NOT EXISTS delete_host_ssh_forwards AFTER DELETE ON hosts
	BEGIN DELETE FROM host_ssh_forwards WHERE host_id=OLD.id; END;

	CREATE TABLE IF NOT EXISTS project_automation (
		project_id INTEGER PRIMARY KEY,
		interval_seconds INTEGER NOT NULL DEFAULT 0,
		next_run INTEGER NOT NULL DEFAULT 0,
		hook_hash BLOB,
		check_mode INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT ''
	);

	CREATE TABLE IF NOT EXISTS scheduled_tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		cron_expr TEXT NOT NULL,
		target_type TEXT NOT NULL DEFAULT 'playbook',
		target_ref TEXT NOT NULL,
		check_mode INTEGER NOT NULL DEFAULT 0,
		extra_vars TEXT NOT NULL DEFAULT '',
		misfire_policy TEXT NOT NULL DEFAULT 'skip',
		notify_policy TEXT NOT NULL DEFAULT 'on_failure',
		notify_desktop INTEGER NOT NULL DEFAULT 1,
		next_run INTEGER NOT NULL DEFAULT 0,
		last_run_at INTEGER NOT NULL DEFAULT 0,
		last_execution_id INTEGER NOT NULL DEFAULT 0,
		last_status TEXT NOT NULL DEFAULT '',
		last_error TEXT NOT NULL DEFAULT '',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_scheduled_tasks_due ON scheduled_tasks(enabled, next_run);

	CREATE TABLE IF NOT EXISTS notification_channels (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE COLLATE NOCASE,
		kind TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		config_sealed TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS scheduled_task_channels (
		task_id INTEGER NOT NULL,
		channel_id INTEGER NOT NULL,
		PRIMARY KEY (task_id, channel_id),
		FOREIGN KEY (task_id) REFERENCES scheduled_tasks(id) ON DELETE CASCADE,
		FOREIGN KEY (channel_id) REFERENCES notification_channels(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS security_audit_reports (
		release_id INTEGER NOT NULL DEFAULT 0,
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		trigger_source TEXT NOT NULL DEFAULT 'manual',
		source_type TEXT NOT NULL DEFAULT 'builtin',
		playbook_id INTEGER NOT NULL DEFAULT 0,
		playbook_name TEXT NOT NULL DEFAULT '',
		scheduled_task_id INTEGER NOT NULL DEFAULT 0,
		scheduled_task_name TEXT NOT NULL DEFAULT '',
		target_summary TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'completed',
		total_hosts INTEGER NOT NULL DEFAULT 0,
		scanned_hosts INTEGER NOT NULL DEFAULT 0,
		unreachable_hosts INTEGER NOT NULL DEFAULT 0,
		average_score INTEGER NOT NULL DEFAULT 0,
		score_unavailable INTEGER NOT NULL DEFAULT 0,
		scored_hosts INTEGER NOT NULL DEFAULT 0,
		high_count INTEGER NOT NULL DEFAULT 0,
		medium_count INTEGER NOT NULL DEFAULT 0,
		low_count INTEGER NOT NULL DEFAULT 0,
		info_count INTEGER NOT NULL DEFAULT 0,
		pass_count INTEGER NOT NULL DEFAULT 0,
		payload TEXT NOT NULL DEFAULT '{}',
		started_at DATETIME NOT NULL,
		ended_at DATETIME NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_security_audit_created ON security_audit_reports(created_at DESC, id DESC);

	CREATE TABLE IF NOT EXISTS audit_plan_releases (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		plan_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		digest TEXT NOT NULL,
		payload TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_audit_plan_releases_plan_digest ON audit_plan_releases(plan_id, digest);

	CREATE TABLE IF NOT EXISTS security_audit_policy (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		payload TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS terminal_presets (
		id INTEGER PRIMARY KEY CHECK(id=1),
		payload TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS quick_commands (
		id INTEGER PRIMARY KEY CHECK(id=1),
		payload TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS auto_respond_rules (
		id INTEGER PRIMARY KEY CHECK(id=1),
		payload TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS terminal_macros (
		id INTEGER PRIMARY KEY CHECK(id=1),
		payload TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS ssh_credentials (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE COLLATE NOCASE,
		user TEXT NOT NULL,
		method TEXT NOT NULL CHECK(method IN ('password', 'key', 'both')),
		password TEXT NOT NULL DEFAULT '',
		key_path TEXT NOT NULL DEFAULT ''
	);

	CREATE TABLE IF NOT EXISTS projects (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		config TEXT,
		inventory_id INTEGER,
		audit_protocol INTEGER NOT NULL DEFAULT 0,
		pinned INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TRIGGER IF NOT EXISTS delete_project_automation AFTER DELETE ON projects
	BEGIN DELETE FROM project_automation WHERE project_id=OLD.id; END;

	CREATE TRIGGER IF NOT EXISTS delete_project_scheduled_tasks AFTER DELETE ON projects
	BEGIN
		DELETE FROM scheduled_task_channels WHERE task_id IN (
			SELECT id FROM scheduled_tasks WHERE target_type='playbook' AND target_ref=CAST(OLD.id AS TEXT)
		);
		DELETE FROM scheduled_tasks WHERE target_type='playbook' AND target_ref=CAST(OLD.id AS TEXT);
	END;

	CREATE TRIGGER IF NOT EXISTS delete_scheduled_task_channels AFTER DELETE ON scheduled_tasks
	BEGIN DELETE FROM scheduled_task_channels WHERE task_id=OLD.id; END;

	CREATE TRIGGER IF NOT EXISTS delete_notification_channel_links AFTER DELETE ON notification_channels
	BEGIN DELETE FROM scheduled_task_channels WHERE channel_id=OLD.id; END;

	CREATE TABLE IF NOT EXISTS project_bundles (
		project_id INTEGER PRIMARY KEY,
		directory TEXT NOT NULL UNIQUE,
		FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS executions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL,
		status TEXT DEFAULT 'pending',
		summary TEXT DEFAULT '{}',
		log_path TEXT,
		started_at DATETIME,
		ended_at DATETIME,
		heartbeat_ns INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS execution_details (
		execution_id INTEGER PRIMARY KEY,
		payload TEXT NOT NULL,
		FOREIGN KEY (execution_id) REFERENCES executions(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS execution_checkpoints (
		id INTEGER PRIMARY KEY,
		execution_id INTEGER NOT NULL,
		payload TEXT NOT NULL,
		FOREIGN KEY (execution_id) REFERENCES executions(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS plays (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		playbook_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		hosts TEXT NOT NULL DEFAULT 'all',
		vars TEXT DEFAULT '{}',
		sort_order INTEGER DEFAULT 0,
		FOREIGN KEY (playbook_id) REFERENCES projects(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		playbook_id INTEGER NOT NULL,
		play_id INTEGER,
		name TEXT NOT NULL,
		action_type TEXT NOT NULL,
		action_args TEXT DEFAULT '{}',
		when_cond TEXT DEFAULT '',
		tags TEXT DEFAULT '',
		loop_text TEXT DEFAULT '',
		retries INTEGER DEFAULT 0,
		delay INTEGER DEFAULT 0,
		ignore_errors INTEGER DEFAULT 0,
		sort_order INTEGER DEFAULT 0,
		FOREIGN KEY (playbook_id) REFERENCES projects(id) ON DELETE CASCADE,
		FOREIGN KEY (play_id) REFERENCES plays(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS roles (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		tasks_path TEXT DEFAULT '',
		vars_path TEXT DEFAULT '',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS global_config (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		default_port INTEGER DEFAULT 22,
		default_user TEXT DEFAULT 'root',
		default_password TEXT DEFAULT '',
		default_key_path TEXT DEFAULT '',
		default_become INTEGER DEFAULT 0,
		default_become_method TEXT DEFAULT 'sudo',
		default_become_user TEXT DEFAULT 'root',
		log_level TEXT DEFAULT 'info',
		log_file TEXT DEFAULT '',
		workspace_dir TEXT DEFAULT '',
		concurrency INTEGER NOT NULL DEFAULT 5,
		timeout_seconds INTEGER NOT NULL DEFAULT 60
	);

	CREATE INDEX IF NOT EXISTS idx_executions_project ON executions(project_id);
	CREATE INDEX IF NOT EXISTS idx_executions_status ON executions(status);
	CREATE INDEX IF NOT EXISTS idx_execution_checkpoints_run ON execution_checkpoints(execution_id, id);
	CREATE INDEX IF NOT EXISTS idx_hosts_ip ON hosts(ip);
	CREATE INDEX IF NOT EXISTS idx_plays_playbook ON plays(playbook_id);
	CREATE INDEX IF NOT EXISTS idx_tasks_playbook ON tasks(playbook_id);
	`
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// Add columns to existing databases without replacing saved settings or host records.
	if err := addMissingColumns(db, "global_config", []schemaColumn{
		{"workspace_dir", "TEXT DEFAULT ''"},
		{"concurrency", "INTEGER NOT NULL DEFAULT 5"},
		{"timeout_seconds", "INTEGER NOT NULL DEFAULT 60"},
	}); err != nil {
		return err
	}
	if err := addMissingColumns(db, "executions", []schemaColumn{
		{"heartbeat_ns", "INTEGER NOT NULL DEFAULT 0"},
		{"trigger_source", "TEXT NOT NULL DEFAULT 'manual'"},
		{"scheduled_task_id", "INTEGER NOT NULL DEFAULT 0"},
		{"scheduled_task_name", "TEXT NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}
	if err := addMissingColumns(db, "security_audit_reports", []schemaColumn{
		{"release_id", "INTEGER NOT NULL DEFAULT 0"},
		{"source_type", "TEXT NOT NULL DEFAULT 'builtin'"},
		{"playbook_id", "INTEGER NOT NULL DEFAULT 0"},
		{"playbook_name", "TEXT NOT NULL DEFAULT ''"},
		{"score_unavailable", "INTEGER NOT NULL DEFAULT 0"},
		{"scored_hosts", "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_previous_audit_plan ON security_audit_reports(playbook_id,id DESC) WHERE release_id > 0"); err != nil {
		return err
	}
	if err := addMissingColumns(db, "projects", []schemaColumn{
		{"audit_protocol", "INTEGER NOT NULL DEFAULT 0"},
		{"pinned", "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}
	if err := addMissingColumns(db, "hosts", []schemaColumn{
		{"name", "TEXT NOT NULL DEFAULT ''"},
		{"notes", "TEXT NOT NULL DEFAULT ''"},
		{"profile_os", "TEXT NOT NULL DEFAULT ''"},
		{"profile_payload", "TEXT NOT NULL DEFAULT ''"},
		{"profile_started_ns", "INTEGER NOT NULL DEFAULT 0"},
		{"profile_revision", "INTEGER NOT NULL DEFAULT 0"},
		{"auth_mode", "TEXT NOT NULL DEFAULT ''"},
		{"credential_id", "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}
	if err := addMissingColumns(db, "ssh_credentials", []schemaColumn{
		{"key_passphrase", "TEXT NOT NULL DEFAULT ''"},
		{"use_ssh_agent", "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}

	// SQLite serializes writers. These guards also apply across desktop and web processes.
	_, err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_hosts_credential ON hosts(credential_id);
		CREATE TRIGGER IF NOT EXISTS check_host_credential_insert BEFORE INSERT ON hosts
		WHEN NEW.credential_id <> 0 AND NOT EXISTS (SELECT 1 FROM ssh_credentials WHERE id=NEW.credential_id)
		BEGIN SELECT RAISE(ABORT, 'SSH credential no longer exists'); END;
		CREATE TRIGGER IF NOT EXISTS check_host_credential_update BEFORE UPDATE OF credential_id ON hosts
		WHEN NEW.credential_id <> 0 AND NOT EXISTS (SELECT 1 FROM ssh_credentials WHERE id=NEW.credential_id)
		BEGIN SELECT RAISE(ABORT, 'SSH credential no longer exists'); END;
		CREATE TRIGGER IF NOT EXISTS check_credential_in_use BEFORE DELETE ON ssh_credentials
		WHEN EXISTS (SELECT 1 FROM hosts WHERE credential_id=OLD.id)
		BEGIN SELECT RAISE(ABORT, 'SSH credential is still in use'); END;
	`)
	return err
}

type schemaColumn struct{ name, definition string }

func addMissingColumns(db *sql.DB, table string, columns []schemaColumn) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	present := make(map[string]bool)
	for rows.Next() {
		var ordinal, notNull, primaryKey int
		var name, kind string
		var defaultValue sql.NullString
		if err := rows.Scan(&ordinal, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		present[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, column := range columns {
		if !present[column.name] {
			if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + column.name + " " + column.definition); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
