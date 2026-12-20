package sdk

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func TestPreviewPluginChangeAndPreflight(t *testing.T) {
	a, cleanup := setupTestSDK(t)
	defer cleanup()
	source := filepath.Join("..", "examples", "plugins", "service-status")
	first, err := a.InstallPlugin(source)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, file := range []string{"index.js", "manifest.yaml"} {
		data, err := os.ReadFile(filepath.Join(source, file))
		if err != nil {
			t.Fatal(err)
		}
		if file == "manifest.yaml" {
			next := strings.NewReplacer("version: 0.1.0", "version: 0.2.0", "- service.status", "- service.status\n  - facts.read", "maxLength: 256", "maxLength: 26").Replace(string(data))
			data = []byte(next)
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	next, err := a.InstallPlugin(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.CreateProject(&Project{Name: "check", Config: `servers: [{ip: 192.0.2.1}]
tasks:
- type: include_tasks
  args: {file: tasks/deploy.yml}
- type: fleetkite/service-status
  args: {unit: '{{ unit }}'}
`})
	if err != nil {
		t.Fatal(err)
	}
	const name = "fleetkite/service-status"
	const secret = "SECRET-SENTINEL-over-twenty-six-characters"
	if err := a.SaveProjectTaskFile(id, "tasks/deploy.yml", "- type: "+name+"\n  args: {unit: "+secret+"}\n", true); err != nil {
		t.Fatal(err)
	}
	check := func(want string, blocked bool) {
		t.Helper()
		report, err := a.PreflightProject(id)
		data, _ := json.Marshal(report)
		if err != nil || report.HasErrors() != blocked || !strings.Contains(string(data), want) || strings.Contains(string(data), secret) {
			t.Fatalf("preflight wanted %s, got %s, %v", want, data, err)
		}
	}
	check("missing project pin", true)
	if err := a.ChangeProjectPlugin(id, name, "", first.Info.SHA256); err != nil {
		t.Fatal(err)
	}
	check("approval missing", true)
	if err := a.ApprovePlugin(name, first.Info.SHA256, nil); err != nil {
		t.Fatal(err)
	}
	check("deferred", false)
	project, err := a.store.GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.pluginProjectDirectory(project), extension.LockName)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report, err := a.PreviewPluginChange(id, name, next.Info.SHA256)
	if err != nil || report.Checked != 2 || !report.HasErrors() || report.Approved || !slices.Equal(report.AddedPermissions, []string{"facts.read"}) {
		t.Fatalf("%+v %v", report, err)
	}
	data, _ := json.Marshal(report)
	if strings.Contains(string(data), secret) || !strings.Contains(string(data), "tasks/deploy.yml") || !strings.Contains(string(data), ".args.unit") || !strings.Contains(string(data), "deferred") {
		t.Fatalf("%s", data)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("preview changed pins")
	}
	if _, err := a.PreviewPluginChange(id, name, ""); err == nil {
		t.Fatal("empty candidate digest accepted")
	}
	check("deferred", false)
}

func TestPreflightProjectTargetsAndSources(t *testing.T) {
	a, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := a.CreateProject(&Project{Name: "offline", Config: `servers: [{ip: 192.0.2.1}]
plays:
- hosts: missing
  tasks:
  - type: template
    args: {src: not-found.j2, dest: /tmp/out}
  - type: file
    args: {path: /tmp/out, state: absent}
  - type: template
    args: {src: '{{ name }}', dest: /tmp/out}
  - type: http
    args: {url: https://example.invalid, timeout: 601}
`})
	if err != nil {
		t.Fatal(err)
	}
	report, err := a.PreflightProject(id)
	data, _ := json.Marshal(report)
	if err != nil || !report.HasErrors() {
		t.Fatalf("%v %s", err, data)
	}
	for _, msg := range []string{"No matching hosts", "Local source missing", "removal", "deferred", "Invalid task"} {
		if !strings.Contains(string(data), msg) {
			t.Fatalf("missing %s in %s", msg, data)
		}
	}
}

func TestRoleFileChangesCheckWholeBatch(t *testing.T) {
	a, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := a.CreateProject(&Project{Name: "roles"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveProjectRole(id, "common", true, &ProjectRoleFiles{TasksContent: "old", VarsContent: "current"}); err != nil {
		t.Fatal(err)
	}
	changes := []RoleFileChange{
		{Section: "tasks", Path: "main.yml", Base: "old", Content: "updated"},
		{Section: "vars", Path: "main.yml", Base: "stale", Content: "edited"},
		{Section: "templates", Path: "extra.j2", Missing: true, Content: "text"},
	}
	if err := a.SaveProjectRoleChanges(id, "common", changes); !errors.Is(err, ErrProjectEditConflict) {
		t.Fatalf("stale: %v", err)
	}
	if got, err := a.ReadProjectRoleFile(id, "common", "tasks", "main.yml"); err != nil || got != "old" {
		t.Fatalf("partial write: %q, %v", got, err)
	}
	changes[1].Base = "current"
	if err := a.SaveProjectRoleChanges(id, "common", changes); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveProjectRoleChanges(id, "common", changes[2:]); !errors.Is(err, ErrProjectEditConflict) {
		t.Fatal("overwrote a concurrently created file")
	}
	if err := a.SaveProjectRoleChanges(id, "common", []RoleFileChange{{Section: "tasks", Path: "../main.yml"}}); err == nil {
		t.Fatal("invalid path accepted")
	}
}

func TestPreflightPartialMatchIsWarning(t *testing.T) {
	a, done := setupTestSDK(t)
	defer done()
	id, err := a.CreateProject(&Project{Name: "partial", Config: `servers: [{ip: 192.0.2.1}]
plays:
- hosts: missing
  tasks: [{type: debug}]
- hosts: all
  tasks: [{type: set_fact, args: {state: absent, force: true}}]
`})
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.PreflightProject(id)
	if err != nil || r.HasErrors() || len(r.Issues) != 1 || r.Issues[0].Location != "plays[0].hosts" || r.Issues[0].Severity != "warning" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestPreflightUsesActualIncludeAndRoleDirectories(t *testing.T) {
	a, done := setupTestSDK(t)
	defer done()
	id, err := a.CreateProject(&Project{Name: "sources", Config: `servers: [{ip: 192.0.2.1}]
roles: [common]
tasks: [{type: include_tasks, args: {file: tasks/deploy.yml}}, {type: include_vars, args: {file: vars/env.yml}}]`})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveProjectRole(id, "common", true, &ProjectRoleFiles{TasksContent: "- type: template\n  args: {src: templates/main.j2, dest: /tmp/output}", TemplatesContent: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveProjectTaskFile(id, "tasks/deploy.yml", "- type: include_tasks\n  args: {file: part.yml}", true); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveProjectTaskFile(id, "tasks/part.yml", "- type: template\n  args: {src: local.j2, dest: /tmp/output}", true); err != nil {
		t.Fatal(err)
	}
	writeRoleFixture(t, filepath.Join(a.store.ProjectRolesDir(id), "vars", "env.yml"), "env: test")
	writeRoleFixture(t, filepath.Join(a.store.ProjectRolesDir(id), "tasks", "local.j2"), "source")
	report, err := a.PreflightProject(id)
	if err != nil || report.HasErrors() || report.Checked != 5 {
		t.Fatalf("%+v %v", report, err)
	}
	if err := a.DeleteProjectTaskFile(id, "tasks/part.yml"); err != nil {
		t.Fatal(err)
	}
	writeRoleFixture(t, filepath.Join(a.store.DataDir(), "tasks", "part.yml"), "- type: debug")
	report, err = a.PreflightProject(id)
	if err != nil || !report.HasErrors() {
		t.Fatalf("nested private include must not read same-named workspace file: %+v %v", report, err)
	}
}

func TestPreflightConditionLocations(t *testing.T) {
	a, cleanup := setupTestSDK(t)
	defer cleanup()
	id, err := a.CreateProject(&Project{Name: "conditions", Config: `servers: [{ip: 192.0.2.1}]
plays:
- hosts: all
  tasks:
  - type: systemd
    args: {daemon_reload: true}
    when: ansible_os_family='ReadHat'
  - type: include_tasks
    args: {file: tasks/probe.yml}
  - type: debug
    when: fleetkite_os_family == 'RedHat'
`})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveProjectTaskFile(id, "tasks/probe.yml", `- block:
  - type: debug
    when: [false, [true, "hidden == 'private-value' &&"]]
  until: "result.rc >"
`, true); err != nil {
		t.Fatal(err)
	}
	report, err := a.PreflightProject(id)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"playbook.yml:plays[0].tasks[0].when":          "column 18; use == for equality",
		"tasks/probe.yml:tasks[0].until":               "invalid CEL syntax",
		"tasks/probe.yml:tasks[0].block[0].when[1][1]": "invalid CEL syntax",
	}
	for _, issue := range report.Issues {
		expected, ok := want[issue.Location]
		if !ok || issue.Severity != "error" || !strings.Contains(issue.Message, expected) ||
			strings.Contains(issue.Message, "private-value") || strings.Contains(issue.Message, "ReadHat") {
			t.Errorf("unexpected preflight issue: %+v", issue)
		}
		delete(want, issue.Location)
	}
	if len(want) != 0 {
		t.Fatalf("missing conditions: %v, got %+v", want, report.Issues)
	}
}
