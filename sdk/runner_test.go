package sdk

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func setupTestSDK(t *testing.T) (*FleetKite, func()) {
	tmpDir, err := os.MkdirTemp("", "fleetkite-sdk-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	sdk, err := New(tmpDir)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("failed to create SDK: %v", err)
	}

	cleanup := func() {
		sdk.Store().Close()
		os.RemoveAll(tmpDir)
	}

	return sdk, cleanup
}

func buildTestConfig(t *testing.T, client *FleetKite, project *store.Project) (*config.Config, error) {
	t.Helper()
	defaults, err := client.Store().GetGlobalConfig()
	if err != nil {
		t.Fatal(err)
	}
	return client.Runner().buildConfig(project, defaults)
}

func TestExecutionRunner_BuildConfig_YAML(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	// 1. Add host into inventory
	_, err := sdk.Store().CreateHost(&store.Host{
		IP:   "127.0.0.1",
		Port: 2222,
		User: "testuser",
	})
	if err != nil {
		t.Fatalf("failed to create host: %v", err)
	}

	// 2. Project with YAML config (no servers defined directly in YAML)
	yamlConfig := `
plays:
  - name: Test Play
    hosts: all
    tasks:
      - name: Assert Task
        type: assert
        args:
          that:
            - "1 == 1"
`
	project := &store.Project{
		Name:   "YAML Project",
		Config: yamlConfig,
	}
	projID, err := sdk.Store().CreateProject(project)
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}
	project.ID = projID

	cfg, err := buildTestConfig(t, sdk, project)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}

	if len(cfg.Plays) != 1 {
		t.Errorf("expected 1 play, got %d", len(cfg.Plays))
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].IP != "127.0.0.1" {
		t.Errorf("expected 1 server auto-populated from inventory, got %v", cfg.Servers)
	}
}

func TestExecutionRunner_BuildConfig_Structured(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	// 1. Create host
	_, err := sdk.Store().CreateHost(&store.Host{
		IP:   "192.168.1.10",
		Port: 22,
		User: "deploy",
	})
	if err != nil {
		t.Fatalf("failed to create host: %v", err)
	}

	// 2. Create project without YAML
	projID, err := sdk.Store().CreateProject(&store.Project{
		Name: "Structured Project",
	})
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	// 3. Create Play
	playID, err := sdk.Store().CreatePlay(&store.Play{
		PlaybookID: projID,
		Name:       "Structured Play",
		Hosts:      "all",
	})
	if err != nil {
		t.Fatalf("failed to create play: %v", err)
	}

	// 4. Create Task
	_, err = sdk.Store().CreateTask(&store.Task{
		PlaybookID: projID,
		PlayID:     &playID,
		Name:       "Ping task",
		ActionType: "debug",
		ActionArgs: `{"msg":"hello"}`,
	})
	if err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	project, _ := sdk.Store().GetProject(projID)
	cfg, err := buildTestConfig(t, sdk, project)
	if err != nil {
		t.Fatalf("buildConfig failed: %v", err)
	}

	if len(cfg.Plays) != 1 || len(cfg.Plays[0].Tasks) != 1 {
		t.Fatalf("expected 1 play with 1 task, got %v", cfg.Plays)
	}
	if cfg.Plays[0].Tasks[0].Name != "Ping task" {
		t.Errorf("unexpected task name: %s", cfg.Plays[0].Tasks[0].Name)
	}
}

func TestExecutionRunner_StartAndStop(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	// Create project with YAML config
	yamlConfig := `
plays:
  - name: Sleep Play
    hosts: all
    tasks:
      - name: Shell Wait
        type: shell
        args:
          command: "sleep 10"
`
	_, _ = sdk.Store().CreateHost(&store.Host{
		IP:   "127.0.0.1",
		Port: 22,
		User: "testuser",
	})

	projID, err := sdk.Store().CreateProject(&store.Project{
		Name:   "Sleep Project",
		Config: yamlConfig,
	})
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	progressEvents := make([]Progress, 0)
	execID, err := sdk.Runner().Start(context.Background(), projID, func(p Progress) {
		progressEvents = append(progressEvents, p)
	})
	if err != nil {
		t.Fatalf("Start execution failed: %v", err)
	}

	if execID <= 0 {
		t.Fatalf("invalid execution ID returned: %d", execID)
	}

	// Verify status in DB is "running"
	execRecord, err := sdk.Store().GetExecution(execID)
	if err != nil {
		t.Fatalf("failed to get execution record: %v", err)
	}
	if execRecord.Status != "running" {
		t.Errorf("expected status 'running', got '%s'", execRecord.Status)
	}

	// Immediately call Stop
	err = sdk.Runner().Stop(context.Background(), execID)
	if err != nil {
		t.Fatalf("Stop failed: %v", err)
	}

	// Wait briefly for goroutine to finish and record stopped status
	time.Sleep(200 * time.Millisecond)

	execRecord, err = sdk.Store().GetExecution(execID)
	if err != nil {
		t.Fatalf("failed to reload execution record: %v", err)
	}
	if execRecord.Status != "stopped" && execRecord.Status != "failed" {
		t.Errorf("expected final status stopped or failed, got '%s'", execRecord.Status)
	}
}

