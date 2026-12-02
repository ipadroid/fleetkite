package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCredentialEncryptionMigrationAndReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateHost(&Host{IP: "127.0.0.1", User: "root", Password: "ssh-secret-review", Vars: `{"password":"vars-secret-review"}`})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateGlobalConfig(&GlobalConfig{DefaultPassword: "global-secret-review"}); err != nil {
		t.Fatal(err)
	}
	pid, err := s.CreateProject(&Project{Name: "secret", Config: "global:\n  default_password: yaml-secret-review"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"SELECT password FROM hosts", "SELECT default_password FROM global_config", "SELECT config FROM projects"} {
		var raw string
		if err = s.DB().QueryRow(q).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(raw, encryptedPrefix) {
			t.Fatalf("plaintext persisted by %s", q)
		}
	}
	if _, err = s.DB().Exec("UPDATE hosts SET password='legacy-secret-review' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.GetHost(id)
	if err != nil || host.Password != "legacy-secret-review" || !strings.Contains(host.Vars, "vars-secret-review") {
		t.Fatalf("bad migration: %+v %v", host, err)
	}
	defaults, err := s.GetGlobalConfig()
	if err != nil || defaults.DefaultPassword != "global-secret-review" {
		t.Fatal("default password did not survive restart", err)
	}
	project, err := s.GetProject(pid)
	if err != nil || !strings.Contains(project.Config, "yaml-secret-review") {
		t.Fatal("project encryption round trip", err)
	}
	s.Close()
	bytes, err := os.ReadFile(filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"ssh-secret-review", "legacy-secret-review", "global-secret-review", "vars-secret-review", "yaml-secret-review"} {
		if strings.Contains(string(bytes), secret) {
			t.Fatalf("plaintext retained on disk: %s", secret)
		}
	}
	for _, name := range []string{"fleetkite.db", "credentials.key"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("insecure mode for %s: %v", name, info.Mode())
		}
	}
	if err = os.Remove(filepath.Join(dir, "credentials.key")); err != nil {
		t.Fatal(err)
	}
	if _, err = New(dir); err == nil {
		t.Fatal("missing key must fail without replacing it")
	}
	if _, err = os.Stat(filepath.Join(dir, "credentials.key")); !os.IsNotExist(err) {
		t.Fatal("missing key silently replaced")
	}
}

func TestGroupVarsAndLegacyHostGroups(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gid, err := s.CreateGroup(&Group{Name: "web", Vars: `{"port":8080}`})
	if err != nil {
		t.Fatal(err)
	}
	group, err := s.GetGroup(gid)
	if err != nil || group.Vars != `{"port":8080}` {
		t.Fatalf("group vars incorrectly serialized: %+v %v", group, err)
	}
	id, err := s.CreateHost(&Host{IP: "host", User: "root", Vars: `{"groups":[1]}`})
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.GetHost(id)
	if err != nil || len(host.GroupIDs) != 1 || host.GroupIDs[0] != gid {
		t.Fatalf("legacy membership lost during encryption: %+v %v", host, err)
	}
}

func TestGlobalConfigMigrationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	base := GlobalConfig{DefaultUser: "deploy", DefaultPassword: "fixture-password", WorkspaceDir: "/tmp/workspace", DefaultBecome: true, DefaultBecomeUser: "other-user"}
	if err := s.UpdateGlobalConfig(&base); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"concurrency", "timeout_seconds"} {
		if _, err := s.DB().Exec("ALTER TABLE global_config DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := s.GetGlobalConfig()
	if err != nil {
		t.Fatal(err)
	}
	base.Concurrency, base.TimeoutSeconds = 5, 60
	if *migrated != base {
		t.Fatal("migration changed saved settings or did not add engine defaults")
	}
	migrated.Concurrency, migrated.TimeoutSeconds = 11, 45
	if err := s.UpdateGlobalConfig(migrated); err != nil {
		t.Fatal(err)
	}
	legacyClient := base
	legacyClient.Concurrency, legacyClient.TimeoutSeconds = 0, 0
	legacyClient.DefaultUser = "another-user"
	if err := s.UpdateGlobalConfig(&legacyClient); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	saved, err := s.GetGlobalConfig()
	if err != nil {
		t.Fatal(err)
	}
	migrated.DefaultUser = legacyClient.DefaultUser
	if *saved != *migrated {
		t.Fatal("reopening the database lost saved engine settings")
	}
}

func TestStoreReopensDuringCheckpointWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Test #1 & review")
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(ctx, "ROLLBACK")
	if _, err := conn.ExecContext(ctx, "INSERT INTO executions (project_id, status) VALUES (1, 'running')"); err != nil {
		t.Fatal(err)
	}
	openResult := make(chan error, 1)
	go func() {
		reader, err := New(dir)
		if err == nil {
			err = reader.Close()
		}
		openResult <- err
	}()
	select {
	case err := <-openResult:
		t.Fatalf("second instance returned while the writer held the database: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-openResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("second instance did not open after the writer committed")
	}
}
