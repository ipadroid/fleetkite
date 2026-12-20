package sdk

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/config"
)

type scanVisitRecord struct {
	location string
	task     config.Task
}

type scanIssueRecord struct {
	location string
	severity string
	message  string
}

type scanOutcome struct {
	visits []scanVisitRecord
	issues []scanIssueRecord
}

func runProjectScan(t *testing.T, client *FleetKite, projectID int64, source string) scanOutcome {
	t.Helper()
	var out scanOutcome
	client.scanProjectTasks(projectID, source,
		func(location string, task config.Task) {
			out.visits = append(out.visits, scanVisitRecord{location: location, task: task})
		},
		func(location, severity, message string) {
			out.issues = append(out.issues, scanIssueRecord{location: location, severity: severity, message: message})
		},
	)
	return out
}

func requireNoScanIssues(t *testing.T, out scanOutcome) {
	t.Helper()
	if len(out.issues) != 0 {
		t.Fatalf("expected no issues, got %+v", out.issues)
	}
}

func requireNoSecretLeak(t *testing.T, out scanOutcome, forbidden ...string) {
	t.Helper()
	for _, issue := range out.issues {
		for _, needle := range forbidden {
			if strings.Contains(issue.message, needle) {
				t.Fatalf("issue message leaked %q: %+v", needle, issue)
			}
		}
		if strings.ContainsAny(issue.message, "\n\r") {
			t.Fatalf("issue message contains raw line breaks: %+v", issue)
		}
	}
}

func findScanIssue(t *testing.T, out scanOutcome, location, severity, message string) {
	t.Helper()
	for _, issue := range out.issues {
		if issue.location == location && issue.severity == severity && issue.message == message {
			return
		}
	}
	t.Fatalf("missing issue %s/%s/%q in %+v", location, severity, message, out.issues)
}

func TestScanProjectTasksBundleTraversal(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	playbook := `plays:
  - name: main
    hosts: all
    roles:
      - web
    tasks:
      - name: main include
        type: include_tasks
        args:
          file: tasks/core.yml
      - name: block task
        type: block
        block:
          - name: block child
            type: debug
        rescue:
          - name: rescue child
            type: debug
        always:
          - name: always child
            type: debug
        compensate:
          - name: compensate child
            type: debug
      - name: role include
        type: include_role
        args:
          name: db
          tasks_from: init
          handlers_from: custom
    handlers:
      - name: main handler
        type: debug
`

	zipPath := filepath.Join(t.TempDir(), "scan-bundle.zip")
	writeImportZip(t, zipPath, []importFixtureFile{
		{name: "playbook.yml", text: playbook},
		{name: "tasks/core.yml", text: `- name: core task
  type: debug
- name: nested include
  type: include_tasks
  args:
    file: ../fixtures/extra.yml
`},
		{name: "fixtures/extra.yml", text: `- name: extra task
  type: debug
`},
		{name: "roles/web/tasks/main.yml", text: `- name: web task
  type: debug
- name: web include
  type: include_tasks
  args:
    file: sub.yml
`},
		{name: "roles/web/tasks/sub.yml", text: `- name: web sub
  type: debug
`},
		{name: "roles/web/handlers/main.yml", text: `- name: web handler
  type: debug
`},
		{name: "roles/db/tasks/init.yml", text: `- name: db init
  type: debug
`},
		{name: "roles/db/handlers/custom.yml", text: `- name: db custom handler
  type: debug
`},
	})
	project, err := client.ImportProject(zipPath)
	if err != nil {
		t.Fatal(err)
	}

	out := runProjectScan(t, client, project.ID, playbook)
	requireNoScanIssues(t, out)

	expected := map[string]string{
		"roles/web/tasks/main.yml:tasks[0]":            "web task",
		"roles/web/tasks/main.yml:tasks[1]":            "web include",
		"roles/web/tasks/sub.yml:tasks[0]":             "web sub",
		"roles/web/handlers/main.yml:handlers[0]":      "web handler",
		"playbook.yml:plays[0].tasks[0]":               "main include",
		"tasks/core.yml:tasks[0]":                      "core task",
		"tasks/core.yml:tasks[1]":                      "nested include",
		"fixtures/extra.yml:tasks[0]":                  "extra task",
		"playbook.yml:plays[0].tasks[1]":               "block task",
		"playbook.yml:plays[0].tasks[1].block[0]":      "block child",
		"playbook.yml:plays[0].tasks[1].rescue[0]":     "rescue child",
		"playbook.yml:plays[0].tasks[1].always[0]":     "always child",
		"playbook.yml:plays[0].tasks[1].compensate[0]": "compensate child",
		"playbook.yml:plays[0].tasks[2]":               "role include",
		"roles/db/tasks/init.yml:tasks[0]":             "db init",
		"roles/db/handlers/custom.yml:handlers[0]":     "db custom handler",
		"playbook.yml:plays[0].handlers[0]":            "main handler",
	}
	if len(out.visits) != len(expected) {
		t.Fatalf("unexpected visit count %d: %+v", len(out.visits), out.visits)
	}
	seen := make(map[string]bool)
	for _, visit := range out.visits {
		if seen[visit.location] {
			t.Fatalf("duplicate visit location %q", visit.location)
		}
		seen[visit.location] = true
		want, ok := expected[visit.location]
		if !ok {
			t.Fatalf("unexpected visit location %q task=%q", visit.location, visit.task.Name)
		}
		if visit.task.Name != want {
			t.Fatalf("visit %s: got task %q, want %q", visit.location, visit.task.Name, want)
		}
	}
}