func TestExecutionRunner_InvalidConfig(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	projID, err := sdk.Store().CreateProject(&store.Project{
		Name: "Empty Project",
	})
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	err = sdk.Runner().Execute(context.Background(), projID, nil)
	if err == nil {
		t.Fatalf("expected error on empty project execution, got nil")
	}
}

func TestExecutionRunner_ApplyOptionsToConfig(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	yamlConfig := `
servers:
  - ip: 192.168.1.10
    groups: ["web"]
  - ip: 192.168.1.20
    groups: ["db"]
concurrency: 2
plays:
  - name: Options
    hosts: all
    tasks: []
`
	projID, err := sdk.Store().CreateProject(&store.Project{
		Name:   "Option Test",
		Config: yamlConfig,
	})
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	p, err := sdk.Store().GetProject(projID)
	if err != nil {
		t.Fatalf("failed to get project: %v", err)
	}

	cfg, err := buildTestConfig(t, sdk, p)
	if err != nil {
		t.Fatalf("failed to build config: %v", err)
	}

	opts := ExecutionOptions{
		Concurrency: 10,
		Limit:       "192.168.1.10",
		CheckMode:   true,
		DiffMode:    true,
	}

	applyOptionsToConfig(cfg, opts)

	if cfg.Concurrency != 10 {
		t.Errorf("expected concurrency 10, got %d", cfg.Concurrency)
	}
	if targets := executor.MatchExecutionTargets(cfg, "all"); len(cfg.Servers) != 2 || len(targets) != 1 || targets[0].IP != "192.168.1.10" {
		t.Errorf("unexpected limited view: %+v from %+v", targets, cfg.Servers)
	}
}

func TestExecutionRunner_StartWithOptions(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	yamlConfig := `
servers:
  - ip: 127.0.0.1
    user: test
plays:
  - name: Test Play
    hosts: all
    tasks:
      - name: Assert Task
        type: assert
        tags: ["smoke"]
        args:
          that:
            - "1 == 1"
`
	projID, err := sdk.Store().CreateProject(&store.Project{
		Name:   "Options Project",
		Config: yamlConfig,
	})
	if err != nil {
		t.Fatalf("failed to create project: %v", err)
	}

	opts := ExecutionOptions{
		CheckMode:   true,
		DiffMode:    true,
		Concurrency: 2,
		Tags:        "smoke",
	}

	execID, err := sdk.Runner().StartWithOptions(context.Background(), projID, opts, nil)
	if err != nil {
		t.Fatalf("StartWithOptions failed: %v", err)
	}
	if execID <= 0 {
		t.Fatalf("expected positive execID, got %d", execID)
	}

	time.Sleep(100 * time.Millisecond)
	_ = sdk.Runner().Stop(context.Background(), execID)
}

func TestProgress_DiffField(t *testing.T) {
	p := Progress{
		Type:   "task_end",
		Play:   "Test Play",
		Task:   "Test Task",
		Host:   "192.168.1.1",
		Status: "changed",
		Line:   "configuration updated",
		Diff:   "--- a\n+++ b\n@@ -1 +1 @@\n-port 80\n+port 8080\n",
	}

	if p.Diff == "" {
		t.Errorf("expected diff to be preserved")
	}

	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("failed to marshal Progress: %v", err)
	}

	var p2 Progress
	if err := json.Unmarshal(data, &p2); err != nil {
		t.Fatalf("failed to unmarshal Progress: %v", err)
	}

	if p2.Diff != p.Diff {
		t.Errorf("diff mismatch: expected %q, got %q", p.Diff, p2.Diff)
	}
	if p2.Status != "changed" {
		t.Errorf("status mismatch: expected changed, got %s", p2.Status)
	}
}

func TestExecutionRunner_PrivateTasksAndDefaultGatherFacts(t *testing.T) {
	sdk, cleanup := setupTestSDK(t)
	defer cleanup()

	shared := sdk.Store().DataDir()
	if err := os.MkdirAll(filepath.Join(shared, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "tasks", "sub.yml"), []byte("- type: set_fact\n  args: {from_where: shared}\n"), 0600); err != nil {
		t.Fatal(err)
	}

	projID, err := sdk.Store().CreateProject(&store.Project{
		Name: "PrivateTasksAndFacts",
		Config: `
servers: [{ip: localhost, connection: local}]
plays:
  - name: local play
    hosts: all
    tasks:
      - type: include_tasks
        args: {file: tasks/sub.yml}
      - type: assert
        args:
          that:
            - 'from_where == "private"'
            - 'fleetkite_hostname != ""'
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	privTasks := filepath.Join(sdk.Store().ProjectRolesDir(projID), "tasks")
	if err := os.MkdirAll(privTasks, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privTasks, "sub.yml"), []byte("- type: set_fact\n  args: {from_where: private}\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := sdk.Runner().Execute(context.Background(), projID, nil); err != nil {
		t.Fatalf("expected private tasks and default gather_facts to succeed: %v", err)
	}
}
