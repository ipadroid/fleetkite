package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestDynamicIncludeCycles(t *testing.T) {
	base := t.TempDir()
	tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 1, nil)
	ctx := context.Background()
	server := config.Server{Connection: "local"}

	for _, tc := range []struct {
		name string
		task config.Task
	}{
		{"task file through symlink", config.Task{Type: "include_tasks", Args: map[string]any{"file": "self.yml"}}},
		{"role through itself", config.Task{Type: "include_role", Args: map[string]any{"name": "self"}}},
		{"role through task file", config.Task{Type: "include_role", Args: map[string]any{"name": "mixed"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			switch tc.name {
			case "task file through symlink":
				writeTestFile(t, filepath.Join(base, "self.yml"), "- {type: include_tasks, args: {file: './alias.yml'}}\n")
				if err := os.Symlink("self.yml", filepath.Join(base, "alias.yml")); err != nil {
					t.Fatal(err)
				}
			case "role through itself":
				writeTestFile(t, filepath.Join(base, "roles", "self", "tasks", "main.yml"), "- {type: include_role, args: {name: self}}\n")
			case "role through task file":
				writeTestFile(t, filepath.Join(base, "roles", "mixed", "tasks", "main.yml"), "- {type: include_tasks, args: {file: nested.yml}}\n")
				writeTestFile(t, filepath.Join(base, "roles", "mixed", "tasks", "nested.yml"), "- {type: include_tasks, args: {file: main.yml}}\n")
			}
			_, err := tr.executeTaskContext(ctx, nil, server, tc.task, plugin.NewVariableStore(), nil)
			if err == nil || !strings.Contains(err.Error(), "dynamic include cycle") {
				t.Fatalf("got %v, want include cycle error", err)
			}
		})
	}
}

func TestDynamicIncludesShareDepthLimit(t *testing.T) {
	base := t.TempDir()
	entry := func(i int) (config.Task, string) {
		if i%2 == 0 {
			name := fmt.Sprintf("role%d", i)
			return config.Task{Type: "include_role", Args: map[string]any{"name": name}},
				filepath.Join(base, "roles", name, "tasks", "main.yml")
		}
		path := filepath.Join(base, fmt.Sprintf("tasks-%d.yml", i))
		return config.Task{Type: "include_tasks", Args: map[string]any{"file": path}}, path
	}

	for i := 0; i <= maxDynamicIncludeDepth; i++ {
		_, path := entry(i)
		if i == maxDynamicIncludeDepth {
			writeTestFile(t, path, "- {type: set_fact, args: {reached_end: true}}\n")
			break
		}
		next, _ := entry(i + 1)
		key := "file"
		if next.Type == "include_role" {
			key = "name"
		}
		writeTestFile(t, path, fmt.Sprintf("- {type: %s, args: {%s: %q}}\n", next.Type, key, next.Args[key]))
	}

	tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 1, nil)
	for _, start := range []int{1, 0} {
		vs := plugin.NewVariableStore()
		task, _ := entry(start)
		_, err := tr.executeTaskContext(context.Background(), nil, config.Server{Connection: "local"}, task, vs, nil)
		if start == 1 {
			if err != nil || vs.GetAll()["reached_end"] != true {
				t.Fatalf("chain at the depth limit did not finish: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "dynamic include depth limit") || vs.GetAll()["reached_end"] != nil {
			t.Fatalf("chain exceeding depth limit did not stop: %v", err)
		}
	}
}

func TestDynamicIncludesCanRepeatAcrossSiblingsLoopsAndHosts(t *testing.T) {
	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "root.yml"), `
- type: include_role
  args: {name: repeat}
- type: include_role
  args: {name: repeat}
`)
	writeTestFile(t, filepath.Join(base, "roles", "repeat", "tasks", "main.yml"), `
- type: set_fact
  args: {iteration: "{{ item }}"}
`)
	task := config.Task{Type: "include_tasks", Args: map[string]any{"file": "root.yml"}, Loop: []any{"first", "second"}}
	tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 2, nil)
	ctx := context.Background()
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, host := range []string{"host-a", "host-b"} {
		go func() {
			<-start
			vs := plugin.NewVariableStore()
			_, err := tr.executeTaskContext(ctx, nil, config.Server{IP: host, Connection: "local"}, task, vs, nil)
			if err == nil && vs.GetAll()["iteration"] != "second" {
				err = fmt.Errorf("%s did not finish both iterations: %v", host, vs.GetAll())
			}
			results <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestDynamicallyIncludedTaskRejectsNonShellAsync(t *testing.T) {
	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "tasks.yml"), "- {type: set_fact, async: 1, args: {command: unexpected}}\n")
	tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 1, nil)
	task := config.Task{Type: "include_tasks", Args: map[string]any{"file": "tasks.yml"}}
	_, err := tr.executeTaskContext(context.Background(), nil, config.Server{Connection: "local"}, task, plugin.NewVariableStore(), nil)
	if err == nil || !strings.Contains(err.Error(), "set_fact does not support async") {
		t.Fatalf("got %v, want set_fact async rejection", err)
	}
}