func TestScanProjectTasksPlainWorkspacePrivateAndRoles(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	wsDir := t.TempDir()
	if err := client.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: wsDir}); err != nil {
		t.Fatal(err)
	}
	writeRoleFixture(t, filepath.Join(wsDir, "tasks", "shared.yml"), `- name: workspace task
  type: debug
- name: workspace include
  type: include_tasks
  args:
    file: ../fixtures/ws_fixture.yml
`)
	writeRoleFixture(t, filepath.Join(wsDir, "fixtures", "ws_fixture.yml"), `- name: workspace fixture
  type: debug
`)
	writeRoleFixture(t, filepath.Join(wsDir, "tasks", "override.yml"), `- name: workspace override
  type: debug
`)
	writeRoleFixture(t, filepath.Join(wsDir, "roles", "shared_role", "tasks", "main.yml"), `- name: workspace role task
  type: debug
- name: workspace role include
  type: include_tasks
  args:
    file: sub.yml
`)
	writeRoleFixture(t, filepath.Join(wsDir, "roles", "shared_role", "tasks", "sub.yml"), `- name: workspace role sub
  type: debug
`)

	source := `plays:
  - hosts: all
    roles:
      - private_role
      - shared_role
    tasks:
      - type: include_tasks
        args:
          file: tasks/shared.yml
      - type: include_tasks
        args:
          file: tasks/override.yml
`
	projectID, err := client.CreateProject(&Project{Name: "Plain Scan", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectTaskFile(projectID, "tasks/override.yml", "- name: private override\n  type: debug\n", true); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRole(projectID, "private_role", true, &ProjectRoleFiles{
		TasksContent: `- name: private task
  type: debug
- name: private include
  type: include_tasks
  args:
    file: extra.yml
`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRoleFile(projectID, "private_role", "tasks", "extra.yml", "- name: private extra\n  type: debug\n", true); err != nil {
		t.Fatal(err)
	}

	out := runProjectScan(t, client, projectID, source)
	requireNoScanIssues(t, out)

	wantNames := []string{
		"private task", "private include", "private extra",
		"workspace role task", "workspace role include", "workspace role sub",
		"", "workspace task", "workspace include", "workspace fixture",
		"", "private override",
	}
	if len(out.visits) != len(wantNames) {
		t.Fatalf("unexpected visit count %d: %+v", len(out.visits), out.visits)
	}
	for i, want := range wantNames {
		if out.visits[i].task.Name != want {
			t.Fatalf("visit %d: got %q at %s, want %q", i, out.visits[i].task.Name, out.visits[i].location, want)
		}
	}
	for _, visit := range out.visits {
		if visit.task.Name == "workspace override" {
			t.Fatalf("private task file was not preferred: %+v", visit)
		}
	}
}

func TestScanProjectTasksErrorsAndRedaction(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	projectID, err := client.CreateProject(&Project{Name: "Scan Errors", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectTaskFile(projectID, "tasks/bad.yml", "- name: [unclosed SECRET_TASK_YAML\n", true); err != nil {
		t.Fatal(err)
	}
	for _, role := range []struct {
		name     string
		tasks    string
		handlers string
	}{
		{name: "broken", tasks: "- name: [broken SECRET_ROLE_YAML\n"},
		{name: "good", tasks: "- name: good role task\n  type: debug\n"},
	} {
		if err := client.SaveProjectRole(projectID, role.name, true, &ProjectRoleFiles{
			TasksContent:    role.tasks,
			HandlersContent: role.handlers,
		}); err != nil {
			t.Fatal(err)
		}
	}

	badMain := runProjectScan(t, client, projectID, "tasks:\n  - name: SECRET_MAIN\n    type: [broken\n")
	if len(badMain.issues) != 1 || len(badMain.visits) != 0 {
		t.Fatalf("unexpected main parse result: %+v", badMain)
	}
	findScanIssue(t, badMain, "playbook.yml", "error", "Playbook could not be parsed.")
	requireNoSecretLeak(t, badMain, "SECRET", "broken")

	source := `plays:
  - hosts: all
    tasks:
      - name: SECRET_MISSING_TASK
        type: include_tasks
        args:
          file: tasks/missing_SECRET_PATH.yml
      - name: SECRET_BAD_TASK
        type: include_tasks
        args:
          file: tasks/bad.yml
      - name: SECRET_ARGS_TASK
        type: include_tasks
        args:
          file: 12345
      - name: SECRET_DYNAMIC_TASK
        type: include_tasks
        args:
          file: "tasks/{{ SECRET_VAR }}.yml"
      - name: SECRET_UNSAFE_TASK
        type: include_tasks
        args:
          file: ../SECRET_OUTSIDE.yml
      - name: SECRET_ROLE_MISSING_TASK
        type: include_role
        args:
          name: missing_SECRET_ROLE
      - name: SECRET_ROLE_BROKEN_TASK
        type: include_role
        args:
          name: broken
      - name: SECRET_ROLE_DYNAMIC_TASK
        type: include_role
        args:
          name: "{{ SECRET_ROLE_VAR }}"
      - name: SECRET_ROLE_ARGS_TASK
        type: include_role
        args:
          name: ../SECRET_INVALID
      - name: SECRET_TASKS_FROM_DYNAMIC_TASK
        type: include_role
        args:
          name: broken
          tasks_from: "{{ SECRET_FROM_VAR }}"
      - name: SECRET_HANDLERS_FROM_EMPTY_TASK
        type: include_role
        args:
          name: broken
          handlers_from: ""
      - name: SECRET_TASKS_FROM_MISSING_TASK
        type: include_role
        args:
          name: good
          tasks_from: missing_SECRET_FILE
`
	out := runProjectScan(t, client, projectID, source)
	requireNoSecretLeak(t, out, "SECRET", "unclosed", "broken", "12345", "missing_", "outside")
	if len(out.issues) != 12 {
		t.Fatalf("unexpected issue count %d: %+v", len(out.issues), out.issues)
	}
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[0]", "error", "Included task file is missing.")
	findScanIssue(t, out, "tasks/bad.yml", "error", "Included task file could not be parsed.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[2]", "error", "include_tasks requires a file argument.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[3]", "deferred", "include_tasks file is dynamic.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[4]", "deferred", "include_tasks file cannot be resolved safely.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[5]", "error", "Role tasks file is missing.")
	findScanIssue(t, out, "roles/broken/tasks/main.yml", "error", "Role tasks could not be parsed.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[7]", "deferred", "include_role name is dynamic.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[8]", "error", "include_role name is invalid.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[9]", "deferred", "include_role tasks_from is dynamic.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[10]", "error", "include_role handlers_from cannot be empty.")
	findScanIssue(t, out, "playbook.yml:plays[0].tasks[11]", "error", "Role tasks file is missing.")

	var badProjectIssues []scanIssueRecord
	client.scanProjectTasks(999999, "plays: []\n", nil, func(location, severity, message string) {
		badProjectIssues = append(badProjectIssues, scanIssueRecord{location: location, severity: severity, message: message})
	})
	if len(badProjectIssues) != 1 || badProjectIssues[0].severity != "error" || badProjectIssues[0].message != "Project could not be loaded." {
		t.Fatalf("unexpected missing project result: %+v", badProjectIssues)
	}
	client.scanProjectTasks(projectID, "plays: []\n", nil, nil)
}

func TestScanProjectTasksCyclesAndDuplicateReferences(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	projectID, err := client.CreateProject(&Project{Name: "Scan Cycles", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		"tasks/a.yml": "- name: a task\n  type: include_tasks\n  args:\n    file: b.yml\n",
		"tasks/b.yml": "- name: b task\n  type: include_tasks\n  args:\n    file: a.yml\n",
	} {
		if err := client.SaveProjectTaskFile(projectID, path, text, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.SaveProjectRole(projectID, "loop_a", true, &ProjectRoleFiles{
		TasksContent: "- name: loop a include\n  type: include_role\n  args:\n    name: loop_b\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRole(projectID, "loop_b", true, &ProjectRoleFiles{
		TasksContent: "- name: loop b include\n  type: include_role\n  args:\n    name: loop_a\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRole(projectID, "self_role", true, &ProjectRoleFiles{
		TasksContent: "- name: self main\n  type: include_tasks\n  args:\n    file: sub.yml\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRoleFile(projectID, "self_role", "tasks", "sub.yml", "- name: self sub\n  type: include_tasks\n  args:\n    file: main.yml\n", true); err != nil {
		t.Fatal(err)
	}

	source := `plays:
  - hosts: all
    roles:
      - loop_a
      - self_role
    tasks:
      - name: first include
        type: include_tasks
        args:
          file: tasks/a.yml
      - name: second include
        type: include_tasks
        args:
          file: tasks/a.yml
`
	out := runProjectScan(t, client, projectID, source)
	requireNoScanIssuesCount := func() {
		if len(out.issues) != 3 {
			t.Fatalf("unexpected issue count %d: %+v", len(out.issues), out.issues)
		}
	}
	requireNoScanIssuesCount()
	findScanIssue(t, out, "roles/loop_b/tasks/main.yml:tasks[0]", "error", "Role cycle detected.")
	findScanIssue(t, out, "roles/self_role/tasks/sub.yml:tasks[0]", "error", "Include cycle detected.")
	findScanIssue(t, out, "tasks/b.yml:tasks[0]", "error", "Include cycle detected.")

	if len(out.visits) != 8 {
		t.Fatalf("unexpected visit count %d: %+v", len(out.visits), out.visits)
	}
	counts := make(map[string]int)
	for _, visit := range out.visits {
		counts[visit.task.Name]++
	}
	if counts["a task"] != 1 || counts["b task"] != 1 || counts["second include"] != 1 || counts["self main"] != 1 {
		t.Fatalf("unexpected deduplicated visits: %+v", counts)
	}
}

func TestScanProjectTasksLimits(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	projectID, err := client.CreateProject(&Project{Name: "Scan Limits", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("depth", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("tasks:\n")
		indent := "  "
		for i := 0; i < maxProjectScanDepth+8; i++ {
			b.WriteString(indent + "- name: level" + strconv.Itoa(i) + "\n")
			b.WriteString(indent + "  type: block\n")
			b.WriteString(indent + "  block:\n")
			indent += "  "
		}
		b.WriteString(indent + "- type: debug\n")
		out := runProjectScan(t, client, projectID, b.String())
		if len(out.visits) != maxProjectScanDepth+1 {
			t.Fatalf("unexpected depth visit count %d", len(out.visits))
		}
		if len(out.visits) == 0 || out.visits[0].location != "playbook.yml:tasks[0]" {
			t.Fatalf("unexpected first root task location: %+v", out.visits)
		}
		if len(out.issues) != 1 || out.issues[0].severity != "error" || out.issues[0].message != "Maximum scan depth exceeded." {
			t.Fatalf("unexpected depth issues: %+v", out.issues)
		}
	})

	t.Run("tasks", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("tasks:\n")
		for i := 0; i < maxProjectScanTasks+5; i++ {
			fmt.Fprintf(&b, "  - name: t%d\n    type: debug\n", i)
		}
		out := runProjectScan(t, client, projectID, b.String())
		if len(out.visits) != maxProjectScanTasks {
			t.Fatalf("unexpected task count %d", len(out.visits))
		}
		if len(out.issues) != 1 || out.issues[0].severity != "error" || out.issues[0].message != "Maximum scanned tasks exceeded." {
			t.Fatalf("unexpected task limit issues: %+v", out.issues)
		}
	})

	t.Run("files", func(t *testing.T) {
		roleDir := filepath.Join(client.Store().ProjectRolesDir(projectID), "tasks")
		var b strings.Builder
		b.WriteString("plays:\n  - hosts: all\n    tasks:\n")
		for i := 0; i < maxProjectScanFiles+4; i++ {
			name := fmt.Sprintf("f%03d.yml", i)
			writeRoleFixture(t, filepath.Join(roleDir, name), "[]\n")
			fmt.Fprintf(&b, "      - type: include_tasks\n        args:\n          file: tasks/%s\n", name)
		}
		out := runProjectScan(t, client, projectID, b.String())
		if len(out.issues) != 1 || out.issues[0].severity != "error" || out.issues[0].message != "Maximum scanned files exceeded." {
			t.Fatalf("unexpected file limit issues: %+v", out.issues)
		}
		if len(out.visits) != maxProjectScanFiles+1 {
			t.Fatalf("unexpected file limit visit count %d", len(out.visits))
		}
	})
}
