package sdk

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestDuplicatePrivateProjectPreservesConfigFilesAndExcludesRuntimeState(t *testing.T) {
	dataDir := t.TempDir()
	workspaceDir := t.TempDir()
	externalFile := filepath.Join(t.TempDir(), "external-secret.txt")
	if err := os.WriteFile(externalFile, []byte("outside-workspace"), 0600); err != nil {
		t.Fatal(err)
	}

	a, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	if err := a.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: workspaceDir}); err != nil {
		t.Fatal(err)
	}
	groupID, err := a.CreateGroup(&Group{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}

	cfgText := "global:\n  default_key_path: /local/id_ed25519\ntasks:\n  - name: upload\n    type: transfer_file\n    args:\n      local_path: " + externalFile + "\n      remote_path: /tmp/secret.txt\n"
	srcID, err := a.CreateProject(&Project{
		Name:        "Deploy Web",
		Config:      cfgText,
		InventoryID: groupID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 写入旧版 plays/tasks 记录，验证 play_id 重映射与字段保留。
	playID, err := a.store.CreatePlay(&store.Play{
		PlaybookID: srcID,
		Name:       "main play",
		Hosts:      "web",
		Vars:       `{"env":"prod"}`,
		Order:      1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.CreateTask(&store.Task{
		PlaybookID:   srcID,
		PlayID:       &playID,
		Name:         "echo",
		ActionType:   "debug",
		ActionArgs:   `{"msg":"ok"}`,
		When:         "true",
		Tags:         "deploy",
		IgnoreErrors: true,
		Order:        1,
	}); err != nil {
		t.Fatal(err)
	}

	// 创建私有角色、私有任务与插件锁文件。
	if err := a.SaveProjectRole(srcID, "nginx", true, &ProjectRoleFiles{
		TasksContent:     "- name: install\n  type: debug\n  args: {msg: hi}\n",
		VarsContent:      "port: 80\n",
		HandlersContent:  "- name: reload\n  type: debug\n  args: {msg: reload}\n",
		TemplatesContent: "listen {{ port }};\n",
	}); err != nil {
		t.Fatal(err)
	}
	srcPrivateDir := a.store.ProjectRolesDir(srcID)
	taskPath := filepath.Join(srcPrivateDir, "tasks", "extra.yml")
	if err := os.MkdirAll(filepath.Dir(taskPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(taskPath, []byte("- name: extra\n  type: debug\n  args: {msg: extra}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lockData := `{"plugins":{"example.plugin":{"version":"1.0.0","digest":"sha256:abc"}}}` + "\n"
	if err := os.WriteFile(filepath.Join(srcPrivateDir, extension.LockName), []byte(lockData), 0600); err != nil {
		t.Fatal(err)
	}

	// 写入不应被复制的定时任务、自动化触发器与执行历史。
	if _, err := a.store.DB().Exec(
		`INSERT INTO project_automation (project_id, interval_seconds, next_run, hook_hash, check_mode, last_error)
		 VALUES (?, 300, 12345, X'0102', 1, 'old')`,
		srcID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.DB().Exec(
		`INSERT INTO scheduled_tasks (name, enabled, cron_expr, target_type, target_ref)
		 VALUES ('nightly', 1, '0 2 * * *', 'playbook', ?)`,
		strconv.FormatInt(srcID, 10),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.DB().Exec(
		`INSERT INTO executions (project_id, status, summary) VALUES (?, 'completed', '{}')`,
		srcID,
	); err != nil {
		t.Fatal(err)
	}

	copyID, err := a.DuplicateProject(srcID, false)
	if err != nil {
		t.Fatal(err)
	}
	if copyID == srcID {
		t.Fatalf("expected distinct project ID, got %d", copyID)
	}

	copied, err := a.GetProject(copyID)
	if err != nil {
		t.Fatal(err)
	}
	if copied.Name != "Deploy Web 副本" {
		t.Fatalf("unexpected Chinese copy name: %q", copied.Name)
	}
	if copied.Config != cfgText {
		t.Fatalf("expected original config preserved verbatim, got %q", copied.Config)
	}
	if copied.InventoryID != groupID {
		t.Fatalf("expected inventory ID %d preserved, got %d", groupID, copied.InventoryID)
	}
	if copied.BundleDirectory != "" {
		t.Fatalf("expected non-bundle copy, got bundle dir %q", copied.BundleDirectory)
	}

	// 验证私有角色、任务文件、插件锁均已独立复制，且工作区外文件未被复制。
	copyPrivateDir := a.store.ProjectRolesDir(copyID)
	if _, err := os.Stat(filepath.Join(copyPrivateDir, "external-secret.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external file must not be copied, err=%v", err)
	}
	copiedLock, err := os.ReadFile(filepath.Join(copyPrivateDir, extension.LockName))
	if err != nil || string(copiedLock) != lockData {
		t.Fatalf("plugin lock mismatch: data=%q err=%v", string(copiedLock), err)
	}
	copiedTask, err := os.ReadFile(filepath.Join(copyPrivateDir, "tasks", "extra.yml"))
	if err != nil || !strings.Contains(string(copiedTask), "extra") {
		t.Fatalf("private task file missing: data=%q err=%v", string(copiedTask), err)
	}

	// 修改副本角色不应影响源项目。
	if err := a.SaveProjectRole(copyID, "nginx", false, &ProjectRoleFiles{
		TasksContent:     "- name: changed\n  type: debug\n  args: {msg: changed}\n",
		VarsContent:      "port: 8080\n",
		HandlersContent:  "",
		TemplatesContent: "",
	}); err != nil {
		t.Fatal(err)
	}
	srcRole, err := a.GetProjectRole(srcID, "nginx")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(srcRole.VarsContent, "port: 80\n") {
		t.Fatalf("source role modified unexpectedly: %q", srcRole.VarsContent)
	}

	// 验证旧版 plays/tasks 复制且 play_id 指向副本 play。
	copiedPlays, err := a.store.ListPlays(copyID)
	if err != nil || len(copiedPlays) != 1 || copiedPlays[0].ID == playID {
		t.Fatalf("unexpected copied plays: %+v err=%v", copiedPlays, err)
	}
	copiedTasks, err := a.store.ListTasks(copyID)
	if err != nil || len(copiedTasks) != 1 || copiedTasks[0].PlayID == nil || *copiedTasks[0].PlayID != copiedPlays[0].ID {
		t.Fatalf("unexpected copied tasks: %+v err=%v", copiedTasks, err)
	}

	// 验证定时任务、触发器和执行历史均未复制。
	var count int
	for _, q := range []struct {
		sql  string
		arg  any
		name string
	}{
		{`SELECT count(*) FROM project_automation WHERE project_id=?`, copyID, "automation"},
		{`SELECT count(*) FROM scheduled_tasks WHERE target_type='playbook' AND target_ref=?`, strconv.FormatInt(copyID, 10), "scheduled_tasks"},
		{`SELECT count(*) FROM executions WHERE project_id=?`, copyID, "executions"},
	} {
		if err := a.store.DB().QueryRow(q.sql, q.arg).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("expected 0 copied %s rows, got %d", q.name, count)
		}
	}
}

func TestDuplicateProjectUniqueNames(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	srcID, err := a.CreateProject(&Project{Name: "App", Config: "tasks: []\n"})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"App 副本", "App 副本 2", "App 副本 3"} {
		id, err := a.DuplicateProject(srcID, false)
		if err != nil {
			t.Fatal(err)
		}
		p, err := a.GetProject(id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Name != want {
			t.Fatalf("want name %q, got %q", want, p.Name)
		}
	}

	// 预先占用 "App Copy 2"，验证会跳过冲突继续递增。
	if _, err := a.CreateProject(&Project{Name: "App Copy 2", Config: "tasks: []\n"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"App Copy", "App Copy 3"} {
		id, err := a.DuplicateProject(srcID, true)
		if err != nil {
			t.Fatal(err)
		}
		p, err := a.GetProject(id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Name != want {
			t.Fatalf("want name %q, got %q", want, p.Name)
		}
	}
}

func TestDuplicateBundleProjectCopiesAssetsIndependently(t *testing.T) {
	dataDir := t.TempDir()
	a, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	bundlesDir := a.store.ProjectBundlesDir()
	if err := os.MkdirAll(bundlesDir, 0700); err != nil {
		t.Fatal(err)
	}
	srcBundleDir, err := os.MkdirTemp(bundlesDir, "bundle-")
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range map[string]string{
		"roles/app/tasks/main.yml": "- name: hi\n  type: debug\n",
		"group_vars/all.yml":       "env: stage\n",
		"files/config.txt":         "hello bundle",
		extension.LockName:         `{"plugins":{}}` + "\n",
	} {
		full := filepath.Join(srcBundleDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	srcID, _, err := a.store.CreateImportedProject("BundleApp", "roles: [app]\n", filepath.Base(srcBundleDir))
	if err != nil {
		t.Fatal(err)
	}

	copyID, err := a.DuplicateProject(srcID, true)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := a.GetProject(copyID)
	if err != nil {
		t.Fatal(err)
	}
	if copied.BundleDirectory == "" || copied.BundleDirectory == srcBundleDir {
		t.Fatalf("expected distinct bundle directory, src=%q copy=%q", srcBundleDir, copied.BundleDirectory)
	}
	data, err := os.ReadFile(filepath.Join(copied.BundleDirectory, "files", "config.txt"))
	if err != nil || string(data) != "hello bundle" {
		t.Fatalf("bundle asset missing or mismatch: %q err=%v", string(data), err)
	}
	// 删除副本后源项目 bundle 仍完整存在。
	if err := a.DeleteProject(copyID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(srcBundleDir, "files", "config.txt")); err != nil {
		t.Fatalf("deleting copy damaged source bundle: %v", err)
	}
}

func TestDuplicateProjectRejectsAuditPlanAndMissing(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	res, err := a.store.DB().Exec(
		`INSERT INTO projects (name, config, inventory_id, audit_protocol) VALUES ('Audit Plan', 'tasks: []', 0, 1)`,
	)
	if err != nil {
		t.Fatal(err)
	}
	planID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.DuplicateProject(planID, true); !errors.Is(err, store.ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound for audit plan, got %v", err)
	}
	if _, err := a.DuplicateProject(999999, false); !errors.Is(err, store.ErrProjectNotFound) {
		t.Fatalf("expected ErrProjectNotFound for missing project, got %v", err)
	}
}

func TestDuplicateProjectRejectsSymlinksAndRollsBack(t *testing.T) {
	t.Run("private file symlink", func(t *testing.T) {
		a, err := New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()

		srcID, err := a.CreateProject(&Project{Name: "SymPrivate", Config: "tasks: []\n"})
		if err != nil {
			t.Fatal(err)
		}
		privateDir := a.store.ProjectRolesDir(srcID)
		if err := os.MkdirAll(privateDir, 0700); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "secret.yml")
		if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(privateDir, "leak.yml")); err != nil {
			t.Fatal(err)
		}

		if _, err := a.DuplicateProject(srcID, false); err == nil {
			t.Fatal("expected symlink rejection")
		}
		projects, err := a.ListProjects()
		if err != nil || len(projects) != 1 {
			t.Fatalf("expected no leaked project row, got %d err=%v", len(projects), err)
		}
		entries, err := os.ReadDir(filepath.Join(a.store.DataDir(), "project-roles"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("expected no staging leftovers, entries=%v err=%v", entries, err)
		}
	})

	t.Run("private root symlink", func(t *testing.T) {
		a, err := New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()

		srcID, err := a.CreateProject(&Project{Name: "SymRoot", Config: "tasks: []\n"})
		if err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(a.store.DataDir(), "project-roles")
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
		outsideDir := t.TempDir()
		if err := os.Symlink(outsideDir, filepath.Join(parent, strconv.FormatInt(srcID, 10))); err != nil {
			t.Fatal(err)
		}
		if _, err := a.DuplicateProject(srcID, true); err == nil {
			t.Fatal("expected private root symlink rejection")
		}
		projects, err := a.ListProjects()
		if err != nil || len(projects) != 1 {
			t.Fatalf("expected no leaked project row, got %d err=%v", len(projects), err)
		}
	})

	t.Run("bundle dir symlink", func(t *testing.T) {
		a, err := New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()

		bundlesDir := a.store.ProjectBundlesDir()
		if err := os.MkdirAll(bundlesDir, 0700); err != nil {
			t.Fatal(err)
		}
		srcBundleDir, err := os.MkdirTemp(bundlesDir, "bundle-")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(srcBundleDir, "escape")); err != nil {
			t.Fatal(err)
		}
		srcID, _, err := a.store.CreateImportedProject("SymBundle", "tasks: []\n", filepath.Base(srcBundleDir))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.DuplicateProject(srcID, true); err == nil {
			t.Fatal("expected bundle symlink rejection")
		}
		projects, err := a.ListProjects()
		if err != nil || len(projects) != 1 {
			t.Fatalf("expected no leaked project row, got %d err=%v", len(projects), err)
		}
		entries, err := os.ReadDir(bundlesDir)
		if err != nil || len(entries) != 1 {
			t.Fatalf("expected no orphan bundle dir, entries=%v err=%v", entries, err)
		}
	})

	t.Run("target private dir collision rolls back db", func(t *testing.T) {
		a, err := New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()

		srcID, err := a.CreateProject(&Project{Name: "Collision", Config: "tasks: []\n"})
		if err != nil {
			t.Fatal(err)
		}
		srcDir := a.store.ProjectRolesDir(srcID)
		if err := os.MkdirAll(srcDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srcDir, extension.LockName), []byte(`{"plugins":{}}`), 0600); err != nil {
			t.Fatal(err)
		}
		// 预置下一个自增 ID 对应的残留目录，验证重命名失败时数据库回滚且不留下 staging 目录。
		predictedNextID := srcID + 1
		orphanDir := a.store.ProjectRolesDir(predictedNextID)
		if err := os.MkdirAll(orphanDir, 0700); err != nil {
			t.Fatal(err)
		}

		if _, err := a.DuplicateProject(srcID, false); err == nil {
			t.Fatal("expected collision error")
		}
		projects, err := a.ListProjects()
		if err != nil || len(projects) != 1 {
			t.Fatalf("expected DB rollback, got %d projects err=%v", len(projects), err)
		}
		entries, err := os.ReadDir(filepath.Join(a.store.DataDir(), "project-roles"))
		if err != nil || len(entries) != 2 {
			t.Fatalf("expected only source and pre-existing orphan dir, entries=%v err=%v", entries, err)
		}
	})
}

func TestDuplicateProjectConcurrent(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	srcID, err := a.CreateProject(&Project{Name: "Race", Config: "tasks: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	srcDir := a.store.ProjectRolesDir(srcID)
	if err := os.MkdirAll(srcDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, extension.LockName), []byte(`{"plugins":{}}`), 0600); err != nil {
		t.Fatal(err)
	}

	const workers = 6
	ids := make(chan int64, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(en bool) {
			defer wg.Done()
			id, err := a.DuplicateProject(srcID, en)
			if err != nil {
				errs <- err
				return
			}
			ids <- id
		}(i%2 == 0)
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent duplicate failed: %v", err)
	}
	seenIDs := make(map[int64]bool)
	seenNames := make(map[string]bool)
	for id := range ids {
		if seenIDs[id] {
			t.Fatalf("duplicate ID %d", id)
		}
		seenIDs[id] = true
		p, err := a.GetProject(id)
		if err != nil {
			t.Fatal(err)
		}
		if seenNames[p.Name] {
			t.Fatalf("duplicate name %q", p.Name)
		}
		seenNames[p.Name] = true
	}
	if len(seenIDs) != workers {
		t.Fatalf("expected %d copies, got %d", workers, len(seenIDs))
	}
}
