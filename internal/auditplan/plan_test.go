package auditplan

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var errorPositionPattern = regexp.MustCompile(`line [0-9]+, column [0-9]+`)

const minimalPlan = "plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n      - name: health\n        type: audit_check\n        args:\n          check: system_health\n        audit:\n          id: health\n"

func mustParse(t *testing.T, source string) Plan {
	t.Helper()
	plan, err := Parse(source)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	return plan
}

func mustReject(t *testing.T, source string) error {
	t.Helper()
	plan, err := Parse(source)
	if err == nil {
		t.Fatal("Parse succeeded, want an error")
	}
	if !reflect.DeepEqual(plan, Plan{}) {
		t.Fatalf("Parse returned a non-zero plan on error: %#v", plan)
	}
	if !errorPositionPattern.MatchString(err.Error()) {
		t.Fatalf("error lacks line/column position: %v", err)
	}
	return err
}

func taskPlan(taskLines string) string {
	return "plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n" + taskLines
}

func taskWithType(taskType string) string {
	return taskPlan("      - name: health\n        type: " + taskType + "\n        args: {check: system_health}\n        audit: {id: health}\n")
}

func externalTaskPlan(auditInline string) string {
	return taskPlan("      - name: service\n        type: fleetkite/service-status\n        args: {unit: nginx.service}\n        audit: " + auditInline + "\n")
}

func planWithTask(taskLines string) string {
	return taskPlan(taskLines)
}

func playWith(extra string) string {
	return "plays:\n  - hosts: all\n    gather_facts: false\n" + extra + "    tasks:\n      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"
}

