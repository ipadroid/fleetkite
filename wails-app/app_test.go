package main

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func setupTestApp(t *testing.T) (*App, func()) {
	tmpDir, err := os.MkdirTemp("", "wails-app-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	sdkInstance, err := sdk.New(tmpDir)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("failed to init sdk: %v", err)
	}

	app := NewApp()
	app.ctx = context.Background()
	app.sdk = sdkInstance
	app.dataDir = tmpDir

	cleanup := func() {
		sdkInstance.Store().Close()
		os.RemoveAll(tmpDir)
	}

	return app, cleanup
}

func TestApp_ListProjectRoles(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	const bundle = "bundle-role-test"
	root := filepath.Join(app.sdk.Store().ProjectBundlesDir(), bundle)
	for _, file := range []string{
		"roles/common/tasks/main.yml",
		"roles/common/tasks/main.yaml",
		"roles/reuse_smoke/tasks/main.yaml",
		"roles/missing_entry/tasks/setup.yml",
	} {
		path := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("[]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id, _, err := app.sdk.Store().CreateImportedProject("Bundle", "plays: []", bundle)
	if err != nil {
		t.Fatal(err)
	}
	roles, err := app.ListProjectRoles(id)
	want := map[string]string{
		"common":      "roles/common/tasks/main.yml",
		"reuse_smoke": "roles/reuse_smoke/tasks/main.yaml",
	}
	if err != nil || !maps.Equal(roles, want) {
		t.Fatalf("got roles %v, error %v, want %v", roles, err, want)
	}

	plainID, _, err := app.sdk.Store().CreateImportedProject("Plain YAML", "plays: []", "")
	if err != nil {
		t.Fatal(err)
	}
	roles, err = app.ListProjectRoles(plainID)
	if err != nil || roles == nil || len(roles) != 0 {
		t.Fatalf("expected empty role map for a plain project, got %v, error %v", roles, err)
	}
}

func TestApp_Startup(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "wails-startup-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	t.Setenv("FLEETKITE_DATA_DIR", tmpDir)

	app := NewApp()
	app.startup(context.Background())

	if app.GetSDK() == nil {
		t.Fatalf("expected SDK to be initialized")
	}
	defer app.GetSDK().Store().Close()
	if app.dataDir != tmpDir {
		t.Fatalf("startup ignored the FleetKite data directory: %q", app.dataDir)
	}

}

func TestApp_PingHost(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	// 1. Test ping non-existent host
	_, err := app.PingHost(99999)
	if err == nil {
		t.Fatalf("expected error for non-existent host, got nil")
	}

	// 2. Test ping an unreachable host (should return PingResult with Success=false, not panic)
	hostID, err := app.CreateHost(&sdk.Host{
		IP:   "127.0.0.1",
		Port: 65432, // Unused port
		User: "nobody",
	})
	if err != nil {
		t.Fatalf("failed to create test host: %v", err)
	}

	result, err := app.PingHost(hostID)
	if err != nil {
		t.Fatalf("PingHost should handle connection error gracefully, got err: %v", err)
	}
	if result == nil {
		t.Fatalf("expected non-nil PingResult")
	}
	if result.Success {
		t.Errorf("expected Success to be false for unreachable host")
	}
	if result.Error == "" {
		t.Errorf("expected Error to be non-empty for unreachable host")
	}
}

func TestApp_ExecuteProjectWithOptions(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	yamlConfig := `
servers:
  - ip: 127.0.0.1
    user: test
plays:
  - name: Test Option Play
    hosts: all
    tasks:
      - name: Assert Step
        type: assert
        tags: ["ci"]
        args:
          that:
            - "2 > 1"
`
	projID, err := app.CreateProject(&sdk.Project{
		Name:   "Option Project",
		Config: yamlConfig,
	})
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	opts := ExecutionOptions{
		CheckMode:   true,
		DiffMode:    true,
		Concurrency: 3,
		Tags:        "ci",
		Limit:       "127.0.0.1",
	}

	execID, err := app.ExecuteProjectWithOptions(projID, opts)
	if err != nil {
		t.Fatalf("ExecuteProjectWithOptions failed: %v", err)
	}
	if execID <= 0 {
		t.Fatalf("expected valid execID, got %d", execID)
	}

	time.Sleep(100 * time.Millisecond)
	_ = app.StopExecution(execID)
}

func TestAppTaskTimeoutReachesExecutionReplay(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()
	projectID, err := app.CreateProject(&sdk.Project{Name: "Timeout test", Config: `
servers: [{ip: localhost, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - {name: task override, type: shell, timeout: 2s, args: {command: 'sleep 0.15'}}
      - {name: desktop default, type: shell, args: {command: 'sleep 1'}}
`})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := app.ExecuteProjectWithOptions(projectID, ExecutionOptions{TaskTimeout: "invalid"}); err == nil || id != 0 {
		t.Fatalf("invalid timeout queued execution %d: %v", id, err)
	}
	id, err := app.ExecuteProjectWithOptions(projectID, ExecutionOptions{TaskTimeout: "40ms"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		execution, err := app.GetExecution(id)
		if err != nil {
			t.Fatal(err)
		}
		if execution.Status != "queued" && execution.Status != "running" {
			if execution.Status != "failed" {
				t.Fatalf("unexpected execution outcome: %+v", execution)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for execution replay")
		case <-ticker.C:
		}
	}
	details, err := app.GetExecutionDetails(id)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := make(map[string]sdk.Progress)
	for _, event := range details.Events {
		if event.Type == "task_end" {
			outcomes[event.Task] = event
		}
	}
	if outcomes["task override"].Status != "changed" || outcomes["desktop default"].Status != "failed" ||
		!strings.Contains(outcomes["desktop default"].Err, "context deadline exceeded") {
		t.Fatalf("incorrect persisted task outcomes: %+v", outcomes)
	}
}

func TestApp_CRUD_Smoke(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	// GlobalConfig
	cfg, err := app.GetGlobalConfig()
	if err != nil {
		t.Fatalf("GetGlobalConfig failed: %v", err)
	}
	cfg.DefaultUser = "ansible-admin"
	if err := app.UpdateGlobalConfig(cfg); err != nil {
		t.Fatalf("UpdateGlobalConfig failed: %v", err)
	}

	// Groups
	gid, err := app.CreateGroup(&sdk.Group{Name: "webservers"})
	if err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	groups, err := app.ListGroups()
	if err != nil || len(groups) != 1 {
		t.Fatalf("ListGroups failed: %v", err)
	}
	group, err := app.GetGroup(gid)
	if err != nil || group.Name != "webservers" {
		t.Fatalf("GetGroup failed: %v", err)
	}
	group.Name = "production-web"
	if err := app.UpdateGroup(gid, group); err != nil {
		t.Fatalf("UpdateGroup failed: %v", err)
	}
	if err := app.DeleteGroup(gid); err != nil {
		t.Fatalf("DeleteGroup failed: %v", err)
	}

	// Hosts
	hid, err := app.CreateHost(&sdk.Host{IP: "10.0.0.1", User: "root", Name: "上海办公室", Notes: "入口机\n测试备注"})
	if err != nil {
		t.Fatalf("CreateHost failed: %v", err)
	}
	otherID, err := app.CreateHost(&sdk.Host{IP: "10.0.0.1", User: "root"})
	if err != nil || otherID == hid {
		t.Fatalf("same IP should allow a distinct, unnamed host: %v", err)
	}
	hosts, err := app.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("ListHosts failed: %v", err)
	}
	h, err := app.GetHost(hid)
	if err != nil || h.IP != "10.0.0.1" || h.Name != "上海办公室" || h.Notes != "入口机\n测试备注" {
		t.Fatalf("GetHost failed: %v", err)
	}
	h.Port = 2222
	h.Name = "上海办公区"
	h.Notes = ""
	if err := app.UpdateHost(hid, h); err != nil {
		t.Fatalf("UpdateHost failed: %v", err)
	}
	h, err = app.GetHost(hid)
	if err != nil || h.ID != hid || h.Name != "上海办公区" || h.Notes != "" {
		t.Fatalf("UpdateHost did not persist the name and cleared notes: %v", err)
	}
	other, err := app.GetHost(otherID)
	if err != nil || other.Name != "" || other.Notes != "" {
		t.Fatalf("metadata changes leaked to a different record with the same IP: %v", err)
	}
	if err := app.DeleteHost(hid); err != nil {
		t.Fatalf("DeleteHost failed: %v", err)
	}
}

func TestApp_RoleOperations(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	// Test GetDefaultWorkspaceDir
	defaultWs := app.GetDefaultWorkspaceDir()
	if defaultWs == "" {
		t.Fatalf("expected non-empty default workspace dir")
	}

	// Test SaveRoleWithFiles with 4 files
	role := &sdk.Role{
		Name: "test_role",
	}
	tasksYaml := "- name: test task\n  debug:\n    msg: hello\n"
	varsYaml := "test_var: value123\n"
	handlersYaml := "- name: restart test\n  service:\n    name: test\n    state: restarted\n"
	templatesContent := "server_port={{ test_var }}\n"

	rid, err := app.SaveRoleWithFiles(role, tasksYaml, varsYaml, handlersYaml, templatesContent)
	if err != nil {
		t.Fatalf("SaveRoleWithFiles failed: %v", err)
	}
	if rid <= 0 {
		t.Fatalf("expected positive role ID, got %d", rid)
	}

	// Test GetRoleDetail
	detail, err := app.GetRoleDetail(rid)
	if err != nil {
		t.Fatalf("GetRoleDetail failed: %v", err)
	}
	if detail.Name != "test_role" {
		t.Fatalf("expected role name test_role, got %s", detail.Name)
	}
	if detail.TasksContent != tasksYaml {
		t.Fatalf("expected tasks content %q, got %q", tasksYaml, detail.TasksContent)
	}
	if detail.VarsContent != varsYaml {
		t.Fatalf("expected vars content %q, got %q", varsYaml, detail.VarsContent)
	}
	if detail.HandlersContent != handlersYaml {
		t.Fatalf("expected handlers content %q, got %q", handlersYaml, detail.HandlersContent)
	}
	if detail.TemplatesContent != templatesContent {
		t.Fatalf("expected templates content %q, got %q", templatesContent, detail.TemplatesContent)
	}

	// Test Update via SaveRoleWithFiles
	detail.Role.ID = rid
	updatedTasksYaml := "- name: updated task\n  ping:\n"
	updatedVarsYaml := "test_var: updated_value\n"
	updatedHandlersYaml := "- name: reload test\n  service:\n    name: test\n    state: reloaded\n"
	updatedTemplatesContent := "server_port=8080\n"
	_, err = app.SaveRoleWithFiles(&detail.Role, updatedTasksYaml, updatedVarsYaml, updatedHandlersYaml, updatedTemplatesContent)
	if err != nil {
		t.Fatalf("SaveRoleWithFiles update failed: %v", err)
	}

	detailUpdated, err := app.GetRoleDetail(rid)
	if err != nil {
		t.Fatalf("GetRoleDetail failed: %v", err)
	}
	if detailUpdated.TasksContent != updatedTasksYaml {
		t.Fatalf("expected updated tasks content %q, got %q", updatedTasksYaml, detailUpdated.TasksContent)
	}
	if detailUpdated.HandlersContent != updatedHandlersYaml {
		t.Fatalf("expected updated handlers content %q, got %q", updatedHandlersYaml, detailUpdated.HandlersContent)
	}
	if detailUpdated.TemplatesContent != updatedTemplatesContent {
		t.Fatalf("expected updated templates content %q, got %q", updatedTemplatesContent, detailUpdated.TemplatesContent)
	}

	// Test ListRoles
	roles, err := app.ListRoles()
	if err != nil {
		t.Fatalf("ListRoles failed: %v", err)
	}
	if len(roles) == 0 {
		t.Fatalf("expected at least 1 role")
	}

	// Test DeleteRole
	if err := app.DeleteRole(rid); err != nil {
		t.Fatalf("DeleteRole failed: %v", err)
	}
}

func TestReadExecutionLogReturnsTailFromOwnLogDirectory(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	projectID, err := app.CreateProject(&sdk.Project{Name: "Log fixture"})
	if err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(app.dataDir, "executions")
	if err := os.Mkdir(logDir, 0700); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(logDir, "fixture.log")
	if err := os.WriteFile(logFile, []byte("old-only\n"+strings.Repeat("fixture line\n", 25000)+"final log line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	createRecord := func(path string) int64 {
		t.Helper()
		id, err := app.GetSDK().Store().CreateExecution(&store.Execution{
			ProjectID: projectID, Status: "success", LogPath: path, StartedAt: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	text, err := app.ReadExecutionLog(createRecord(logFile))
	if err != nil || strings.Contains(text, "old-only") || !strings.HasSuffix(text, "final log line\n") {
		t.Fatalf("unexpected log tail: %d bytes, %v", len(text), err)
	}

	outside := filepath.Join(app.dataDir, "outside")
	if err := os.WriteFile(outside, []byte("unrelated local file"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ReadExecutionLog(createRecord(outside)); err == nil {
		t.Fatal("log replay accepted a path outside its own directory")
	}
}

func TestAssetCredentialBridgeNeverReturnsStoredPasswords(t *testing.T) {
	app, done := setupTestApp(t)
	defer done()
	hostID, err := app.CreateHost(&sdk.Host{IP: "192.0.2.20", User: "original", Password: "fixture-local-pw"})
	if err != nil {
		t.Fatal(err)
	}
	asset, err := app.GetHost(hostID)
	if err != nil || asset.Password != "" || !asset.HasPassword {
		t.Fatal("bridge did not hide the existing host password", err)
	}
	asset.KeepPassword = true
	asset.Notes = "an unrelated edit"
	if err := app.UpdateHost(hostID, asset); err != nil {
		t.Fatal(err)
	}
	credentialID, err := app.SaveHostAsSSHCredential(hostID, "Warehouse Ops")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.UpdateSSHCredential(credentialID, sdk.SSHCredentialInput{Name: "Warehouse Ops", User: "operator", Method: "password"}); err != nil {
		t.Fatal(err)
	}
	hosts, err := app.ListHosts()
	if err != nil || len(hosts) != 1 || hosts[0].CredentialID != credentialID ||
		hosts[0].SSHUser != "operator" || hosts[0].Password != "" {
		t.Fatal("asset bridge lost effective user or exposed a password", err)
	}
	credentials, err := app.ListSSHCredentials()
	if err != nil || len(credentials) != 1 || credentials[0].LinkedHosts != 1 {
		t.Fatal("credential bridge did not expose linkage metadata", err)
	}
	if err := app.DeleteSSHCredential(credentialID); err == nil {
		t.Fatal("deleted a credential while it was still in use")
	}
}

func TestApp_DeleteProject(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	firstID, err := app.CreateProject(&sdk.Project{
		Name:   "delete-target",
		Config: "plays:\n  - name: p1\n    hosts: all\n    tasks:\n      - name: ok\n        type: debug\n",
	})
	if err != nil {
		t.Fatalf("failed to create first test project: %v", err)
	}
	secondID, err := app.CreateProject(&sdk.Project{
		Name:   "keep-target",
		Config: "plays:\n  - name: p2\n    hosts: all\n    tasks:\n      - name: ok\n        type: debug\n",
	})
	if err != nil {
		t.Fatalf("failed to create second test project: %v", err)
	}

	if err := app.DeleteProject(firstID); err != nil {
		t.Fatalf("DeleteProject failed: %v", err)
	}

	remaining, err := app.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != secondID || remaining[0].Name != "keep-target" {
		t.Fatalf("unexpected remaining projects after delete: %+v", remaining)
	}
}

func TestApp_RestoredPublicRoleEditsStayInRestoredWorkspace(t *testing.T) {
	source, cleanup := setupTestApp(t)
	defer cleanup()
	const roleName = "backup-role"
	const archived = "- name: archived\n  type: debug\n"
	const original = "- name: original\n  type: debug\n"
	const edited = "- name: edited\n  type: debug\n"
	id, err := source.CreateRole(&sdk.Role{Name: roleName})
	if err != nil {
		t.Fatal(err)
	}
	if err := source.SavePublicRoleFile(id, "tasks", "main.yml", archived, true); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	backup := filepath.Join(parent, "test.fkbackup")
	const passphrase = "test-workspace-backup"
	if err := source.sdk.WriteWorkspaceBackup(source.ctx, backup, passphrase); err != nil {
		t.Fatal(err)
	}
	if err := source.SavePublicRoleFile(id, "tasks", "main.yml", original, false); err != nil {
		t.Fatal(err)
	}
	dest, err := sdk.RestoreWorkspaceBackup(source.ctx, backup, parent, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	client, err := sdk.New(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	restored := NewApp()
	restored.dataDir, restored.sdk = dest, client
	if detail, err := restored.GetRoleDetail(id); err != nil || detail.TasksContent != archived {
		t.Fatalf("restored role detail did not read backup contents: %+v, %v", detail, err)
	}
	if err := restored.SavePublicRoleFile(id, "tasks", "main.yml", edited, false); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		app  *App
		want string
	}{{source, original}, {restored, edited}} {
		if contents, err := check.app.ReadPublicRoleFile(id, "tasks", "main.yml"); err != nil || contents != check.want {
			t.Fatalf("role content in %s: got %q, want %q, err %v", check.app.dataDir, contents, check.want, err)
		}
	}
}

func TestApp_PublicRoleFiles(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	// 创建尚无磁盘目录的公共角色
	roleID, err := app.CreateRole(&sdk.Role{Name: "app_nginx"})
	if err != nil {
		t.Fatalf("CreateRole failed: %v", err)
	}
	initial, err := app.ListPublicRoleFiles(roleID)
	if err != nil || len(initial) != 0 {
		t.Fatalf("expected empty file list before files exist, got %+v, err=%v", initial, err)
	}

	// 保存 tasks/main.yml 与 vars/main.yml 时应自动创建目录并回填数据库路径
	if err := app.SavePublicRoleFile(roleID, "tasks", "main.yml", "- type: debug\n", true); err != nil {
		t.Fatalf("SavePublicRoleFile tasks/main.yml failed: %v", err)
	}
	if err := app.SavePublicRoleFile(roleID, "vars", "main.yml", "port: 80\n", true); err != nil {
		t.Fatalf("SavePublicRoleFile vars/main.yml failed: %v", err)
	}
	roleMeta, err := app.GetSDK().GetRole(roleID)
	if err != nil || roleMeta.TasksPath == "" || roleMeta.VarsPath == "" {
		t.Fatalf("expected TasksPath and VarsPath to be populated, got %+v, err=%v", roleMeta, err)
	}

	if err := app.SavePublicRoleFile(roleID, "handlers", "reload.yml", "- type: debug\n", true); err != nil {
		t.Fatal(err)
	}
	if err := app.SavePublicRoleFile(roleID, "templates", "nginx.conf.j2", "listen {{ port }};\n", true); err != nil {
		t.Fatal(err)
	}
	// createOnly 冲突检查
	if err := app.SavePublicRoleFile(roleID, "templates", "nginx.conf.j2", "x", true); err == nil {
		t.Fatal("expected createOnly=true to reject existing template")
	}

	entries, err := app.ListPublicRoleFiles(roleID)
	if err != nil {
		t.Fatal(err)
	}
	want := []sdk.RoleFileEntry{
		{Section: "tasks", Path: "main.yml", IsEntry: true},
		{Section: "vars", Path: "main.yml", IsEntry: true},
		{Section: "handlers", Path: "reload.yml", IsEntry: false},
		{Section: "templates", Path: "nginx.conf.j2", IsEntry: false},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("unexpected public role files:\ngot:  %+v\nwant: %+v", entries, want)
	}

	content, err := app.ReadPublicRoleFile(roleID, "templates", "nginx.conf.j2")
	if err != nil || content != "listen {{ port }};\n" {
		t.Fatalf("ReadPublicRoleFile failed: %q, %v", content, err)
	}
	if err := app.RenamePublicRoleFile(roleID, "tasks", "main.yml", "other.yml"); err == nil {
		t.Fatal("expected tasks/main.yml rename to be blocked")
	}
	if err := app.DeletePublicRoleFile(roleID, "tasks", "main.yml"); err == nil {
		t.Fatal("expected tasks/main.yml delete to be blocked")
	}
	if err := app.RenamePublicRoleFile(roleID, "templates", "nginx.conf.j2", "conf.d/default.conf.j2"); err != nil {
		t.Fatalf("RenamePublicRoleFile failed: %v", err)
	}
	if err := app.DeletePublicRoleFile(roleID, "templates", "conf.d/default.conf.j2"); err != nil {
		t.Fatalf("DeletePublicRoleFile failed: %v", err)
	}
}

func TestApp_ProjectRoleAndTaskFiles(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	projID, err := app.CreateProject(&sdk.Project{
		Name: "App Task & Role Files",
		Config: `plays:
  - name: p1
    hosts: all
    tasks:
      - name: Include core
        type: include_tasks
        args:
          file: tasks/core.yml
`,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 项目角色文件操作
	if err := app.SaveProjectRoleFile(projID, "db", "tasks", "main.yml", "- type: debug\n", true); err != nil {
		t.Fatalf("SaveProjectRoleFile failed: %v", err)
	}
	if err := app.SaveProjectRoleFile(projID, "db", "vars", "prod.yml", "db_port: 5432\n", true); err != nil {
		t.Fatalf("SaveProjectRoleFile vars failed: %v", err)
	}
	roleFiles, err := app.ListProjectRoleFiles(projID, "db")
	if err != nil || len(roleFiles) != 2 {
		t.Fatalf("ListProjectRoleFiles unexpected: %+v, err=%v", roleFiles, err)
	}
	if gotVar, err := app.ReadProjectRoleFile(projID, "db", "vars", "prod.yml"); err != nil || gotVar != "db_port: 5432\n" {
		t.Fatalf("ReadProjectRoleFile failed: %q, %v", gotVar, err)
	}
	if err := app.RenameProjectRoleFile(projID, "db", "vars", "prod.yml", "staging.yaml"); err != nil {
		t.Fatalf("RenameProjectRoleFile failed: %v", err)
	}
	if err := app.DeleteProjectRoleFile(projID, "db", "vars", "staging.yaml"); err != nil {
		t.Fatalf("DeleteProjectRoleFile failed: %v", err)
	}

	// 项目任务文件操作
	if err := app.SaveProjectTaskFile(projID, "tasks/core.yml", "- type: include_tasks\n  args: {file: ../fixtures/inc.yml}\n", true); err != nil {
		t.Fatalf("SaveProjectTaskFile failed: %v", err)
	}
	if err := app.SaveProjectTaskFile(projID, "fixtures/inc.yml", "- type: debug\n", true); err != nil {
		t.Fatalf("SaveProjectTaskFile fixture failed: %v", err)
	}
	taskFiles, err := app.ListProjectTaskFiles(projID)
	if err != nil {
		t.Fatalf("ListProjectTaskFiles failed: %v", err)
	}
	wantTasks := []sdk.ProjectTaskFileEntry{
		{Path: "tasks/core.yml", Source: "tasks_dir", Exists: true, Referenced: true, Location: "private"},
		{Path: "fixtures/inc.yml", Source: "referenced", Exists: true, Referenced: true, Location: "private"},
	}
	if !reflect.DeepEqual(taskFiles, wantTasks) {
		t.Fatalf("unexpected ListProjectTaskFiles:\ngot:  %+v\nwant: %+v", taskFiles, wantTasks)
	}
	incContent, err := app.ReadProjectTaskFile(projID, "fixtures/inc.yml")
	if err != nil || incContent != "- type: debug\n" {
		t.Fatalf("ReadProjectTaskFile failed: %q, %v", incContent, err)
	}
	if err := app.RenameProjectTaskFile(projID, "fixtures/inc.yml", "fixtures/renamed.yaml"); err != nil {
		t.Fatalf("RenameProjectTaskFile failed: %v", err)
	}
	if err := app.DeleteProjectTaskFile(projID, "fixtures/renamed.yaml"); err != nil {
		t.Fatalf("DeleteProjectTaskFile failed: %v", err)
	}
}
