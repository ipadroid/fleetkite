package sdk

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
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

func TestSaveProjectTaskFileWithPluginPins(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	install := func(version string) ManagedPlugin {
		t.Helper()
		source := filepath.Join("..", "examples", "plugins", "service-health")
		dir := t.TempDir()
		for _, name := range []string{"index.js", "manifest.yaml"} {
			data, err := os.ReadFile(filepath.Join(source, name))
			if err != nil {
				t.Fatal(err)
			}
			if name == "manifest.yaml" {
				data = []byte(strings.Replace(string(data), "version: 0.1.0", "version: "+version, 1))
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		item, err := client.InstallPlugin(dir)
		if err != nil || item.Info.Version != version {
			t.Fatalf("install %s: %#v, %v", version, item, err)
		}
		return item
	}

	v1, v2 := install("1.0.0"), install("1.1.0")
	pluginID := v1.Info.Name

	projID, err := client.CreateProject(&Project{Name: "TaskFilePins", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	privateDir := client.Store().ProjectRolesDir(projID)

	// 1. 缺省空 pins：直接写入文件，不生成 plugins.lock.json
	if err := client.SaveProjectTaskFileWithPluginPins(projID, "tasks/plain.yml", "- type: debug\n", true, nil); err != nil {
		t.Fatalf("empty pins save failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(privateDir, extension.LockName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no lock file for empty pins, got %v", err)
	}

	// 2. 空摘要或不存在摘要：拒绝保存且不落盘
	if err := client.SaveProjectTaskFileWithPluginPins(projID, "tasks/bad.yml", "- type: debug\n", true, map[string]string{pluginID: ""}); err == nil {
		t.Fatal("expected empty digest to fail")
	}
	if _, err := client.ReadProjectTaskFile(projID, "tasks/bad.yml"); err == nil {
		t.Fatal("bad task file should not have been created")
	}

	// 3. 写入失败回滚：目标已存在且 createOnly=true，新增 pin 不得保留
	if err := client.SaveProjectTaskFileWithPluginPins(projID, "tasks/plain.yml", "- type: "+pluginID+"\n", true, map[string]string{pluginID: v1.Info.SHA256}); err == nil {
		t.Fatal("expected createOnly conflict to fail")
	}
	if _, err := os.Stat(filepath.Join(privateDir, extension.LockName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("first-use rollback left a lock file: %v", err)
	}
	lockAfterRollback, err := extension.ReadLock(privateDir)
	if err != nil {
		t.Fatalf("read lock after rollback: %v", err)
	}
	if len(lockAfterRollback.Plugins) != 0 {
		t.Fatalf("expected rolled back empty pins, got %#v", lockAfterRollback.Plugins)
	}

	// 4. 首次钉选并保存任务文件成功
	contentV1 := "- name: Health check v1\n  type: " + pluginID + "\n"
	if err := client.SaveProjectTaskFileWithPluginPins(projID, "tasks/check.yml", contentV1, true, map[string]string{pluginID: v1.Info.SHA256}); err != nil {
		t.Fatalf("first pin save failed: %v", err)
	}
	lock, err := extension.ReadLock(privateDir)
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if got := lock.Plugins[pluginID]; got.Digest != v1.Info.SHA256 || got.Version != v1.Info.Version {
		t.Fatalf("unexpected pin recorded: %#v", got)
	}
	savedText, err := client.ReadProjectTaskFile(projID, "tasks/check.yml")
	if err != nil || savedText != contentV1 {
		t.Fatalf("unexpected saved task content: %q, %v", savedText, err)
	}

	// 5. 版本锁冲突：拒绝切换已有 pin，原文件与锁保持不变
	contentV2 := "- name: Health check v2\n  type: " + pluginID + "\n"
	if err := client.SaveProjectTaskFileWithPluginPins(projID, "tasks/check.yml", contentV2, false, map[string]string{pluginID: v2.Info.SHA256}); err == nil {
		t.Fatal("expected pin conflict to be rejected")
	}
	afterConflictText, err := client.ReadProjectTaskFile(projID, "tasks/check.yml")
	if err != nil || afterConflictText != contentV1 {
		t.Fatalf("conflict must not overwrite task file: %q, %v", afterConflictText, err)
	}
	lockAfterConflict, err := extension.ReadLock(privateDir)
	if err != nil {
		t.Fatalf("read lock after conflict: %v", err)
	}
	if got := lockAfterConflict.Plugins[pluginID]; got.Digest != v1.Info.SHA256 {
		t.Fatalf("conflict must not alter lock: %#v", got)
	}

	// 6. 相同 pin 允许再次保存更新内容
	contentV1Updated := "- name: Health check v1 updated\n  type: " + pluginID + "\n"
	if err := client.SaveProjectTaskFileWithPluginPins(projID, "tasks/check.yml", contentV1Updated, false, map[string]string{pluginID: v1.Info.SHA256}); err != nil {
		t.Fatalf("same pin update failed: %v", err)
	}
	if got, err := client.ReadProjectTaskFile(projID, "tasks/check.yml"); err != nil || got != contentV1Updated {
		t.Fatalf("unexpected updated content: %q, %v", got, err)
	}

	// 7. Bundle 项目钉选写入 bundle 目录
	zipPath := filepath.Join(t.TempDir(), "bundle-pins.zip")
	writeImportZip(t, zipPath, []importFixtureFile{
		{name: "playbook.yml", text: "plays:\n  - name: Main\n    hosts: all\n    tasks:\n      - type: include_tasks\n        args:\n          file: tasks/init.yml\n"},
		{name: "tasks/init.yml", text: "- type: debug\n"},
	})
	imported, err := client.ImportProject(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectTaskFileWithPluginPins(imported.ID, "tasks/init.yml", contentV2, false, map[string]string{pluginID: v2.Info.SHA256}); err != nil {
		t.Fatalf("bundle pin save failed: %v", err)
	}
	bundleDir, err := client.Store().ProjectBundleDirectory(imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	bundleLock, err := extension.ReadLock(bundleDir)
	if err != nil {
		t.Fatalf("read bundle lock: %v", err)
	}
	if got := bundleLock.Plugins[pluginID]; got.Digest != v2.Info.SHA256 {
		t.Fatalf("unexpected bundle pin: %#v", got)
	}
}