func TestParseDesignExample(t *testing.T) {
	source := `plays:
  - name: Web 服务体检
    hosts: all
    gather_facts: false
    tasks:
      - name: 系统资源
        type: audit_check
        args:
          check: system_health
          disk_medium_percent: 80
          disk_high_percent: 90
        audit:
          id: host_health
      - name: Nginx 服务
        type: fleetkite/service-status
        args:
          unit: nginx.service
        audit:
          id: nginx_running
          pass_when: "result.exists && result.activeState == 'active'"
          severity: medium
          recommendation: 核对该主机是否应运行 Nginx，并查看服务日志。
`
	want := Plan{
		Name: "Web 服务体检",
		Tasks: []Task{
			{
				Name: "系统资源",
				Type: "audit_check",
				Args: map[string]any{
					"check":               "system_health",
					"disk_medium_percent": 80,
					"disk_high_percent":   90,
				},
				Builtin: BuiltinOptions{Check: "system_health", Health: HealthOptions{80, 90, 85, 95}},
				Audit:   Metadata{ID: "host_health", Enabled: true},
			},
			{
				Name: "Nginx 服务",
				Type: "fleetkite/service-status",
				Args: map[string]any{"unit": "nginx.service"},
				Audit: Metadata{
					ID:             "nginx_running",
					Enabled:        true,
					PassWhen:       "result.exists && result.activeState == 'active'",
					Severity:       "medium",
					Recommendation: "核对该主机是否应运行 Nginx，并查看服务日志。",
				},
			},
		},
	}
	got := mustParse(t, source)
	for i := range got.Tasks {
		task := &got.Tasks[i]
		if (task.When != "") != (task.RunIf != nil) || (task.Audit.PassWhen != "") != (task.PassIf != nil) {
			t.Fatal("missing or unexpected compiled condition")
		}
		task.RunIf, task.PassIf = nil, nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestParseDefaultsOptionalFieldsAndArgs(t *testing.T) {
	source := `---
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - name: nested args
        type: a1/sample
        when: "host.name == 'prod'"
        args:
          check: system_health
          nested:
            flag: true
            count: 3
            ratio: 1.5
            items: [a, 2, false, {k: v}]
            empty: {}
        audit:
          id: host_health
          pass_when: "result.ok"
          severity: medium
          enabled: false
      - name: external high
        type: a1/service-check
        args: {}
        audit:
          id: ext_1
          pass_when: "result.ok"
          severity: high
      - name: external low
        type: fleetkite/service-status
        args:
          unit: nginx.service
        audit:
          id: ext_2
          enabled: false
          pass_when: "result.exists && result.activeState == 'active'"
          severity: low
          recommendation: check service logs
`
	want := Plan{
		Tasks: []Task{
			{
				Name: "nested args",
				Type: "a1/sample",
				When: "host.name == 'prod'",
				Args: map[string]any{
					"check": "system_health",
					"nested": map[string]any{
						"flag":  true,
						"count": 3,
						"ratio": 1.5,
						"items": []any{"a", 2, false, map[string]any{"k": "v"}},
						"empty": map[string]any{},
					},
				},
				Audit: Metadata{ID: "host_health", Enabled: false, PassWhen: "result.ok", Severity: "medium"},
			},
			{
				Name:  "external high",
				Type:  "a1/service-check",
				Args:  map[string]any{},
				Audit: Metadata{ID: "ext_1", Enabled: true, PassWhen: "result.ok", Severity: "high"},
			},
			{
				Name: "external low",
				Type: "fleetkite/service-status",
				Args: map[string]any{"unit": "nginx.service"},
				Audit: Metadata{
					ID:             "ext_2",
					Enabled:        false,
					PassWhen:       "result.exists && result.activeState == 'active'",
					Severity:       "low",
					Recommendation: "check service logs",
				},
			},
		},
	}
	got := mustParse(t, source)
	for i := range got.Tasks {
		task := &got.Tasks[i]
		if (task.When != "") != (task.RunIf != nil) || (task.Audit.PassWhen != "") != (task.PassIf != nil) {
			t.Fatal("missing or unexpected compiled condition")
		}
		task.RunIf, task.PassIf = nil, nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestParseValidSeveritiesAndConditions(t *testing.T) {
	for _, severity := range []string{"high", "medium", "low"} {
		t.Run(severity, func(t *testing.T) {
			source := externalTaskPlan(fmt.Sprintf("{id: svc, pass_when: \"result.ok\", severity: %s}", severity))
			plan := mustParse(t, source)
			if len(plan.Tasks) != 1 || plan.Tasks[0].Audit.Severity != severity {
				t.Fatalf("severity not preserved: %#v", plan.Tasks)
			}
		})
	}
	conditions := []string{
		"true",
		"host.name == 'prod'",
		"host.user == 'ops' &&\nhost.port >= 22",
	}
	for i, condition := range conditions {
		t.Run(fmt.Sprintf("when-%d", i), func(t *testing.T) {
			source := taskPlan("      - name: health\n        type: audit_check\n        when: " + fmt.Sprintf("%q", condition) + "\n        args: {check: system_health}\n        audit: {id: health}\n")
			plan := mustParse(t, source)
			if plan.Tasks[0].When != condition {
				t.Fatalf("when = %q, want %q", plan.Tasks[0].When, condition)
			}
		})
	}
	passWhen := "result.exists && result.activeState == 'active' && result.unit == 'nginx.service'"
	plan := mustParse(t, externalTaskPlan(fmt.Sprintf("{id: svc, pass_when: %q, severity: medium}", passWhen)))
	if plan.Tasks[0].Audit.PassWhen != passWhen {
		t.Fatalf("pass_when = %q", plan.Tasks[0].Audit.PassWhen)
	}
}

func buildTasksPlan(count int) string {
	var b strings.Builder
	b.WriteString("plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "      - name: task %d\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: check_%d}\n", i, i)
	}
	return b.String()
}

func TestParseTaskLimit(t *testing.T) {
	plan := mustParse(t, buildTasksPlan(maxTasks))
	if len(plan.Tasks) != maxTasks {
		t.Fatalf("got %d tasks, want %d", len(plan.Tasks), maxTasks)
	}
	err := mustReject(t, buildTasksPlan(maxTasks+1))
	if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseSizeLimit(t *testing.T) {
	padding := maxSourceBytes - len(minimalPlan) - 2
	if padding <= 0 {
		t.Fatal("test plan too large")
	}
	source := minimalPlan + "\n#" + strings.Repeat("x", padding)
	if len(source) != maxSourceBytes {
		t.Fatalf("source size = %d, want %d", len(source), maxSourceBytes)
	}
	mustParse(t, source)

	err := mustReject(t, source+"x")
	if !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseErrorPosition(t *testing.T) {
	source := "plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n      - name: bad\n        type: shell\n        args: {}\n        audit: {id: bad}\n"
	err := mustReject(t, source)
	if !strings.Contains(err.Error(), "line 6, column 15:") {
		t.Fatalf("error position = %v, want line 6, column 15", err)
	}
}

func TestParseRejectsInvalidDocuments(t *testing.T) {
	const minimalTask = "[{name: a, type: audit_check, args: {check: system_health}, audit: {id: a}}]"
	cases := map[string]string{
		"empty":                    "",
		"whitespace only":          "  \n\t\n",
		"comments only":            "# nothing\n",
		"root sequence":            "- plays\n",
		"root scalar":              "plays\n",
		"root null":                "null\n",
		"root int":                 "42\n",
		"missing plays":            "hosts: all\n",
		"unknown root field":       "vars: {}\nplays: []\n",
		"duplicate root key":       "plays: []\nplays: []\n",
		"plays mapping":            "plays: {}\n",
		"plays string":             "plays: none\n",
		"plays null":               "plays: null\n",
		"plays empty":              "plays: []\n",
		"play scalar":              "plays:\n  - nope\n",
		"play sequence":            "plays:\n  - []\n",
		"multiple plays":           "plays:\n  - hosts: all\n    gather_facts: false\n    tasks: [{name: a, type: audit_check, args: {check: system_health}, audit: {id: a}}]\n  - hosts: all\n    gather_facts: false\n    tasks: [{name: b, type: audit_check, args: {check: system_health}, audit: {id: b}}]\n",
		"multiple documents":       minimalPlan + "\n---\n" + minimalPlan,
		"second document invalid":  minimalPlan + "\n---\n[unclosed\n",
		"missing hosts":            "plays:\n  - gather_facts: false\n    tasks: " + minimalTask + "\n",
		"hosts list":               "plays:\n  - hosts: [all]\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"hosts bool":               "plays:\n  - hosts: true\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"hosts wrong value":        "plays:\n  - hosts: web\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"hosts wrong case":         "plays:\n  - hosts: All\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"hosts template":           "plays:\n  - hosts: \"{{ hosts }}\"\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"missing gather_facts":     "plays:\n  - hosts: all\n    tasks: " + minimalTask + "\n",
		"gather_facts true":        "plays:\n  - hosts: all\n    gather_facts: true\n    tasks: " + minimalTask + "\n",
		"gather_facts string":      "plays:\n  - hosts: all\n    gather_facts: \"false\"\n    tasks: " + minimalTask + "\n",
		"gather_facts int":         "plays:\n  - hosts: all\n    gather_facts: 0\n    tasks: " + minimalTask + "\n",
		"missing tasks":            "plays:\n  - hosts: all\n    gather_facts: false\n",
		"tasks empty":              "plays:\n  - hosts: all\n    gather_facts: false\n    tasks: []\n",
		"tasks mapping":            "plays:\n  - hosts: all\n    gather_facts: false\n    tasks: {}\n",
		"tasks null":               "plays:\n  - hosts: all\n    gather_facts: false\n    tasks: null\n",
		"task scalar":              planWithTask("      - nope\n"),
		"task sequence":            planWithTask("      - []\n"),
		"play unknown become":      playWith("    become: true\n"),
		"play unknown roles":       playWith("    roles: [common]\n"),
		"play unknown vars":        playWith("    vars: {a: b}\n"),
		"play unknown handlers":    playWith("    handlers: []\n"),
		"play unknown strategy":    playWith("    strategy: free\n"),
		"play unknown serial":      playWith("    serial: 1\n"),
		"play unknown tags":        playWith("    tags: [audit]\n"),
		"play unknown collections": playWith("    collections: []\n"),
		"play name int":            "plays:\n  - name: 1\n    hosts: all\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"play name blank":          "plays:\n  - name: \"\"\n    hosts: all\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"play name spaces":         "plays:\n  - name: \"  \"\n    hosts: all\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"play name template":       "plays:\n  - name: \"{{ play }}\"\n    hosts: all\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"play name list":           "plays:\n  - name: [a]\n    hosts: all\n    gather_facts: false\n    tasks: " + minimalTask + "\n",
		"play duplicate hosts":     playWith("    hosts: all\n"),
		"play merge key":           "plays:\n  - <<: {hosts: all, gather_facts: false}\n    tasks:\n      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n",
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			mustReject(t, source)
		})
	}
}

func TestParseRejectsInvalidTasks(t *testing.T) {
	baseTask := "      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"
	unknownFields := []string{
		"become: true", "become_user: root", "become_method: sudo", "sudo: true",
		"delegate_to: localhost", "delegate_facts: true", "loop: [a]", "with_items: [a]",
		"register: out", "changed_when: false", "failed_when: false", "ignore_errors: true",
		"async: 10", "poll: 1", "retries: 3", "until: true", "block: []", "rescue: []",
		"always: []", "vars: {}", "environment: {}", "tags: []", "notify: []", "no_log: true",
		"throttle: 1", "connection: local", "remote_user: root", "run_once: true",
		"any_errors_fatal: true", "check_mode: true", "module_defaults: {}",
	}
	for _, field := range unknownFields {
		t.Run("unknown-"+strings.Fields(field)[0], func(t *testing.T) {
			mustReject(t, planWithTask(baseTask+"        "+field+"\n"))
		})
	}

	missing := map[string]string{
		"name":  taskPlan("      - type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"type":  taskPlan("      - name: health\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"args":  taskPlan("      - name: health\n        type: audit_check\n        audit: {id: health}\n"),
		"audit": taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n"),
	}
	for field, source := range missing {
		t.Run("missing-"+field, func(t *testing.T) {
			mustReject(t, source)
		})
	}

	invalidNames := []string{"1", "true", "null", "\"\"", "\"   \"", "\"{{ name }}\"", "[a]", "\"prefix {{ x }}\""}
	for _, value := range invalidNames {
		t.Run("name-"+value, func(t *testing.T) {
			source := taskPlan("      - name: " + value + "\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n")
			mustReject(t, source)
		})
	}

	invalidTypes := []string{
		"shell", "command", "file", "copy", "template", "service", "systemd", "user", "cron",
		"apt", "yum", "package", "docker", "podman", "include_tasks", "include_role",
		"import_tasks", "setup", "assert", "set_fact", "debug", "wait_for", "host_facts",
		"local_command", "\"audit_check \"", "auditcheck", "Audit_Check", "fleetkite",
		"fleetkite/", "/service-status", "fleetkite/service-status/extra",
		"Fleetkite/service-status", "fleetkite/Service-Status", "fleetkite/service_status",
		"fleetkite/-bad", "fleetkite/bad-", "fleetkite/../x", "-bad/service",
		"\" fleetkite/service-status\"", "\"fleetkite/service-status \"", "\"\"",
		"\"{{ type }}\"", strings.Repeat("a", 64) + "/service-status",
	}
	for _, value := range invalidTypes {
		t.Run("type-"+value, func(t *testing.T) {
			mustReject(t, taskWithType(value))
		})
	}

	invalidArgs := map[string]string{
		"args list":     taskPlan("      - name: health\n        type: audit_check\n        args: []\n        audit: {id: health}\n"),
		"args string":   taskPlan("      - name: health\n        type: audit_check\n        args: nope\n        audit: {id: health}\n"),
		"args bool":     taskPlan("      - name: health\n        type: audit_check\n        args: true\n        audit: {id: health}\n"),
		"empty args":    taskPlan("      - name: health\n        type: audit_check\n        args: {}\n        audit: {id: health}\n"),
		"missing check": taskPlan("      - name: health\n        type: audit_check\n        args: {disk_high_percent: 90}\n        audit: {id: health}\n"),
	}
	for name, source := range invalidArgs {
		t.Run(name, func(t *testing.T) {
			mustReject(t, source)
		})
	}
	for _, check := range []string{"other", "privileged_accounts_unknown", "1", "true", "[system_health]", "{a: b}", "null", "\"\"", "\"{{ check }}\""} {
		t.Run("check-"+check, func(t *testing.T) {
			source := taskPlan("      - name: health\n        type: audit_check\n        args: {check: " + check + "}\n        audit: {id: health}\n")
			mustReject(t, source)
		})
	}

	invalidAudit := map[string]string{
		"audit list":         taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: []\n"),
		"audit string":       taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: health\n"),
		"audit unknown":      taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, remediation: fix}\n"),
		"audit missing id":   taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {enabled: true}\n"),
		"audit null id":      taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: null}\n"),
		"id int":             taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: 1}\n"),
		"id bool":            taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: true}\n"),
		"id list":            taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: [a]}\n"),
		"id blank":           taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"\"}\n"),
		"id spaces":          taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"  \"}\n"),
		"id space inside":    taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"bad id\"}\n"),
		"id slash":           taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"bad/id\"}\n"),
		"id leading dash":    taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"-bad\"}\n"),
		"id punctuation":     taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"bad!\"}\n"),
		"id template":        taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"{{ id }}\"}\n"),
		"id too long":        taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"" + strings.Repeat("a", 129) + "\"}\n"),
		"enabled string":     taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: \"false\"}\n"),
		"enabled int":        taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: 0}\n"),
		"enabled list":       taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: [false]}\n"),
		"enabled null":       taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: null}\n"),
		"builtin pass_when":  taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, pass_when: \"result.ok\"}\n"),
		"builtin blank pass": taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, pass_when: \"\"}\n"),
		"builtin severity":   taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, severity: medium}\n"),
		"builtin recommend":  taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, recommendation: fix}\n"),
		"duplicate id":       taskPlan(baseTask + "      - name: second\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"duplicate disabled": taskPlan(baseTask + "      - name: second\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: false}\n"),
		"external dup id":    taskPlan(baseTask + "      - name: service\n        type: fleetkite/service-status\n        args: {unit: nginx.service}\n        audit: {id: health, pass_when: \"result.ok\", severity: high}\n"),
		"both disabled dup":  taskPlan("      - name: first\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: false}\n      - name: second\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, enabled: false}\n"),
	}
	for name, source := range invalidAudit {
		t.Run(name, func(t *testing.T) {
			mustReject(t, source)
		})
	}

	invalidExternal := map[string]string{
		"missing pass_when":   externalTaskPlan("{id: svc, severity: high}"),
		"missing severity":    externalTaskPlan("{id: svc, pass_when: \"result.ok\"}"),
		"missing both":        externalTaskPlan("{id: svc}"),
		"blank pass_when":     externalTaskPlan("{id: svc, pass_when: \"\", severity: high}"),
		"spaces pass_when":    externalTaskPlan("{id: svc, pass_when: \"   \", severity: high}"),
		"tab pass_when":       externalTaskPlan("{id: svc, pass_when: \"\\t\\n\", severity: high}"),
		"pass_when int":       externalTaskPlan("{id: svc, pass_when: 1, severity: high}"),
		"pass_when bool":      externalTaskPlan("{id: svc, pass_when: true, severity: high}"),
		"pass_when list":      externalTaskPlan("{id: svc, pass_when: [true], severity: high}"),
		"pass_when null":      externalTaskPlan("{id: svc, pass_when: null, severity: high}"),
		"severity upper":      externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: HIGH}"),
		"severity critical":   externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: critical}"),
		"severity info":       externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: info}"),
		"severity blank":      externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: \"\"}"),
		"severity trailing":   externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: \"high \"}"),
		"severity int":        externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: 1}"),
		"severity bool":       externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: true}"),
		"severity list":       externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: [high]}"),
		"recommendation int":  externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: 1}"),
		"recommendation bool": externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: true}"),
		"recommendation list": externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: [x]}"),
		"recommendation null": externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: null}"),
		"recommendation tpl":  externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: \"fix {{ path }}\"}"),
	}
	for name, source := range invalidExternal {
		t.Run(name, func(t *testing.T) {
			mustReject(t, source)
		})
	}

	invalidWhen := map[string]string{
		"when bool":      taskPlan("      - name: health\n        type: audit_check\n        when: true\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"when int":       taskPlan("      - name: health\n        type: audit_check\n        when: 1\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"when list":      taskPlan("      - name: health\n        type: audit_check\n        when: [true]\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"when blank":     taskPlan("      - name: health\n        type: audit_check\n        when: \"\"\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"when spaces":    taskPlan("      - name: health\n        type: audit_check\n        when: \"   \"\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"when single eq": taskPlan("      - name: health\n        type: audit_check\n        when: \"a = 1\"\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"when bad rhs":   taskPlan("      - name: health\n        type: audit_check\n        when: \"result.exists &&\"\n        args: {check: system_health}\n        audit: {id: health}\n"),
	}
	for name, source := range invalidWhen {
		t.Run(name, func(t *testing.T) {
			mustReject(t, source)
		})
	}
}

