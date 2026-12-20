package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAuditPlanLegacyDatabaseMigration(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	normalID, err := s.CreateProject(&Project{Name: "legacy-normal", Config: "yaml: legacy-normal-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate a database created before audit_protocol existed, with a plaintext project row.
	raw, err := sql.Open("sqlite", filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`ALTER TABLE projects DROP COLUMN audit_protocol`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO projects (name, config, inventory_id) VALUES (?, ?, 0)`, "legacy-plain", "yaml: legacy-plain-secret"); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	projects, err := s.ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 2 {
		t.Fatalf("expected two legacy projects after migration, got %+v", projects)
	}
	plans, err := s.ListAuditPlans()
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 0 {
		t.Fatalf("legacy rows must not become audit plans: %+v", plans)
	}
	for _, project := range projects {
		var protocol int
		var rawConfig string
		if err := s.DB().QueryRow(`SELECT audit_protocol, config FROM projects WHERE id=?`, project.ID).Scan(&protocol, &rawConfig); err != nil {
			t.Fatal(err)
		}
		if protocol != 0 || !strings.HasPrefix(rawConfig, encryptedPrefix) {
			t.Fatalf("migrated project %d protocol=%d config=%q", project.ID, protocol, rawConfig)
		}
	}
	legacy, err := s.GetProject(projects[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.ID == normalID {
		if legacy.Config != "yaml: legacy-normal-secret" {
			t.Fatalf("normal project config changed: %+v", legacy)
		}
	}
	plain, err := s.GetProject(projects[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain.Config, "legacy-plain-secret") {
		t.Fatalf("legacy plaintext config not preserved: %+v", plain)
	}
	if _, err := s.GetAuditPlan(normalID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal project leaked into audit plan API: %v", err)
	}

	planID, err := s.CreateAuditPlan(&Project{Name: "new-plan", Config: "yaml: new-plan-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopening an already migrated database must be idempotent.
	s, err = New(dir)
	if err != nil {
		t.Fatalf("reopen migrated database: %v", err)
	}
	defer s.Close()
	plan, err := s.GetAuditPlan(planID)
	if err != nil || plan.Config != "yaml: new-plan-secret" {
		t.Fatalf("audit plan lost after reopen: %+v %v", plan, err)
	}
	var protocol int
	var rawConfig string
	if err := s.DB().QueryRow(`SELECT audit_protocol, config FROM projects WHERE id=?`, planID).Scan(&protocol, &rawConfig); err != nil {
		t.Fatal(err)
	}
	if protocol != 1 || !strings.HasPrefix(rawConfig, encryptedPrefix) {
		t.Fatalf("audit plan not isolated/sealed: protocol=%d config=%q", protocol, rawConfig)
	}
}

func TestAuditPlanIsolationAndCiphertext(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	normalConfig := "name: normal\nsecret: normal-secret-value"
	normalID, err := s.CreateProject(&Project{Name: "normal-project", Config: normalConfig})
	if err != nil {
		t.Fatal(err)
	}
	planConfig := "plays: []\nsecret: plan-secret-value"
	planID, err := s.CreateAuditPlan(&Project{Name: "audit-plan", Config: planConfig, InventoryID: 77})
	if err != nil {
		t.Fatal(err)
	}
	if planID == normalID {
		t.Fatalf("expected distinct project IDs, got %d", planID)
	}

	var rawPlan, rawNormal string
	var planInventory, planProtocol, normalProtocol int
	if err := s.DB().QueryRow(`SELECT config, inventory_id, audit_protocol FROM projects WHERE id=?`, planID).Scan(&rawPlan, &planInventory, &planProtocol); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT config, audit_protocol FROM projects WHERE id=?`, normalID).Scan(&rawNormal, &normalProtocol); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rawPlan, encryptedPrefix) || strings.Contains(rawPlan, "plan-secret-value") || planProtocol != 1 || planInventory != 0 {
		t.Fatalf("audit plan storage not encrypted/isolated: config=%q inventory=%d protocol=%d", rawPlan, planInventory, planProtocol)
	}
	if !strings.HasPrefix(rawNormal, encryptedPrefix) || strings.Contains(rawNormal, "normal-secret-value") || normalProtocol != 0 {
		t.Fatalf("normal project storage changed: config=%q protocol=%d", rawNormal, normalProtocol)
	}

	// Shared project name namespace must reject conflicts in both directions.
	if _, err := s.CreateAuditPlan(&Project{Name: "normal-project", Config: "x"}); err == nil {
		t.Fatal("expected audit plan name conflict with normal project")
	}
	if _, err := s.CreateProject(&Project{Name: "audit-plan", Config: "x"}); err == nil {
		t.Fatal("expected normal project name conflict with audit plan")
	}
	if _, err := s.CreateAuditPlan(&Project{Name: "audit-plan", Config: "x"}); err == nil {
		t.Fatal("expected duplicate audit plan name conflict")
	}

	gotNormal, err := s.GetProject(normalID)
	if err != nil || gotNormal.Name != "normal-project" || gotNormal.Config != normalConfig {
		t.Fatalf("normal project read failed: %+v %v", gotNormal, err)
	}
	if _, err := s.GetProject(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal GetProject returned audit plan: %v", err)
	}
	gotPlan, err := s.GetAuditPlan(planID)
	if err != nil || gotPlan.Name != "audit-plan" || gotPlan.Config != planConfig || gotPlan.InventoryID != 0 {
		t.Fatalf("audit plan read failed: %+v %v", gotPlan, err)
	}
	if _, err := s.GetAuditPlan(normalID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("audit plan read returned normal project: %v", err)
	}

	normalList, err := s.ListProjects()
	if err != nil || len(normalList) != 1 || normalList[0].ID != normalID {
		t.Fatalf("ListProjects not isolated: %+v %v", normalList, err)
	}
	planList, err := s.ListAuditPlans()
	if err != nil || len(planList) != 1 || planList[0].ID != planID {
		t.Fatalf("ListAuditPlans not isolated: %+v %v", planList, err)
	}

	if err := s.UpdateProject(planID, &Project{Name: "hacked", Config: "hacked"}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal UpdateProject modified audit plan: %v", err)
	}
	if ok, err := s.UpdateProjectIfCurrent(planID, &Project{Name: "hacked", Config: "hacked"}, planConfig); err != nil || ok {
		t.Fatalf("normal UpdateProjectIfCurrent touched audit plan: ok=%v err=%v", ok, err)
	}
	if ok, err := s.UpdateAuditPlanIfCurrent(normalID, &Project{Name: "hacked", Config: "hacked"}, normalConfig); err != nil || ok {
		t.Fatalf("audit UpdateAuditPlanIfCurrent touched normal project: ok=%v err=%v", ok, err)
	}
	if ok, err := s.UpdateAuditPlanIfCurrent(planID, &Project{Name: "stale", Config: "stale"}, "wrong-base"); err != nil || ok {
		t.Fatalf("stale base must not update: ok=%v err=%v", ok, err)
	}
	updatedConfig := "plays: []\nsecret: plan-secret-v2"
	if ok, err := s.UpdateAuditPlanIfCurrent(planID, &Project{Name: "audit-plan-v2", Config: updatedConfig, InventoryID: 88}, planConfig); err != nil || !ok {
		t.Fatalf("matching base update failed: ok=%v err=%v", ok, err)
	}
	gotPlan, err = s.GetAuditPlan(planID)
	if err != nil || gotPlan.Name != "audit-plan-v2" || gotPlan.Config != updatedConfig || gotPlan.InventoryID != 0 {
		t.Fatalf("audit plan update result wrong: %+v %v", gotPlan, err)
	}
	gotNormal, err = s.GetProject(normalID)
	if err != nil || gotNormal.Name != "normal-project" || gotNormal.Config != normalConfig {
		t.Fatalf("normal project changed by audit update: %+v %v", gotNormal, err)
	}

	// Normal delete and audit delete must not cross the protocol boundary or remove the other directory.
	planDir := s.ProjectRolesDir(planID)
	normalDir := s.ProjectRolesDir(normalID)
	for _, path := range []string{
		filepath.Join(planDir, "plugins.lock.json"),
		filepath.Join(planDir, "tasks", "audit.yml"),
		filepath.Join(normalDir, "plugins.lock.json"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteProject(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal DeleteProject removed audit plan: %v", err)
	}
	if _, err := s.GetAuditPlan(planID); err != nil {
		t.Fatalf("audit plan disappeared after normal delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(planDir, "plugins.lock.json")); err != nil {
		t.Fatalf("audit plan lock file removed by normal delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(planDir, "tasks", "audit.yml")); err != nil {
		t.Fatalf("audit plan role directory removed by normal delete: %v", err)
	}
	if err := s.DeleteAuditPlan(normalID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("DeleteAuditPlan removed normal project: %v", err)
	}
	if _, err := s.GetProject(normalID); err != nil {
		t.Fatalf("normal project disappeared after audit delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(normalDir, "plugins.lock.json")); err != nil {
		t.Fatalf("normal project lock file removed by audit delete: %v", err)
	}

	if err := s.DeleteProject(normalID); err != nil {
		t.Fatalf("normal delete failed: %v", err)
	}
	if _, err := s.GetProject(normalID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal project still present: %v", err)
	}
	if _, err := os.Stat(normalDir); !os.IsNotExist(err) {
		t.Fatalf("normal project directory not cleaned up: %v", err)
	}
	if err := s.DeleteAuditPlan(planID); err != nil {
		t.Fatalf("audit delete failed: %v", err)
	}
	if _, err := s.GetAuditPlan(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("audit plan still present: %v", err)
	}
	if _, err := os.Stat(planDir); !os.IsNotExist(err) {
		t.Fatalf("audit plan directory not cleaned up: %v", err)
	}
}

func TestUpdateAuditPlanIfCurrentConflictAcrossStores(t *testing.T) {
	dir := t.TempDir()
	first, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	id, err := first.CreateAuditPlan(&Project{Name: "plan", Config: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	start := make(chan struct{})
	type outcome struct {
		ok  bool
		err error
	}
	results := make(chan outcome, 2)
	for i, s := range []*Store{first, second} {
		go func() {
			<-start
			ok, err := s.UpdateAuditPlanIfCurrent(id, &Project{Name: "plan", Config: []string{"v2", "v3"}[i]}, "v1")
			results <- outcome{ok, err}
		}()
	}
	close(start)
	left, right := <-results, <-results
	if left.err != nil || right.err != nil || left.ok == right.ok {
		t.Fatalf("expected a single writer: %+v %+v", left, right)
	}
	var raw string
	if err := first.DB().QueryRow(`SELECT config FROM projects WHERE id=?`, id).Scan(&raw); err != nil || !strings.HasPrefix(raw, encryptedPrefix) {
		t.Fatalf("audit plan config was not sealed: %v %q", err, raw)
	}
	if ok, err := first.UpdateAuditPlanIfCurrent(id, &Project{Name: "plan", Config: "v4"}, "v1"); err != nil || ok {
		t.Fatalf("stale update after conflict succeeded: ok=%v err=%v", ok, err)
	}
}

func TestAuditPlanAutomationAndScheduledTaskIsolation(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	normalID, err := s.CreateProject(&Project{Name: "normal", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	digest := sha256.Sum256([]byte("hidden-secret-token"))

	if err := s.SetProjectSchedule(planID, 60, true, now); err == nil {
		t.Fatal("SetProjectSchedule accepted audit plan")
	}
	if err := s.SetProjectWebhook(planID, digest[:]); err == nil {
		t.Fatal("SetProjectWebhook accepted audit plan")
	}
	if _, err := s.GetProjectAutomation(planID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetProjectAutomation accepted audit plan: %v", err)
	}
	var automationCount int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM project_automation WHERE project_id=?`, planID).Scan(&automationCount); err != nil || automationCount != 0 {
		t.Fatalf("audit plan automation rows persisted: count=%d err=%v", automationCount, err)
	}

	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "plan-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypePlaybook,
		TargetRef:  strconv.FormatInt(planID, 10),
	}, now); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("CreateScheduledTask accepted audit plan: %v", err)
	}
	refJSON, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, PlaybookID: planID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "audit-target-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  refJSON,
	}, now); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("CreateScheduledTask accepted audit plan as security audit playbook: %v", err)
	}

	if err := s.SetProjectSchedule(normalID, 300, true, now); err != nil {
		t.Fatal(err)
	}
	taskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "normal-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypePlaybook,
		TargetRef:  strconv.FormatInt(normalID, 10),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateScheduledTask(taskID, &ScheduledTask{
		Name:       "normal-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypePlaybook,
		TargetRef:  strconv.FormatInt(planID, 10),
	}, now); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("UpdateScheduledTask retargeted audit plan: %v", err)
	}
	tasks, err := s.ListProjectScheduledTasks(planID)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("ListProjectScheduledTasks returned audit plan tasks: %+v %v", tasks, err)
	}
	tasks, err = s.ListProjectScheduledTasks(normalID)
	if err != nil || len(tasks) != 1 || tasks[0].ID != taskID {
		t.Fatalf("normal project tasks mismatch: %+v %v", tasks, err)
	}

	// Raw legacy rows targeting an audit plan must stay out of ordinary automation and scheduling paths.
	if _, err := s.DB().Exec(`INSERT INTO project_automation(project_id, interval_seconds, next_run, hook_hash) VALUES (?, 60, ?, ?)`, planID, now.Unix()-10, digest[:]); err != nil {
		t.Fatal(err)
	}
	if found, err := s.HasProjectWebhooks(); err != nil || found {
		t.Fatalf("HasProjectWebhooks exposed audit plan webhook: found=%v err=%v", found, err)
	}
	due, err := s.DueProjectSchedules(now)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range due {
		if item.ProjectID == planID {
			t.Fatalf("DueProjectSchedules exposed audit plan: %+v", due)
		}
	}
	if ok, err := s.ClaimProjectSchedule(ProjectAutomation{ProjectID: planID, IntervalSeconds: 60, NextRun: now.Unix() - 10}, now); err != nil || ok {
		t.Fatalf("ClaimProjectSchedule claimed audit plan: ok=%v err=%v", ok, err)
	}
	if err := s.MigrateLegacyProjectSchedules(now); err != nil {
		t.Fatal(err)
	}
	var planTaskCount int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM scheduled_tasks WHERE target_type=? AND target_ref=?`, TargetTypePlaybook, strconv.FormatInt(planID, 10)).Scan(&planTaskCount); err != nil || planTaskCount != 0 {
		t.Fatalf("legacy migration created audit plan task: count=%d err=%v", planTaskCount, err)
	}
	var planAutoInterval int64
	if err := s.DB().QueryRow(`SELECT interval_seconds FROM project_automation WHERE project_id=?`, planID).Scan(&planAutoInterval); err != nil || planAutoInterval != 60 {
		t.Fatalf("legacy migration altered audit plan automation: interval=%d err=%v", planAutoInterval, err)
	}

	res, err := s.DB().Exec(`INSERT INTO scheduled_tasks (
		name, enabled, cron_expr, target_type, target_ref, check_mode, extra_vars,
		misfire_policy, notify_policy, notify_desktop, next_run
	) VALUES ('hidden-plan-task', 1, '* * * * *', ?, ?, 0, '', 'skip', 'on_failure', 1, ?)`,
		TargetTypePlaybook, strconv.FormatInt(planID, 10), now.Unix()-1)
	if err != nil {
		t.Fatal(err)
	}
	hiddenTaskID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetScheduledTask(hiddenTaskID); !errors.Is(err, ErrScheduledTaskNotFound) {
		t.Fatalf("GetScheduledTask exposed audit plan task: %v", err)
	}
	all, err := s.ListScheduledTasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range all {
		if task.ID == hiddenTaskID {
			t.Fatalf("ListScheduledTasks exposed audit plan task: %+v", all)
		}
	}
	dueTasks, err := s.DueScheduledTasks(now)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range dueTasks {
		if task.ID == hiddenTaskID {
			t.Fatalf("DueScheduledTasks exposed audit plan task: %+v", dueTasks)
		}
	}
	if err := s.StartupNormalizeScheduledTasks(now); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteProject(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal DeleteProject deleted audit plan: %v", err)
	}
	if _, err := s.GetAuditPlan(planID); err != nil {
		t.Fatalf("audit plan removed through normal delete: %v", err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM scheduled_tasks WHERE id=?`, hiddenTaskID).Scan(&planTaskCount); err != nil || planTaskCount != 1 {
		t.Fatalf("normal delete removed audit plan scheduled task: count=%d err=%v", planTaskCount, err)
	}

	if err := s.DeleteAuditPlan(planID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuditPlan(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("audit plan remained after audit delete: %v", err)
	}
	if _, err := s.GetProject(normalID); err != nil {
		t.Fatalf("normal project affected by audit delete: %v", err)
	}
}

func TestAuditPlanEncryptionMigrationAndMissingKey(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "secret: audit-plan-original-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.DB().QueryRow(`SELECT config FROM projects WHERE id=?`, planID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, encryptedPrefix) || strings.Contains(raw, "audit-plan-original-secret") {
		t.Fatalf("audit plan config not sealed: %q", raw)
	}

	// Simulate a legacy plaintext row stored with audit_protocol=1; key migration must cover all projects.
	if _, err := s.DB().Exec(`UPDATE projects SET config=? WHERE id=?`, "secret: legacy-audit-plan-secret", planID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.GetAuditPlan(planID)
	if err != nil || plan.Config != "secret: legacy-audit-plan-secret" {
		t.Fatalf("audit plan encryption migration failed: %+v %v", plan, err)
	}
	if err := s.DB().QueryRow(`SELECT config FROM projects WHERE id=?`, planID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, encryptedPrefix) || strings.Contains(raw, "legacy-audit-plan-secret") {
		t.Fatalf("audit plan plaintext not migrated to ciphertext: %q", raw)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dbBytes, err := os.ReadFile(filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dbBytes), "legacy-audit-plan-secret") || strings.Contains(string(dbBytes), "audit-plan-original-secret") {
		t.Fatal("database retained plaintext audit plan config")
	}
	if err := os.Remove(filepath.Join(dir, "credentials.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("expected New to fail when credentials.key is missing for a sealed audit plan")
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.key")); !os.IsNotExist(err) {
		t.Fatal("missing key was silently recreated")
	}
}

func TestAuditPlanExcludesLegacyPlayAndTaskRows(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	plan, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePlay(&Play{PlaybookID: plan, Name: "wrong"}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("legacy play: %v", err)
	}
	if _, err := s.CreateTask(&Task{PlaybookID: plan, Name: "wrong"}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("legacy task: %v", err)
	}
	normal, err := s.CreateProject(&Project{Name: "normal"})
	if err != nil {
		t.Fatal(err)
	}
	play, err := s.CreatePlay(&Play{PlaybookID: normal, Name: "ordinary"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(&Task{PlaybookID: normal, Name: "ordinary", PlayID: &play})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetPlay(play); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetTask(task); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE projects SET audit_protocol=1 WHERE id=?", normal); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetPlay(play); !errors.Is(err, ErrPlayNotFound) {
		t.Fatalf("read restricted play: %v", err)
	}
	if _, err = s.GetTask(task); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("read restricted task: %v", err)
	}
}
