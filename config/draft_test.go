package config

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type draftStubPlugin struct {
	name      string
	localMode bool
	validate  func(map[string]any) error
}

func (p draftStubPlugin) Name() string { return p.name }
func (p draftStubPlugin) Execute(context.Context, plugin.ServerConnection, map[string]any) (plugin.Result, error) {
	return plugin.Result{}, fmt.Errorf("draft validation must not execute plugins")
}
func (p draftStubPlugin) Validate(args map[string]any) error {
	if p.validate != nil {
		return p.validate(args)
	}
	return nil
}
func (p draftStubPlugin) SupportsLocalMode() bool { return p.localMode }

func registerDraftStubPlugins(t *testing.T) {
	t.Helper()
	plugin.Register(draftStubPlugin{name: "draft_local_ok", localMode: true})
	plugin.Register(draftStubPlugin{name: "draft_ssh_only", localMode: false})
	plugin.Register(draftStubPlugin{
		name:      "draft_secret_err",
		localMode: true,
		validate: func(args map[string]any) error {
			return fmt.Errorf("invalid token %v", args["password"])
		},
	})
}

func TestValidateDraftDocumentEmptyAndIncomplete(t *testing.T) {
	registerDraftStubPlugins(t)

	for _, kind := range []string{"playbook", "tasks", "task"} {
		for _, source := range []string{"", "   \n", "# comment only\n", "null\n"} {
			if err := ValidateDraftDocument(kind, source); err != nil {
				t.Errorf("ValidateDraftDocument(%q, %q) unexpected error: %v", kind, source, err)
			}
		}
	}

	// 空集合与缺少 hosts / servers / roles 文件的未完成项目均应允许通过。
	validCases := []struct {
		kind   string
		source string
	}{
		{"playbook", "{}\n"},
		{"playbook", "[]\n"},
		{"tasks", "[]\n"},
		{"playbook", `
plays:
  - name: incomplete
    roles:
      - nonexistent-role-dir
    tasks:
      - name: ok
        type: draft_local_ok
`},
		{"playbook", `
handlers:
  - name: reload
    type: draft_local_ok
`},
		{"playbook", `
plays:
  - name: external
    tasks:
      - name: ext
        type: acme/demo
        args:
          any_key: value
`},
	}
	for _, tc := range validCases {
		if err := ValidateDraftDocument(tc.kind, tc.source); err != nil {
			t.Errorf("expected valid %s draft, got error: %v", tc.kind, err)
		}
	}
}

func TestValidateDraftDocumentTraversalAndTypes(t *testing.T) {
	registerDraftStubPlugins(t)

	cases := []struct {
		name      string
		kind      string
		source    string
		wantParts []string
	}{
		{
			name:      "unsupported kind",
			kind:      "inventory",
			source:    "hosts: []",
			wantParts: []string{"unsupported draft kind"},
		},
		{
			name:      "task must be object",
			kind:      "task",
			source:    "- type: draft_local_ok\n",
			wantParts: []string{"task must be an object"},
		},
		{
			name:      "empty type in handlers",
			kind:      "playbook",
			source:    "plays:\n  - name: p\n    handlers:\n      - name: h\n        args: {}\n",
			wantParts: []string{"plays[0].handlers[0].type", "type is required"},
		},
		{
			name:      "empty type in rescue",
			kind:      "tasks",
			source:    "- name: b\n  block:\n    - type: draft_local_ok\n  rescue:\n    - name: r\n",
			wantParts: []string{"tasks[0].rescue[0].type", "type is required"},
		},
		{
			name:      "empty type in always",
			kind:      "tasks",
			source:    "- name: b\n  block:\n    - type: draft_local_ok\n  always:\n    - name: a\n",
			wantParts: []string{"tasks[0].always[0].type", "type is required"},
		},
		{
			name:      "empty type in compensate",
			kind:      "tasks",
			source:    "- name: c\n  type: draft_local_ok\n  compensate:\n    - name: undo\n",
			wantParts: []string{"tasks[0].compensate[0].type", "type is required"},
		},
		{
			name:      "wrong type for control field",
			kind:      "task",
			source:    "name: t\ntype: draft_local_ok\nno_log: \"yes\"\n",
			wantParts: []string{"task", "no_log"},
		},
		{
			name:      "external plugin rejects async",
			kind:      "task",
			source:    "name: ext\ntype: acme/demo\nasync: 30\n",
			wantParts: []string{"task", "async"},
		},
		{
			name:      "invalid connection value",
			kind:      "playbook",
			source:    "plays:\n  - name: p\n    connection: winrm\n",
			wantParts: []string{"plays[0].connection", "connection must be ssh or local"},
		},
		{
			name:      "invalid role name in include_role",
			kind:      "task",
			source:    "name: role\ntype: include_role\nargs:\n  name: ../escape\n",
			wantParts: []string{"task.args.name", "invalid role name"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDraftDocument(tc.kind, tc.source)
			if err == nil {
				t.Fatalf("expected error containing %v, got nil", tc.wantParts)
			}
			for _, part := range tc.wantParts {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q missing %q", err.Error(), part)
				}
			}
		})
	}
}