func TestControlTaskOutcomes(t *testing.T) {
	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "vars.yml"), "value: loaded\n")
	writeTestFile(t, filepath.Join(base, "tasks.yml"), "- {name: leaf, type: debug, args: {msg: ok}}\n")
	writeTestFile(t, filepath.Join(base, "roles", "sample", "tasks", "main.yml"), "- {type: set_fact, args: {from_role: true}}\n")
	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: local, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - {name: vars, type: include_vars, args: {file: vars.yml}}
      - {name: tasks, type: include_tasks, args: {file: tasks.yml}}
      - {name: loop, type: include_tasks, loop: [a], args: {file: tasks.yml}}
      - {name: role, type: include_role, args: {name: sample}}
      - {name: skip, type: include_tasks, when: false, args: {file: missing.yml}}
      - {name: ignored, type: include_role, ignore_errors: true, args: {name: missing}}
      - name: group
        block:
          - {name: check, type: assert, args: {that: 'from_role && value == "loaded"'}}
`, base)
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	statuses := map[string]string{}
	tr.SetProgressEventCallback(func(e ProgressEvent) {
		if e.Type == eventTaskEnd {
			statuses[e.Task] = e.Status
		}
	})
	if err := tr.Run(); err != nil {
		t.Fatalf("%v: %+v", err, tr.Summary())
	}
	for _, name := range []string{"vars", "tasks", "loop", "role", "group", "check"} {
		if statuses[name] != plugin.StatusOk {
			t.Errorf("%s = %s, want ok", name, statuses[name])
		}
	}
	want := TaskCounts{OK: 8, Changed: 1, Skipped: 1, Failed: 1}
	if got := tr.Summary().Tasks; got != want || statuses["skip"] != plugin.StatusSkipped || statuses["ignored"] != plugin.StatusFailed || tr.Summary().SuccessServers != 1 {
		t.Fatalf("outcomes=%+v events=%v", got, statuses)
	}
}

func TestIncludePreflightPreservesHostState(t *testing.T) {
	for _, tc := range []struct{ name, tasks, handlers string }{
		{"malformed tasks", "- [", "- {name: restart, type: debug}"},
		{"malformed handlers", "- {type: debug}", "- ["},
		{"bad nested control", "- {type: set_fact, args: {started: true}}\n- {block: [{type: debug, timeout: 0}]}", "- {name: restart, type: debug}"},
		{"bad handler control", "- {type: debug}", "- {name: restart, type: debug, no_log: 1}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			role := filepath.Join(base, "roles", "sample")
			writeTestFile(t, filepath.Join(role, "vars", "main.yml"), "owner: replaced\n")
			writeTestFile(t, filepath.Join(role, "handlers", "main.yml"), tc.handlers)
			writeTestFile(t, filepath.Join(role, "tasks", "main.yml"), tc.tasks)
			tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 1, nil)
			reg := &runtimeHandlers{list: []config.Task{{Name: "restart", Type: "original"}}}
			ctx := context.WithValue(t.Context(), runtimeHandlersKey{}, reg)
			vs := plugin.NewVariableStore()
			vs.Set("owner", "original")
			task := config.Task{Type: "include_role", Args: map[string]any{"name": "sample"}}
			_, err := tr.executeTaskContext(ctx, nil, config.Server{Connection: "local"}, task, vs, nil)
			if err == nil || vs.Get("owner") != "original" || vs.GetAll()["started"] != nil || len(reg.list) != 1 || reg.list[0].Type != "original" {
				t.Errorf("error=%v owner=%v started=%v handlers=%v", err, vs.Get("owner"), vs.Get("started"), reg.list)
			}
		})
	}
}

func TestIncludeTasksValidatesBeforeFirstAction(t *testing.T) {
	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "tasks.yml"), "- {type: set_fact, args: {started: true}}\n- {type: debug, until: 1}\n")
	tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 1, nil)
	vs := plugin.NewVariableStore()
	task := config.Task{Type: "include_tasks", Args: map[string]any{"file": "tasks.yml"}}
	_, err := tr.executeTaskContext(t.Context(), nil, config.Server{Connection: "local"}, task, vs, nil)
	if err == nil || !strings.Contains(err.Error(), "until") || vs.GetAll()["started"] != nil {
		t.Fatalf("started=%v, err=%v", vs.Get("started"), err)
	}
}

func TestIncludedAsyncRetryFailsBeforeFirstTask(t *testing.T) {
	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "tasks.yml"), `- {type: set_fact, args: {ran: true}}
- {type: shell, async: 5, until: false, args: {command: echo once}}
`)
	tr := NewTaskRunner(&config.Config{BaseDir: base}, time.Second, logger.NewDiscardLogger(), 1, nil)
	vs := plugin.NewVariableStore()
	task := config.Task{Type: "include_tasks", Args: map[string]any{"file": "tasks.yml"}}
	_, err := tr.executeTaskContext(t.Context(), nil, config.Server{Connection: "local"}, task, vs, nil)
	if _, ran := vs.GetAll()["ran"]; err == nil || !strings.Contains(err.Error(), "async_status") || ran {
		t.Fatalf("preflight got err=%v ran=%v", err, vs.Get("ran"))
	}
}
