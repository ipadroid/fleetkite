package sdk

import (
	"archive/zip"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestImportYAMLUsesExistingWorkspaceAndDoesNotReplaceProjects(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	dir := t.TempDir()
	file := filepath.Join(dir, "deployment.yaml")
	original := "# keep my comment\n- name: Example\n  hosts: all\n  tasks: [{type: debug, args: {msg: hello}}]\n"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := client.ImportProject(file)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.ImportProject(file)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := client.GetProject(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Config != original || saved.Name != "deployment" || saved.BundleDirectory != "" || second.Name != "deployment (2)" {
		t.Fatalf("unexpected stored import: %s and %s", saved.Name, second.Name)
	}

	if err := os.WriteFile(file, []byte("plays: [broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ImportProject(file); err == nil {
		t.Fatal("invalid YAML was imported")
	}
	projects, err := client.ListProjects()
	if err != nil || len(projects) != 2 {
		t.Fatalf("invalid import changed the project list: %v", err)
	}
}

func TestWrappedZIPUsesIsolatedAssetsAndMigratesAgain(t *testing.T) {
	host, port, key, _ := sdkReviewSSH(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := util.AddKnownHost(host, port, key, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}

	source, cleanup := setupTestSDK(t)
	defer cleanup()
	shared := t.TempDir()
	sharedRole := filepath.Join(shared, "roles", "overlapping")
	if err := os.MkdirAll(filepath.Join(sharedRole, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRole, "tasks", "main.yml"), []byte("- type: fail\n  args: {msg: shared role used}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := source.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: shared}); err != nil {
		t.Fatal(err)
	}
	if _, err := source.CreateHost(&Host{IP: host, Port: port, User: "fixture", Password: "fixture-password"}); err != nil {
		t.Fatal(err)
	}

	wrapped := filepath.Join(t.TempDir(), "portable.zip")
	writeImportZip(t, wrapped, []importFixtureFile{
		{name: "Portable/playbook.yml", text: `plays:
- name: Portable project
  hosts: all
  roles: [overlapping]
  tasks:
  - name: Use bundled task
    type: include_tasks
    args: {file: tasks/fixture.yml}
  - type: assert
    args: {that: "source_role == 'bundle' && included_number == 42 && shared_number == 7"}
`},
		{name: "Portable/roles/overlapping/tasks/main.yml", text: "- type: set_fact\n  args: {source_role: bundle}\n"},
		{name: "Portable/tasks/fixture.yml", text: "- type: include_vars\n  args: {file: ../fixtures/values.yml}\n"},
		{name: "Portable/fixtures/values.yml", text: "included_number: 42\n"},
		{name: "Portable/group_vars/all.yml", text: "shared_number: 7\n"},
		{name: "__MACOSX/._Portable", text: "archive metadata"},
	})
	imported, err := source.ImportProject(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if imported.BundleDirectory == "" || strings.HasPrefix(imported.BundleDirectory, shared+string(os.PathSeparator)) {
		t.Fatal("ZIP did not get its own project workspace")
	}
	if _, err := os.Stat(filepath.Join(imported.BundleDirectory, "playbook.yml")); !os.IsNotExist(err) {
		t.Fatalf("entry playbook was left outside the encrypted project record: %v", err)
	}
	if err := source.UpdateProject(imported.ID, &Project{Name: imported.Name, Config: imported.Config + "\n# edited after import\n"}); err != nil {
		t.Fatal(err)
	}
	if err := source.Runner().Execute(context.Background(), imported.ID, nil); err != nil {
		t.Fatalf("desktop execution did not use bundled roles and variables: %v", err)
	}

	migration := filepath.Join(t.TempDir(), "migrated.zip")
	out, err := os.Create(migration)
	if err != nil {
		t.Fatal(err)
	}
	writeErr := source.WriteProjectBundle(out, imported.ID, true)
	closeErr := out.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("re-export failed: %v, %v", writeErr, closeErr)
	}

	destination, cleanupDestination := setupTestSDK(t)
	defer cleanupDestination()
	migrated, err := destination.ImportProject(migration)
	if err != nil {
		t.Fatal(err)
	}
	if migrated.BundleDirectory == imported.BundleDirectory {
		t.Fatal("migration kept the source machine's asset directory")
	}
	hosts, err := destination.ListHosts()
	if err != nil || len(hosts) != 0 {
		t.Fatalf("project import changed the shared inventory: %v", err)
	}
	if err := destination.Runner().Execute(context.Background(), migrated.ID, nil); err != nil {
		t.Fatalf("imported inventory and assets did not survive migration: %v", err)
	}
	if err := destination.DeleteProject(migrated.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(migrated.BundleDirectory); !os.IsNotExist(err) {
		t.Fatalf("deleted project left its imported files behind: %v", err)
	}
	if _, err := os.Stat(imported.BundleDirectory); err != nil {
		t.Fatal("deleting the migrated project removed the source assets", err)
	}
}

func TestImportRejectsUnsafeOrIncompleteZIPWithoutCreatingProject(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	playbook := importFixtureFile{name: "playbook.yml", text: "plays: [{hosts: all, tasks: []}]"}
	cases := []struct {
		name  string
		files []importFixtureFile
	}{
		{"traversal", []importFixtureFile{playbook, {name: "../outside", text: "must not write"}}},
		{"absolute", []importFixtureFile{playbook, {name: "/tmp/outside", text: "must not write"}}},
		{"Windows path", []importFixtureFile{playbook, {name: `C:\outside`, text: "must not write"}}},
		{"symlink", []importFixtureFile{playbook, {name: "link", text: "../outside", mode: os.ModeSymlink | 0777}}},
		{"duplicate", []importFixtureFile{playbook, {name: "PLAYBOOK.yml", text: "duplicate"}}},
		{"missing entry", []importFixtureFile{{name: "notes.txt", text: "nothing to import"}}},
		{"ambiguous entry", []importFixtureFile{playbook, {name: "config.yml", text: playbook.text}}},
		{"conflicting files", []importFixtureFile{playbook, {name: "asset", text: "file"}, {name: "asset/file", text: "conflict"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "unusable.zip")
			writeImportZip(t, file, tc.files)
			if _, err := client.ImportProject(file); err == nil {
				t.Fatal("invalid ZIP was imported")
			}
			projects, err := client.ListProjects()
			if err != nil || len(projects) != 0 {
				t.Fatalf("invalid ZIP changed the project list: %v", err)
			}
			entries, err := os.ReadDir(client.Store().ProjectBundlesDir())
			if err != nil && !os.IsNotExist(err) || len(entries) != 0 {
				t.Fatalf("invalid ZIP left staged assets: %v", err)
			}
		})
	}
}

type importFixtureFile struct {
	name string
	text string
	mode fs.FileMode
}

func writeImportZip(t *testing.T, dest string, files []importFixtureFile) {
	t.Helper()
	out, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	archive := zip.NewWriter(out)
	for _, file := range files {
		header := &zip.FileHeader{Name: file.name, Method: zip.Deflate}
		if file.mode != 0 {
			header.SetMode(file.mode)
		}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatalf("create fixture entry %s: %v", file.name, err)
		}
		if _, err := fmt.Fprint(entry, file.text); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}
