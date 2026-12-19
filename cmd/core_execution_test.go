package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/executor"
)

func TestVariableOverridesAndTaggedLocalExecution(t *testing.T) {
	dir := t.TempDir()
	input := `global: {default_user: deploy, default_port: 2222}
vars: {replicas: 1}
inventory:
  all: {hosts: [web]}
  web: {hosts: [localhost], vars: {tier: web}}
  zextra: {hosts: [localhost], vars: {tier: last-group}}
plays:
  - name: Publish
    hosts: web
    connection: local
    vars: {replicas: 2}
    tasks:
      - name: Tagged block
        tags: [rollout]
        block:
          - name: Publish fact
            type: set_fact
            args: {cacheable: true, result_marker: ready}
          - type: include_tasks
            args: {file: child.yml}
          - name: Excluded file change
            type: file
            tags: [skip]
            args: {path: should-not-exist, state: touch}
          - name: Never by default
            type: fail
            tags: [never, skip]
  - name: Verify
    hosts: web
    connection: local
    tasks:
      - name: Verify cached fact
        tags: [always]
        type: assert
        args: {that: ['hostvars.localhost.facts.result_marker == "ready"', 'result_marker == "ready"']}
`
	for _, folder := range []string{"host_vars", "group_vars"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"playbook.yml": input, "vars.yml": "replicas: 4\noptions: [0]\n",
		"group_vars/web.yaml":           "from_web: true\n",
		"host_vars/localhost.yml":       "from_target: true\n",
		"host_vars/some-other-host.yml": "leaked: true\n",
		"child.yml":                     "- type: assert\n  args:\n    that:\n      - 'replicas == 5 && options == [2, 3] && from_target && from_web && tier == \"last-group\"'\n      - '!has(hostvars.localhost.leaked)'\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	flags := []string{"--config", filepath.Join(dir, "playbook.yml"), "--format", "json",
		"--tags", "rollout", "--skip-tags", "skip", "-e", "replicas=3", "--var-file", filepath.Join(dir, "vars.yml"),
		"--extra-vars", `{"replicas":5,"options":[2,3]}`}
	code, output, errOut := callCLI(t.Context(), "", append([]string{"inspect"}, flags...)...)
	if code != 0 || errOut != "" || strings.Contains(output, "Excluded file change") ||
		!strings.Contains(output, "includes local execution") || !strings.Contains(output, "conflicting") ||
		!strings.Contains(output, `"port": 2222`) || !strings.Contains(output, `"user": "deploy"`) {
		t.Fatalf("inspect code %d\n%s\n%s", code, output, errOut)
	}
	code, output, errOut = callCLI(t.Context(), "", append([]string{"run"}, flags...)...)
	var summary executor.ExecutionSummaryJSON
	if err := json.Unmarshal([]byte(output), &summary); code != 0 || err != nil || summary.Status != "success" ||
		summary.Tasks.Changed != 1 || summary.Tasks.Failed != 0 {
		t.Fatalf("run code %d (%v)\n%s\n%s", code, err, output, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "should-not-exist")); !os.IsNotExist(err) {
		t.Fatalf("excluded file task modified the controller: %v", err)
	}
}

func TestCLIRequiresExplicitExecutionCommand(t *testing.T) {
	code, output, errOut := callCLI(t.Context(), "")
	if code != 0 || !strings.Contains(output, "Usage: fleetkite <command>") || errOut != "" {
		t.Fatalf("empty command should show help, got %d %q %q", code, output, errOut)
	}
	for _, args := range [][]string{
		{"-config", "-"},
		{"run", "--syntax-check"},
		{"run", "--json", "{}"},
		{"run", "--list-hosts"},
		{"run", "--list-tasks"},
	} {
		code, _, _ := callCLI(t.Context(), "", args...)
		if code != exitUsage {
			t.Errorf("obsolete command %v returned %d, want %d", args, code, exitUsage)
		}
	}
}

func TestCLIExecutionOutcomesMatchSharedBaseline(t *testing.T) {
	fixture, err := os.ReadFile("../testdata/execution-outcomes.json")
	if err != nil {
		t.Fatal(err)
	}
	var baseline struct {
		Playbook json.RawMessage
		Tasks    executor.TaskCounts
	}
	if err := json.Unmarshal(fixture, &baseline); err != nil {
		t.Fatal(err)
	}
	code, output, errOut := callCLI(t.Context(), string(baseline.Playbook), "run", "--config", "-", "--base-dir", t.TempDir(), "--format", "json")
	var report executor.ExecutionSummaryJSON
	if err := json.Unmarshal([]byte(output), &report); code != 1 || err != nil {
		t.Fatalf("expected a failed rollout report: %d, %v\n%s\n%s", code, err, output, errOut)
	}
	if report.Tasks != baseline.Tasks || report.TotalServers != 3 || report.SuccessServers != 1 || report.FailedServers != 1 || report.StoppedServers != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestDebugMetricsStayOutOfJSON(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	const play = `global: {sensitive: {keywords: [badge]}}
servers: [{ip: local, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    vars: {badge: sensitive-marker}
    tasks: [{type: debug, args: {msg: "{{ badge }}"}}]
`
	for _, level := range []string{"debug", "info"} {
		code, out, logs := callCLI(t.Context(), play, "run", "--config", "-", "--base-dir", t.TempDir(), "--level", level, "--format", "json")
		var summary executor.ExecutionSummaryJSON
		if code != 0 || json.Unmarshal([]byte(out), &summary) != nil || summary.Version != 2 || summary.Tasks.OK != 1 {
			t.Fatalf("unexpected report at %s, exit %d", level, code)
		}
		if strings.Contains(logs+out, "sensitive-marker") {
			t.Fatal("custom secret in output")
		}
		for _, marker := range []string{"RUN_METRICS attempts=1 retries=0", "CEL_CACHE scope=process", "PLUGIN_RUNTIME scope=process", "goja_as_policy=", "wasm_limit="} {
			if strings.Contains(logs, marker) != (level == "debug") || strings.Contains(out, marker) {
				t.Fatalf("wrong destination for %q at %s", marker, level)
			}
		}
	}
}
