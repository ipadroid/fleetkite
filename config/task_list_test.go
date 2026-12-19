package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRejectMalformedTaskLists(t *testing.T) {
	for _, tc := range []struct{ doc, where string }{
		{"tasks: [{type: debug}, false]", "tasks[1]"},
		{"handlers: {}", "handlers"},
		{"roles: [good, 2]", "roles[1]"},
		{"plays: [{hosts: all}, bad]", "plays[1]"},
		{"plays: {hosts: all}", "plays"},
		{"plays: [{hosts: all, tasks: 'wrong'}]", "plays[0].tasks"},
		{"plays: [{hosts: all, handlers: [null]}]", "plays[0].handlers[0]"},
		{"plays: [{hosts: all, roles: bad}]", "plays[0].roles"},
		{"tasks: [{block: [{type: debug}], rescue: [null]}]", "tasks[0].rescue[0]"},
		{"tasks: [{block: [{always: 1}]}]", "tasks[0].block[0].always"},
		{"tasks: [{type: debug, compensate: {}}]", "tasks[0].compensate"},
		{"tasks: [{type: debug, tags: never}]", "tasks[0].tags"},
		{"tasks: [{type: debug, notify: [ok, 42]}]", "tasks[0].notify[1]"},
	} {
		t.Run(tc.where, func(t *testing.T) {
			if _, err := ParseInlineDocument(tc.doc); err == nil || !strings.Contains(err.Error(), tc.where) {
				t.Errorf("got %v, want %s", err, tc.where)
			}
		})
	}
	if tasks, err := ParseTaskList([]byte("- {type: debug}\n- invalid\n")); err == nil || tasks != nil {
		t.Fatalf("partial include: %v, %v", tasks, err)
	}
	if _, err := LoadConfigFromJSON(`{"tasks":[{"type":"debug"},null]}`); err == nil {
		t.Error("invalid JSON task accepted")
	}
}

func TestRoleAndIncludeConditions(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "roles", "demo", "tasks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"until: false", "failed_when: true", "changed_when: false", "until: 3", "changed_when: null", "failed_when: [false]"} {
		t.Run(field, func(t *testing.T) {
			list := "[{name: step, type: debug, " + field + "}]"
			if err := os.WriteFile(filepath.Join(dir, "main.yml"), []byte(list), 0600); err != nil {
				t.Fatal(err)
			}
			role, err := LoadConfigWithBase("roles: [demo]", base)
			if err != nil {
				t.Fatal(err)
			}
			inline, err := ParseInlineDocument("tasks: " + list)
			if err != nil {
				t.Fatal(err)
			}
			dynamic, err := ParseTaskList([]byte(list))
			if err != nil {
				t.Fatal(err)
			}
			for _, task := range []Task{role.Tasks[0], inline.Tasks[0], dynamic[0]} {
				key, want, _ := strings.Cut(field, ": ")
				err := task.ValidateExecutionControls()
				if want == "true" || want == "false" {
					if err != nil || task.Until+task.FailedWhen+task.ChangedWhen != want {
						t.Errorf("condition lost: %s %v", task.Name, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "step") {
					t.Errorf("got %v, want field and task", err)
				}
			}
		})
	}
}

func TestRoleMainFallbackAndErrors(t *testing.T) {
	base := t.TempDir()
	for _, kind := range []string{"tasks", "handlers", "vars"} {
		dir := filepath.Join(base, kind)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"main.yaml", "main.yml"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := readRoleMain(base, kind, kind == "tasks")
			if err != nil || string(got) != name {
				t.Fatalf("want %s, got %q, %v", name, got, err)
			}
		}
		if err := os.Remove(filepath.Join(dir, "main.yml")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "main.yml"), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := readRoleMain(base, kind, kind == "tasks"); err == nil {
			t.Fatalf("%s: read error ignored", kind)
		}
	}
}

func TestIncludedTaskStructure(t *testing.T) {
	for _, field := range []string{"when: [true, null]", "when: 1", "always: [{type: debug}]", "rescue: [{type: debug}]", "compensate: [{type: debug, run_once: true}]", "connection: bad", "args: invalid", "diff: 1", "delegate_to: 42", "loop_control: {indexed_items: 1}"} {
		key, _, _ := strings.Cut(field, ":")
		if key == "compensate" {
			key = "compensation steps"
		}
		if _, err := ParseIncludedTasks([]byte("[{type: debug, " + field + "}]")); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("field %s: %v", field, err)
		}
	}
}
