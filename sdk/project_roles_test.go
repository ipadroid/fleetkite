package sdk

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestProjectRolesRunAndMigrateWithSameNamedPublicRole(t *testing.T) {
	host, port, key, _ := sdkReviewSSH(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := util.AddKnownHost(host, port, key, filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	source, cleanup := setupTestSDK(t)
	defer cleanup()
	workspace := t.TempDir()
	if err := source.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: workspace}); err != nil {
		t.Fatal(err)
	}
	publicTasks := filepath.Join(workspace, "roles", "common", "tasks", "main.yml")
	writeRoleFixture(t, publicTasks, "- type: set_fact\n  args: {source_role: public}\n")
	writeRoleFixture(t, filepath.Join(workspace, "fixtures", "global.yml"), "work_value: 42\n")
	if _, err := source.CreateHost(&Host{IP: host, Port: port, User: "fixture", Password: "fixture-password"}); err != nil {
		t.Fatal(err)
	}
	create := func(name, want string) int64 {
		t.Helper()
		id, err := source.CreateProject(&Project{Name: name, Config: fmt.Sprintf(`plays:
- name: Scoped role
  hosts: all
  roles: [common]
  tasks:
  - type: include_vars
    args: {file: fixtures/global.yml}
  - type: assert
    args: {that: "source_role == '%s' && work_value == 42"}
`, want)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	private, public := create("Private role", "private"), create("Public lookup", "public")
	role := &ProjectRoleFiles{TasksContent: "- type: include_vars\n  args: {file: files/source.yml}\n"}
	if err := source.SaveProjectRole(private, "common", true, role); err != nil {
		t.Fatal(err)
	}
	writeRoleFixture(t, filepath.Join(source.store.ProjectRolesDir(private), "roles", "common", "files", "source.yml"), "source_role: private\n")
	if err := source.SaveProjectRole(private, "draft", true, &ProjectRoleFiles{TasksContent: "# draft role\n"}); err != nil {
		t.Fatal(err)
	}
	if err := source.SaveProjectRole(private, "common", true, &ProjectRoleFiles{}); err == nil {
		t.Fatal("a duplicate scoped role overwrote the original")
	}
	for _, id := range []int64{private, public} {
		if err := source.Runner().Execute(context.Background(), id, nil); err != nil {
			t.Fatalf("execute role for project %d: %v", id, err)
		}
	}
	var archive bytes.Buffer
	if err := source.WriteProjectBundle(&archive, private, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "migrated.zip")
	if err := os.WriteFile(path, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	destination, cleanupDestination := setupTestSDK(t)
	defer cleanupDestination()
	imported, err := destination.ImportProject(path)
	if err != nil {
		t.Fatal(err)
	}
	roles, err := destination.ListProjectRoles(imported.ID)
	if err != nil || roles["common"] == "" || roles["draft"] == "" {
		t.Fatalf("roles did not survive migration: %v, %v", roles, err)
	}
	if err := destination.Runner().Execute(context.Background(), imported.ID, nil); err != nil {
		t.Fatalf("execute migrated project with its role assets: %v", err)
	}
	if err := source.DeleteProject(private); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source.store.ProjectRolesDir(private)); !os.IsNotExist(err) {
		t.Fatalf("project role directory left behind: %v", err)
	}
	if _, err := os.Stat(publicTasks); err != nil {
		t.Fatal(err)
	}
}

func TestEditImportedRoleAndCopyPublicRoleIndependently(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	path := filepath.Join(t.TempDir(), "roles.zip")
	writeImportZip(t, path, []importFixtureFile{
		{name: "playbook.yml", text: "plays: [{hosts: all, roles: [existing]}]\n"},
		{name: "roles/existing/tasks/main.yaml", text: "- type: debug\n  args: {msg: old}\n"},
		{name: "roles/existing/templates/custom.j2", text: "original template"},
	})
	p, err := client.ImportProject(path)
	if err != nil {
		t.Fatal(err)
	}
	files, err := client.GetProjectRole(p.ID, "existing")
	if err != nil || files == nil {
		t.Fatalf("read existing imported role: %v", err)
	}
	files.TasksContent = "- type: debug\n  args: {msg: edited}\n"
	if err := client.SaveProjectRole(p.ID, "existing", false, files); err != nil {
		t.Fatal(err)
	}
	edited, err := os.ReadFile(filepath.Join(p.BundleDirectory, "roles/existing/tasks/main.yaml"))
	if err != nil || string(edited) != files.TasksContent {
		t.Fatalf("edit lost original YAML filename: %s, %v", edited, err)
	}
	asset, err := os.ReadFile(filepath.Join(p.BundleDirectory, "roles/existing/templates/custom.j2"))
	if err != nil || string(asset) != "original template" {
		t.Fatalf("editing entry files lost a role asset: %s, %v", asset, err)
	}
	publicRoot := t.TempDir()
	publicTasks := filepath.Join(publicRoot, "tasks", "main.yml")
	writeRoleFixture(t, publicTasks, "[]\n")
	writeRoleFixture(t, filepath.Join(publicRoot, "files", "payload.txt"), "public payload")
	id, err := client.CreateRole(&Role{Name: "copy_source", TasksPath: publicTasks})
	if err != nil {
		t.Fatal(err)
	}
	name, err := client.CopyPublicRoleToProject(p.ID, id)
	if err != nil || name != "copy_source" {
		t.Fatalf("copy role: %q, %v", name, err)
	}
	writeRoleFixture(t, publicTasks, "# changed after copy\n")
	copied, err := client.GetProjectRole(p.ID, name)
	if err != nil || copied.TasksContent != "[]\n" {
		t.Fatalf("project copy depends on the public role: %+v, %v", copied, err)
	}
	payload, err := os.ReadFile(filepath.Join(p.BundleDirectory, "roles/copy_source/files/payload.txt"))
	if err != nil || string(payload) != "public payload" {
		t.Fatalf("copy lost a role asset: %s, %v", payload, err)
	}
	if _, err := client.CopyPublicRoleToProject(p.ID, id); err == nil {
		t.Fatal("a second copy overwrote project files")
	}
	if err := client.SaveProjectRole(p.ID, "../outside", true, &ProjectRoleFiles{}); err == nil {
		t.Fatal("role name escaped project scope")
	}
}

func writeRoleFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
