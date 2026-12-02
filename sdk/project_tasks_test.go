package sdk

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestProjectTaskFilesBundleDualScope(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	zipPath := filepath.Join(t.TempDir(), "project-tasks.zip")
	writeImportZip(t, zipPath, []importFixtureFile{
		{name: "playbook.yml", text: `plays:
  - name: Main Play
    hosts: all
    tasks:
      - name: Include core
        type: include_tasks
        args:
          file: tasks/core.yml
      - name: Block task
        type: block
        block:
          - name: Missing ref
            type: include_tasks
            args:
              file: tasks/missing.yml
        rescue:
          - name: Cycle start
            type: include_tasks
            args:
              file: tasks/cycle_a.yml
        always:
          - name: Dynamic skip
            type: include_tasks
            args:
              file: "tasks/{{ env }}.yml"
        compensate:
          - name: Role path ignored
            type: include_tasks
            args:
              file: roles/common/tasks/main.yml
    handlers:
      - name: Handler ref
        type: include_tasks
        args:
          file: handlers_tasks/reload.yaml
`},
		{name: "tasks/core.yml", text: `- name: Include fixture via relative parent
  type: include_tasks
  args:
    file: ../fixtures/included.yml
`},
		{name: "fixtures/included.yml", text: "- type: debug\n  args: {msg: included}\n"},
		{name: "tasks/extra.yml", text: "- type: debug\n  args: {msg: extra}\n"},
		{name: "tasks/sub/helper.yaml", text: "- type: debug\n  args: {msg: helper}\n"},
		{name: "tasks/cycle_a.yml", text: "- type: include_tasks\n  args: {file: cycle_b.yml}\n"},
		{name: "tasks/cycle_b.yml", text: "- type: include_tasks\n  args: {file: cycle_a.yml}\n"},
		{name: "roles/common/tasks/main.yml", text: "- type: debug\n"},
	})

	imported, err := client.ImportProject(zipPath)
	if err != nil {
		t.Fatal(err)
	}

	got, err := client.ListProjectTaskFiles(imported.ID)
	if err != nil {
		t.Fatalf("ListProjectTaskFiles failed: %v", err)
	}
	want := []ProjectTaskFileEntry{
		{Path: "tasks/core.yml", Source: "tasks_dir", Exists: true, Referenced: true, Location: "bundle"},
		{Path: "tasks/cycle_a.yml", Source: "tasks_dir", Exists: true, Referenced: true, Location: "bundle"},
		{Path: "tasks/cycle_b.yml", Source: "tasks_dir", Exists: true, Referenced: true, Location: "bundle"},
		{Path: "tasks/extra.yml", Source: "tasks_dir", Exists: true, Referenced: false, Location: "bundle"},
		{Path: "tasks/sub/helper.yaml", Source: "tasks_dir", Exists: true, Referenced: false, Location: "bundle"},
		{Path: "fixtures/included.yml", Source: "referenced", Exists: true, Referenced: true, Location: "bundle"},
		{Path: "handlers_tasks/reload.yaml", Source: "referenced", Exists: false, Referenced: true, Location: "none"},
		{Path: "tasks/missing.yml", Source: "referenced", Exists: false, Referenced: true, Location: "none"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected bundle task file list:\ngot:  %+v\nwant: %+v", got, want)
	}

	// 读取、写入、createOnly、重命名、删除验证
	text, err := client.ReadProjectTaskFile(imported.ID, "fixtures/included.yml")
	if err != nil || !strings.Contains(text, "included") {
		t.Fatalf("ReadProjectTaskFile failed: %q, %v", text, err)
	}
	if err := client.SaveProjectTaskFile(imported.ID, "tasks/extra.yml", "dup", true); err == nil {
		t.Fatal("expected createOnly=true to reject existing task file")
	}
	if err := client.SaveProjectTaskFile(imported.ID, "tasks/new_step.yml", "- type: debug\n", true); err != nil {
		t.Fatalf("SaveProjectTaskFile create failed: %v", err)
	}
	if err := client.RenameProjectTaskFile(imported.ID, "tasks/new_step.yml", "tasks/sub/renamed_step.yaml"); err != nil {
		t.Fatalf("RenameProjectTaskFile failed: %v", err)
	}
	if err := client.DeleteProjectTaskFile(imported.ID, "tasks/sub/renamed_step.yaml"); err != nil {
		t.Fatalf("DeleteProjectTaskFile failed: %v", err)
	}
}

func TestProjectTaskFilesPlainIsolationAndWorkspaceFallback(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	wsDir := t.TempDir()
	if err := client.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: wsDir}); err != nil {
		t.Fatal(err)
	}

	// 在全局共享工作区放入任务文件
	wsShared := filepath.Join(wsDir, "tasks", "shared.yml")
	wsFixture := filepath.Join(wsDir, "fixtures", "ws_only.yml")
	writeRoleFixture(t, wsShared, "- type: debug\n  args: {msg: from_workspace}\n")
	writeRoleFixture(t, wsFixture, "- type: debug\n  args: {msg: ws_fixture}\n")

	projID, err := client.CreateProject(&Project{
		Name: "Plain Isolation",
		Config: `tasks:
  - name: Shared task
    type: include_tasks
    args:
      file: tasks/shared.yml
  - name: Nested block
    type: block
    block:
      - name: Workspace fixture
        type: include_tasks
        args:
          file: fixtures/ws_only.yml
      - name: Missing ref
        type: include_tasks
        args:
          file: tasks/absent.yml
`,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 初始状态：私有目录尚无文件，读取应回退全局工作区
	list1, err := client.ListProjectTaskFiles(projID)
	if err != nil {
		t.Fatal(err)
	}
	want1 := []ProjectTaskFileEntry{
		{Path: "fixtures/ws_only.yml", Source: "referenced", Exists: true, Referenced: true, Location: "workspace"},
		{Path: "tasks/absent.yml", Source: "referenced", Exists: false, Referenced: true, Location: "none"},
		{Path: "tasks/shared.yml", Source: "referenced", Exists: true, Referenced: true, Location: "workspace"},
	}
	if !reflect.DeepEqual(list1, want1) {
		t.Fatalf("unexpected initial plain task list:\ngot:  %+v\nwant: %+v", list1, want1)
	}
	readShared, err := client.ReadProjectTaskFile(projID, "tasks/shared.yml")
	if err != nil || !strings.Contains(readShared, "from_workspace") {
		t.Fatalf("expected workspace fallback read, got %q, %v", readShared, err)
	}

	// 2. 写入 tasks/shared.yml：应写入项目私有目录并保持全局工作区原文件不变
	if err := client.SaveProjectTaskFile(projID, "tasks/shared.yml", "- type: debug\n  args: {msg: from_private}\n", false); err != nil {
		t.Fatalf("SaveProjectTaskFile failed: %v", err)
	}
	wsAfter, err := os.ReadFile(wsShared)
	if err != nil || !strings.Contains(string(wsAfter), "from_workspace") {
		t.Fatalf("workspace file was modified! content=%q, err=%v", string(wsAfter), err)
	}
	privContent, err := client.ReadProjectTaskFile(projID, "tasks/shared.yml")
	if err != nil || !strings.Contains(privContent, "from_private") {
		t.Fatalf("expected private override read, got %q, %v", privContent, err)
	}

	// 3. 再次列出：tasks/shared.yml 应进入 tasks_dir 且 Location 为 private，Referenced 仍为 true
	list2, err := client.ListProjectTaskFiles(projID)
	if err != nil {
		t.Fatal(err)
	}
	want2 := []ProjectTaskFileEntry{
		{Path: "tasks/shared.yml", Source: "tasks_dir", Exists: true, Referenced: true, Location: "private"},
		{Path: "fixtures/ws_only.yml", Source: "referenced", Exists: true, Referenced: true, Location: "workspace"},
		{Path: "tasks/absent.yml", Source: "referenced", Exists: false, Referenced: true, Location: "none"},
	}
	if !reflect.DeepEqual(list2, want2) {
		t.Fatalf("unexpected list after private override:\ngot:  %+v\nwant: %+v", list2, want2)
	}

	// 4. 重命名/删除绝不能操作全局工作区文件
	if err := client.RenameProjectTaskFile(projID, "fixtures/ws_only.yml", "fixtures/ws_renamed.yml"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected rename of workspace-only file to fail with not exist, got %v", err)
	}
	if err := client.DeleteProjectTaskFile(projID, "fixtures/ws_only.yml"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected delete of workspace-only file to fail with not exist, got %v", err)
	}
	if _, err := os.Stat(wsFixture); err != nil {
		t.Fatalf("workspace fixture should still exist: %v", err)
	}

	// 5. 私有目录内的重命名与删除正常生效
	if err := client.RenameProjectTaskFile(projID, "tasks/shared.yml", "tasks/private_renamed.yml"); err != nil {
		t.Fatalf("RenameProjectTaskFile on private file failed: %v", err)
	}
	if err := client.DeleteProjectTaskFile(projID, "tasks/private_renamed.yml"); err != nil {
		t.Fatalf("DeleteProjectTaskFile on private file failed: %v", err)
	}
}

func TestProjectTaskFilesSecurityAndValidation(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	projID, err := client.CreateProject(&Project{Name: "Security", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}

	rejected := []string{
		"", ".", "../outside.yml", "tasks/../../outside.yml", "/abs.yml",
		`tasks\bad.yml`, "tasks/bad\x00.yml", ".hidden.yml", "tasks/.env.yml",
		"roles/common/tasks/main.yml", "ROLES/common/tasks/main.yml",
		"playbook.yml", "playbook.yaml", "PLAYBOOK.YML",
		"tasks/readme.txt", "tasks/noext",
	}
	for _, bad := range rejected {
		if err := client.SaveProjectTaskFile(projID, bad, "[]\n", false); err == nil {
			t.Fatalf("expected path %q to be rejected on save", bad)
		}
		if _, err := client.ReadProjectTaskFile(projID, bad); err == nil {
			t.Fatalf("expected path %q to be rejected on read", bad)
		}
		if err := client.DeleteProjectTaskFile(projID, bad); err == nil {
			t.Fatalf("expected path %q to be rejected on delete", bad)
		}
	}

	// 超 4 MiB 拦截
	oversized := strings.Repeat("x", (4<<20)+1)
	if err := client.SaveProjectTaskFile(projID, "tasks/huge.yml", oversized, false); err == nil {
		t.Fatal("expected >4 MiB save to be rejected")
	}

	// 符号链接拦截
	privateDir := client.Store().ProjectRolesDir(projID)
	if err := os.MkdirAll(filepath.Join(privateDir, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.yml")
	if err := os.WriteFile(outside, []byte("secret: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(privateDir, "tasks", "symlink.yml")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Skipf("symlink creation unsupported: %v", err)
	}
	if _, err := client.ReadProjectTaskFile(projID, "tasks/symlink.yml"); err == nil {
		t.Fatal("expected symlink task read to be rejected")
	}
	if err := client.SaveProjectTaskFile(projID, "tasks/symlink.yml", "[]\n", false); err == nil {
		t.Fatal("expected symlink task save to be rejected")
	}
	if err := client.DeleteProjectTaskFile(projID, "tasks/symlink.yml"); err == nil {
		t.Fatal("expected symlink task delete to be rejected")
	}
}