func TestParseRejectsUnsafeYAML(t *testing.T) {
	cases := map[string]string{
		"anchor on args":     "plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n      - name: service\n        type: fleetkite/service-status\n        args: &shared {unit: nginx.service}\n        audit: {id: svc, pass_when: \"result.ok\", severity: high}\n",
		"alias on args":      "plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n      - name: service\n        type: fleetkite/service-status\n        args: &shared {unit: nginx.service}\n        audit: {id: svc, pass_when: \"result.ok\", severity: high}\n      - name: again\n        type: fleetkite/service-status\n        args: *shared\n        audit: {id: svc2, pass_when: \"result.ok\", severity: high}\n",
		"merge map":          "plays:\n  - <<: {hosts: all, gather_facts: false}\n    tasks:\n      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n",
		"merge anchor":       "base: &base\n  hosts: all\nplays:\n  - <<: *base\n    gather_facts: false\n    tasks:\n      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n",
		"duplicate play":     playWith("    hosts: all\n"),
		"duplicate task":     planWithTask("      - name: health\n        name: again\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"duplicate audit":    taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health, id: again}\n"),
		"duplicate args":     taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, check: system_health}\n        audit: {id: health}\n"),
		"duplicate root":     "plays: []\nplays: []\n",
		"custom tag":         taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: !custom x}\n        audit: {id: health}\n"),
		"binary tag":         taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: !!binary SGVsbG8=}\n        audit: {id: health}\n"),
		"timestamp tag":      taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: 2024-01-01}\n        audit: {id: health}\n"),
		"null value":         taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: null}\n        audit: {id: health}\n"),
		"tilde null":         taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: ~}\n        audit: {id: health}\n"),
		"non-string key":     taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, 1: x}\n        audit: {id: health}\n"),
		"bool key":           taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, true: x}\n        audit: {id: health}\n"),
		"nan float":          taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: .nan}\n        audit: {id: health}\n"),
		"inf float":          taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: .inf}\n        audit: {id: health}\n"),
		"deep nesting":       taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, value: " + strings.Repeat("[", 40) + "1" + strings.Repeat("]", 40) + "}\n        audit: {id: health}\n"),
		"template plays":     "plays:\n  - name: \"{{ play }}\"\n    hosts: all\n    gather_facts: false\n    tasks: [{name: a, type: audit_check, args: {check: system_health}, audit: {id: a}}]\n",
		"template task":      taskPlan("      - name: \"prefix {{ task }}\"\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"template type":      taskWithType("\"{{ type }}\""),
		"template id":        taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"{{ id }}\"}\n"),
		"template args":      taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, list: [ok, \"{{ item }}\"], nested: {k: \"{% if x %}\"}}\n        audit: {id: health}\n"),
		"template arg key":   taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health, \"{{ key }}\": value}\n        audit: {id: health}\n"),
		"template recommend": externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: \"fix {{ path }}\"}"),
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			err := mustReject(t, source)
			if name == "deep nesting" && !strings.Contains(err.Error(), "nesting") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestParseErrorsDoNotLeakValues(t *testing.T) {
	const sentinel = "SENTINEL_VALUE_9f"
	cases := map[string]string{
		"task name template": taskPlan("      - name: \"" + sentinel + " {{ x }}\"\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"task type":          taskWithType(sentinel),
		"args check":         taskPlan("      - name: health\n        type: audit_check\n        args: {check: " + sentinel + "}\n        audit: {id: health}\n"),
		"severity":           externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: " + sentinel + "}"),
		"audit id":           taskPlan("      - name: health\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: \"" + sentinel + "!\"}\n"),
		"unknown field":      planWithTask("      - name: health\n        " + sentinel + ": true\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"recommendation":     externalTaskPlan("{id: svc, pass_when: \"result.ok\", severity: high, recommendation: \"" + sentinel + " {{ x }}\"}"),
		"hosts":              "plays:\n  - hosts: " + sentinel + "\n    gather_facts: false\n    tasks: [{name: a, type: audit_check, args: {check: system_health}, audit: {id: a}}]\n",
		"gather_facts":       "plays:\n  - hosts: all\n    gather_facts: " + sentinel + "\n    tasks: [{name: a, type: audit_check, args: {check: system_health}, audit: {id: a}}]\n",
		"when":               taskPlan("      - name: health\n        type: audit_check\n        when: \"" + sentinel + " =\"\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"duplicate key":      planWithTask("      - name: health\n        name: " + sentinel + "\n        type: audit_check\n        args: {check: system_health}\n        audit: {id: health}\n"),
		"anchor":             "plays:\n  - hosts: all\n    gather_facts: false\n    tasks:\n      - name: health\n        type: fleetkite/service-status\n        args: &" + sentinel + " {unit: nginx.service}\n        audit: {id: svc, pass_when: \"result.ok\", severity: high}\n",
		"yaml syntax":        "plays:\n  - [" + sentinel + "\n",
		"second document":    minimalPlan + "\n---\n" + sentinel + ": true\n",
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			err := mustReject(t, source)
			if strings.Contains(err.Error(), sentinel) {
				t.Fatalf("error leaked input value: %v", err)
			}
		})
	}

	t.Run("permission sentinel", func(t *testing.T) {
		const permission = "SENTINEL_PERM_9f"
		err := ValidatePermissions([]string{"facts.read", permission})
		if err == nil {
			t.Fatal("ValidatePermissions succeeded, want error")
		}
		if strings.Contains(err.Error(), permission) {
			t.Fatalf("error leaked permission: %v", err)
		}
	})
}

func TestValidatePermissions(t *testing.T) {
	allowed := [][]string{
		nil,
		{},
		{"facts.read"},
		{"service.status"},
		{"facts.read", "service.status"},
		{"service.status", "facts.read"},
	}
	for _, permissions := range allowed {
		if err := ValidatePermissions(permissions); err != nil {
			t.Errorf("ValidatePermissions(%v) returned error: %v", permissions, err)
		}
	}

	rejected := [][]string{
		{""},
		{"text.ensure"},
		{"fs.manage"},
		{"net.probe"},
		{"http.request"},
		{"facts.read "},
		{" facts.read"},
		{"FACTS.READ"},
		{"service.status", "text.ensure"},
		{"facts.read", "facts.read"},
		{"service.status", "service.status"},
		{"facts.read", "service.status", "service.status"},
	}
	for _, permissions := range rejected {
		err := ValidatePermissions(permissions)
		if err == nil {
			t.Errorf("ValidatePermissions(%v) succeeded, want error", permissions)
			continue
		}
		if !strings.Contains(err.Error(), "index") {
			t.Errorf("ValidatePermissions(%v) error lacks index: %v", permissions, err)
		}
	}
}