func TestValidateDraftDocumentConnectionAndBecomeInheritance(t *testing.T) {
	registerDraftStubPlugins(t)

	// 不应误拒的场景（显式 ssh、delegate_to、不确定继承延迟、child become: false）
	allowed := []struct {
		name   string
		kind   string
		source string
	}{
		{
			name:   "uncertain connection defers ssh-only plugin",
			kind:   "task",
			source: "type: draft_ssh_only\nbecome: true\n",
		},
		{
			name:   "play without connection defers ssh-only plugin",
			kind:   "playbook",
			source: "plays:\n  - name: p\n    tasks:\n      - type: draft_ssh_only\n",
		},
		{
			name:   "explicit ssh overrides local play",
			kind:   "playbook",
			source: "plays:\n  - name: p\n    connection: local\n    tasks:\n      - type: draft_ssh_only\n        connection: ssh\n        become: true\n",
		},
		{
			name:   "delegate_to uses ssh when task connection is empty",
			kind:   "playbook",
			source: "plays:\n  - name: p\n    connection: local\n    tasks:\n      - type: draft_ssh_only\n        delegate_to: web1\n",
		},
		{
			name:   "child become false overrides local block become true",
			kind:   "tasks",
			source: "- connection: local\n  become: true\n  block:\n    - type: draft_local_ok\n      become: false\n",
		},
		{
			name:   "compensate does not inherit parent task become",
			kind:   "tasks",
			source: "- connection: local\n  become: false\n  type: draft_local_ok\n  compensate:\n    - type: draft_local_ok\n",
		},
	}
	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateDraftDocument(tc.kind, tc.source); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}

	// 应拒绝的显式 local 冲突场景
	rejected := []struct {
		name      string
		kind      string
		source    string
		wantParts []string
	}{
		{
			name:      "explicit local rejects ssh-only plugin",
			kind:      "task",
			source:    "type: draft_ssh_only\nconnection: local\n",
			wantParts: []string{"task.connection", "requires connection: ssh"},
		},
		{
			name:      "play local inherited by task rejects ssh-only plugin",
			kind:      "playbook",
			source:    "plays:\n  - name: p\n    connection: local\n    tasks:\n      - type: draft_ssh_only\n",
			wantParts: []string{"plays[0].tasks[0].connection", "requires connection: ssh"},
		},
		{
			name:      "explicit local with become true",
			kind:      "task",
			source:    "type: draft_local_ok\nconnection: local\nbecome: true\n",
			wantParts: []string{"task.become", "does not support become"},
		},
		{
			name:      "global become true with explicit local task",
			kind:      "playbook",
			source:    "global:\n  become: true\nplays:\n  - name: p\n    tasks:\n      - type: draft_local_ok\n        connection: local\n",
			wantParts: []string{"plays[0].tasks[0].become", "does not support become"},
		},
		{
			name:      "local block become true inherited by child",
			kind:      "tasks",
			source:    "- connection: local\n  become: true\n  block:\n    - type: draft_local_ok\n",
			wantParts: []string{"tasks[0].block[0].become", "does not support become"},
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDraftDocument(tc.kind, tc.source)
			if err == nil {
				t.Fatalf("expected error containing %v, got nil", tc.wantParts)
			}
			for _, part := range tc.wantParts {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q missing %q", err.Error(), part)
				}
			}
		})
	}
}

func TestValidateDraftDocumentRedactsSecrets(t *testing.T) {
	registerDraftStubPlugins(t)

	secret := "super-secret-value-98765"
	err := ValidateDraftDocument("task", fmt.Sprintf(`
name: leak-check
type: draft_secret_err
become_password: %s
args:
  password: %s
`, secret, secret))
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error echoed secret: %s", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in error: %s", err.Error())
	}
}

func TestDraftConditionSyntax(t *testing.T) {
	registerDraftStubPlugins(t)
	for _, tc := range []struct{ kind, source, field string }{
		{"task", "type: draft_local_ok\nwhen: ansible_os_family='ReadHat'", "task.when"},
		{"tasks", "- type: example/remote\n  when: [false, [true, 'unknown &&']]", "tasks[0].when[1][1]"},
		{"playbook", "plays: [{handlers: [{type: draft_local_ok, failed_when: 'result.rc >'}]}]", "plays[0].handlers[0].failed_when"},
		{"task", "block: [{type: draft_local_ok}]\nrescue: [{type: draft_local_ok, changed_when: 'x == )'}]", "task.rescue[0].changed_when"},
		{"tasks", "- type: draft_local_ok\n  compensate: [{type: draft_local_ok, until: 'result.status =='}]", "tasks[0].compensate[0].until"},
		{"task", "when: x = 'personal-token'\nblock: [{type: draft_local_ok}]", "task.when"},
	} {
		err := ValidateDraftDocument(tc.kind, tc.source)
		if err == nil || !strings.Contains(err.Error(), tc.field+": invalid CEL syntax at line ") ||
			strings.Contains(err.Error(), "personal-token") || strings.Contains(err.Error(), "ReadHat") {
			t.Errorf("want sanitized syntax diagnostic at %s, got %v", tc.field, err)
		}
	}
	if err := ValidateDraftDocument("task", `type: draft_local_ok
when:
- false
- [true, "unknown == 'value'"]
- "fleetkite_os_family == 'RedHat'"
- "result.stdout contains 'done'"
- "'web' in group_names"
changed_when: result.rc == 0
failed_when: false
until: probe.ready
`); err != nil {
		t.Fatal(err)
	}
}
