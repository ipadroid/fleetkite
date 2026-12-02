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

func TestRoleDirFilesCRUDAndSorting(t *testing.T) {
	roleDir := filepath.Join(t.TempDir(), "nginx")

	// 角色目录尚未创建时应返回空切片而不报错
	files, err := ListRoleDirFiles(roleDir)
	if err != nil {
		t.Fatalf("expected nil error for missing role dir, got %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("expected empty list, got %+v", files)
	}

	// 新建各分区文件（包含嵌套子目录与多种合法扩展名）
	seed := []struct {
		section string
		relPath string
		content string
	}{
		{"templates", "z_extra.conf", "worker_processes 1;\n"},
		{"templates", "main.j2", "listen {{ port }};\n"},
		{"templates", "conf.d/app.conf.j2", "server_name _;\n"},
		{"handlers", "notify.yml", "- name: reload\n  type: debug\n"},
		{"handlers", "main.yml", "- name: restart\n  type: debug\n"},
		{"vars", "prod.yaml", "env: prod\n"},
		{"vars", "main.yml", "env: dev\n"},
		{"tasks", "sub/install.yml", "- type: debug\n  args: {msg: sub}\n"},
		{"tasks", "a_pre.yml", "- type: debug\n  args: {msg: pre}\n"},
		{"tasks", "main.yml", "- type: debug\n  args: {msg: main}\n"},
	}
	for _, item := range seed {
		if err := SaveRoleDirFile(roleDir, item.section, item.relPath, item.content, true); err != nil {
			t.Fatalf("SaveRoleDirFile(%s, %s) failed: %v", item.section, item.relPath, err)
		}
	}

	// createOnly=true 时禁止覆盖已有文件
	if err := SaveRoleDirFile(roleDir, "tasks", "a_pre.yml", "overwrite", true); err == nil {
		t.Fatal("expected createOnly=true to reject existing file")
	}

	// createOnly=false 允许原子覆盖保存
	if err := SaveRoleDirFile(roleDir, "tasks", "a_pre.yml", "- type: debug\n  args: {msg: updated}\n", false); err != nil {
		t.Fatalf("overwrite failed: %v", err)
	}

	got, err := ListRoleDirFiles(roleDir)
	if err != nil {
		t.Fatalf("ListRoleDirFiles failed: %v", err)
	}
	want := []RoleFileEntry{
		{Section: "tasks", Path: "main.yml", IsEntry: true},
		{Section: "tasks", Path: "a_pre.yml", IsEntry: false},
		{Section: "tasks", Path: "sub/install.yml", IsEntry: false},
		{Section: "vars", Path: "main.yml", IsEntry: true},
		{Section: "vars", Path: "prod.yaml", IsEntry: false},
		{Section: "handlers", Path: "main.yml", IsEntry: true},
		{Section: "handlers", Path: "notify.yml", IsEntry: false},
		{Section: "templates", Path: "main.j2", IsEntry: true},
		{Section: "templates", Path: "conf.d/app.conf.j2", IsEntry: false},
		{Section: "templates", Path: "z_extra.conf", IsEntry: false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected file list order:\ngot:  %+v\nwant: %+v", got, want)
	}

	content, err := ReadRoleDirFile(roleDir, "tasks", "a_pre.yml")
	if err != nil || !strings.Contains(content, "updated") {
		t.Fatalf("ReadRoleDirFile failed: %q, %v", content, err)
	}

	// 入口保护：tasks/main.yml 禁止重命名与删除
	if err := RenameRoleDirFile(roleDir, "tasks", "main.yml", "other.yml"); err == nil {
		t.Fatal("expected rename of tasks/main.yml to be rejected")
	}
	if err := DeleteRoleDirFile(roleDir, "tasks", "main.yml"); err == nil {
		t.Fatal("expected delete of tasks/main.yml to be rejected")
	}

	// tasks/main.yaml 同样受保护
	yamlRoleDir := filepath.Join(t.TempDir(), "yaml-entry")
	if err := SaveRoleDirFile(yamlRoleDir, "tasks", "main.yaml", "[]\n", true); err != nil {
		t.Fatal(err)
	}
	if err := RenameRoleDirFile(yamlRoleDir, "tasks", "main.yaml", "moved.yaml"); err == nil {
		t.Fatal("expected rename of tasks/main.yaml to be rejected")
	}
	if err := DeleteRoleDirFile(yamlRoleDir, "tasks", "main.yaml"); err == nil {
		t.Fatal("expected delete of tasks/main.yaml to be rejected")
	}

	// 重命名目标已存在时拒绝覆盖
	if err := RenameRoleDirFile(roleDir, "tasks", "a_pre.yml", "sub/install.yml"); err == nil {
		t.Fatal("expected rename to existing target to fail")
	}

	// 正常重命名与删除
	if err := RenameRoleDirFile(roleDir, "tasks", "a_pre.yml", "sub/renamed.yaml"); err != nil {
		t.Fatalf("RenameRoleDirFile failed: %v", err)
	}
	if _, err := ReadRoleDirFile(roleDir, "tasks", "a_pre.yml"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected old path to be gone, got %v", err)
	}
	if gotRenamed, err := ReadRoleDirFile(roleDir, "tasks", "sub/renamed.yaml"); err != nil || !strings.Contains(gotRenamed, "updated") {
		t.Fatalf("expected renamed content, got %q, %v", gotRenamed, err)
	}
	if err := DeleteRoleDirFile(roleDir, "tasks", "sub/renamed.yaml"); err != nil {
		t.Fatalf("DeleteRoleDirFile failed: %v", err)
	}
	if _, err := ReadRoleDirFile(roleDir, "tasks", "sub/renamed.yaml"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected deleted file to be gone, got %v", err)
	}
}

func TestRoleDirFilesSecurityAndValidation(t *testing.T) {
	roleDir := t.TempDir()
	if err := SaveRoleDirFile(roleDir, "tasks", "main.yml", "[]\n", true); err != nil {
		t.Fatal(err)
	}

	// 非法 section
	if err := SaveRoleDirFile(roleDir, "files", "a.yml", "x", false); err == nil {
		t.Fatal("expected invalid section error")
	}
	if _, err := ReadRoleDirFile(roleDir, "../tasks", "main.yml"); err == nil {
		t.Fatal("expected invalid section error")
	}

	// 非法路径与穿越拦截
	badPaths := []string{
		"", ".", "..", "../secret.yml", "a/../b.yml", "/etc/passwd.yml",
		`sub\file.yml`, "bad\x00.yml", ".hidden.yml", "sub/.git/config.yml", "sub/",
	}
	for _, bad := range badPaths {
		if err := SaveRoleDirFile(roleDir, "tasks", bad, "[]\n", false); err == nil {
			t.Fatalf("expected bad path %q to be rejected on save", bad)
		}
		if _, err := ReadRoleDirFile(roleDir, "tasks", bad); err == nil {
			t.Fatalf("expected bad path %q to be rejected on read", bad)
		}
	}

	// 后缀限制：tasks/vars/handlers 仅允许 .yml/.yaml；templates 无后缀限制
	for _, sec := range []string{"tasks", "vars", "handlers"} {
		if err := SaveRoleDirFile(roleDir, sec, "script.sh", "echo hi", false); err == nil {
			t.Fatalf("expected non-yaml extension in %s to be rejected", sec)
		}
		if err := SaveRoleDirFile(roleDir, sec, "UPPER.YAML", "[]\n", false); err != nil {
			t.Fatalf("expected case-insensitive .YAML in %s to succeed: %v", sec, err)
		}
	}
	if err := SaveRoleDirFile(roleDir, "templates", "Dockerfile", "FROM alpine\n", false); err != nil {
		t.Fatalf("expected extensionless template file to succeed: %v", err)
	}

	// 超过 4 MiB 拦截
	oversized := strings.Repeat("a", (4<<20)+1)
	if err := SaveRoleDirFile(roleDir, "templates", "big.txt", oversized, false); err == nil {
		t.Fatal("expected >4 MiB write to be rejected")
	}
	bigOnDisk := filepath.Join(roleDir, "templates", "disk_big.txt")
	if err := os.WriteFile(bigOnDisk, []byte(oversized), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRoleDirFile(roleDir, "templates", "disk_big.txt"); err == nil {
		t.Fatal("expected >4 MiB read to be rejected")
	}

	// 符号链接拦截（文件与目录符号链接）
	outsideFile := filepath.Join(t.TempDir(), "outside.yml")
	if err := os.WriteFile(outsideFile, []byte("secret: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	symlinkFile := filepath.Join(roleDir, "tasks", "link.yml")
	if err := os.Symlink(outsideFile, symlinkFile); err != nil {
		t.Skipf("symlink creation unsupported: %v", err)
	}
	if _, err := ReadRoleDirFile(roleDir, "tasks", "link.yml"); err == nil {
		t.Fatal("expected symlink read to be rejected")
	}
	if err := SaveRoleDirFile(roleDir, "tasks", "link.yml", "overwrite", false); err == nil {
		t.Fatal("expected symlink overwrite to be rejected")
	}
	if err := DeleteRoleDirFile(roleDir, "tasks", "link.yml"); err == nil {
		t.Fatal("expected symlink delete to be rejected")
	}

	outsideDir := t.TempDir()
	symlinkDir := filepath.Join(roleDir, "tasks", "linked_dir")
	if err := os.Symlink(outsideDir, symlinkDir); err == nil {
		if err := SaveRoleDirFile(roleDir, "tasks", "linked_dir/evil.yml", "[]\n", false); err == nil {
			t.Fatal("expected write through symlink directory to be rejected")
		}
	}
}

func TestProjectRoleFilesPlainAndBundle(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	// 1. 普通项目（使用 ProjectRolesDir）
	plainID, err := client.CreateProject(&Project{Name: "Plain", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRole(plainID, "web", true, &ProjectRoleFiles{
		TasksContent: "- type: debug\n  args: {msg: hi}\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRoleFile(plainID, "web", "tasks", "sub/extra.yml", "- type: debug\n", true); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRoleFile(plainID, "web", "templates", "vhost.conf.j2", "server {}\n", true); err != nil {
		t.Fatal(err)
	}
	entries, err := client.ListProjectRoleFiles(plainID, "web")
	if err != nil || len(entries) != 6 { // tasks/main.yml, tasks/sub/extra.yml, vars/main.yml, handlers/main.yml, templates/main.j2, templates/vhost.conf.j2
		t.Fatalf("unexpected project role entries: %+v, err=%v", entries, err)
	}
	if err := client.RenameProjectRoleFile(plainID, "web", "tasks", "sub/extra.yml", "sub/moved.yaml"); err != nil {
		t.Fatal(err)
	}
	got, err := client.ReadProjectRoleFile(plainID, "web", "tasks", "sub/moved.yaml")
	if err != nil || got != "- type: debug\n" {
		t.Fatalf("unexpected read: %q, %v", got, err)
	}
	if err := client.DeleteProjectRoleFile(plainID, "web", "tasks", "main.yml"); err == nil {
		t.Fatal("expected project role tasks/main.yml delete to fail")
	}
	if err := client.DeleteProjectRoleFile(plainID, "web", "tasks", "sub/moved.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListProjectRoleFiles(plainID, "../evil"); err == nil {
		t.Fatal("expected invalid role name to fail")
	}

	// 2. ZIP 导入项目（使用 BundleDirectory）
	zipPath := filepath.Join(t.TempDir(), "bundle.zip")
	writeImportZip(t, zipPath, []importFixtureFile{
		{name: "playbook.yml", text: "plays: [{hosts: all, roles: [app]}]\n"},
		{name: "roles/app/tasks/main.yaml", text: "- type: debug\n"},
	})
	imported, err := client.ImportProject(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRoleFile(imported.ID, "app", "vars", "defaults.yml", "port: 80\n", true); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteProjectRoleFile(imported.ID, "app", "tasks", "main.yaml"); err == nil {
		t.Fatal("expected imported bundle role tasks/main.yaml delete to fail")
	}
	val, err := client.ReadProjectRoleFile(imported.ID, "app", "vars", "defaults.yml")
	if err != nil || val != "port: 80\n" {
		t.Fatalf("unexpected bundle role var read: %q, %v", val, err)
	}
}
