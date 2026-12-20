package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestDesktopLocalPluginsMatchesRegistry(t *testing.T) {
	app := NewApp()
	got := app.DesktopLocalPlugins()
	if len(got) == 0 {
		t.Fatal("expected non-empty local plugin list")
	}
	if !slices.IsSorted(got) {
		t.Fatalf("expected sorted plugin names, got %v", got)
	}
	snapshot := plugin.SnapshotRegistry()
	var want []string
	for name, p := range snapshot {
		if plugin.SupportsLocalMode(p) {
			want = append(want, name)
		}
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("DesktopLocalPlugins() = %v, want %v", got, want)
	}
}

func TestValidateDesktopDraftBuiltinCases(t *testing.T) {
	app := NewApp()

	rejected := []struct {
		name      string
		kind      string
		source    string
		wantParts []string
	}{
		{
			name: "http timeout 601",
			kind: "task",
			source: `
name: http call
type: http
args:
  url: https://example.com
  timeout: 601
`,
			wantParts: []string{"task.args (http)", "timeout"},
		},
		{
			name: "template delimiters numeric",
			kind: "task",
			source: `
name: render
type: template
args:
  src: app.conf.tpl
  dest: /etc/app.conf
  engine: gotmpl
  delimiters: [1, 2]
`,
			wantParts: []string{"task.args (template)", "delimiters"},
		},
		{
			name: "async shell with end_prompt",
			kind: "task",
			source: `
name: run async
type: shell
async: 30
poll: 0
args:
  command: echo hi
  end_prompt: "$"
`,
			wantParts: []string{"task", "end_prompt"},
		},
		{
			name: "transfer_file recursive download",
			kind: "task",
			source: `
name: fetch dir
type: transfer_file
args:
  local_path: ./out
  remote_path: /var/log
  direction: download
  recursive: true
`,
			wantParts: []string{"task.args (transfer_file)"},
		},
		{
			name: "set_fact only cacheable",
			kind: "task",
			source: `
name: fact
type: set_fact
args:
  cacheable: true
`,
			wantParts: []string{"task.args (set_fact)", "set_fact"},
		},
		{
			name:      "systemd equality requires two equals signs",
			kind:      "task",
			source:    "type: systemd\nargs: {daemon_reload: true}\nwhen: ansible_os_family='ReadHat'",
			wantParts: []string{"task.when", "line 1, column 18", "use == for equality"},
		},
		{
			name: "illegal when",
			kind: "tasks",
			source: `
- name: bad when
  type: debug
  when:
    invalid: true
  args:
    msg: hello
`,
			wantParts: []string{"tasks[0]", "when"},
		},
		{
			name: "explicit local transfer_file unsupported",
			kind: "playbook",
			source: `
plays:
  - name: local transfer
    connection: local
    tasks:
      - name: upload
        type: transfer_file
        args:
          local_path: ./a
          remote_path: /tmp/a
`,
			wantParts: []string{"plays[0].tasks[0].connection", "transfer_file", "connection: ssh"},
		},
		{
			name: "explicit local shell with become true",
			kind: "playbook",
			source: `
plays:
  - name: local become
    connection: local
    tasks:
      - name: run
        type: shell
        become: true
        args:
          command: id
`,
			wantParts: []string{"plays[0].tasks[0].become", "does not support become"},
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			err := app.ValidateDesktopDraft(tc.kind, tc.source)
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

	accepted := []struct {
		name   string
		kind   string
		source string
	}{
		{
			name: "valid template",
			kind: "task",
			source: `
name: render
type: template
args:
  src: "{{ template_src }}"
  dest: /etc/app.conf
  engine: gotmpl
  delimiters: ["[[", "]]"]
`,
		},
		{
			name: "valid transfer_file without explicit connection deferred",
			kind: "tasks",
			source: `
- name: upload
  type: transfer_file
  args:
    local_path: ./a
    remote_path: /tmp/a
`,
		},
		{
			name: "explicit ssh transfer_file with become inside local play",
			kind: "playbook",
			source: `
plays:
  - name: mixed
    connection: local
    tasks:
      - name: upload
        type: transfer_file
        connection: ssh
        become: true
        args:
          local_path: ./a
          remote_path: /tmp/a
`,
		},
	}

	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			if err := app.ValidateDesktopDraft(tc.kind, tc.source); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDesktopDraftNestedAndGlobalBoundaries(t *testing.T) {
	for _, tc := range []struct{ source, path string }{
		{"plays: [{tasks: [{type: wait_for, args: {port: 65536}}]}]", "plays[0].tasks[0].args"},
		{"tasks: [{type: shell, args: {command: echo, expect_pairs: [{prompt: '[', answer: ok}]}}]", "tasks[0].args"},
		{"{plays: [{tasks: []}], handlers: [{type: http, args: {timeout: 601}}]}", "handlers[0].args"},
		{"tasks: [{type: debug, compensate: [{type: set_fact, args: {cacheable: true}}]}]", "tasks[0].compensate[0].args"},
		{"tasks: [{type: debug, connection: local, delegate_to: remote}]", "tasks[0].delegate_to"},
	} {
		if err := new(App).ValidateDesktopDraft("playbook", tc.source); err == nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("%s: %v", tc.path, err)
		}
	}
}
