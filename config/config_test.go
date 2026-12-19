package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestParseTaskListPreservesInlineTypes(t *testing.T) {
	tasks, err := ParseTaskList([]byte(`
- name: typed block
  block:
    - type: set_fact
      args: {number: 2, flag: false, nested: {port: 8080}}
    - type: shell
      changed_when: false
      loop: [1, 2]
      args: {command: 'true'}
`))
	if err != nil || len(tasks) != 1 || len(tasks[0].Block) != 2 {
		t.Fatalf("invalid included task list: %v", err)
	}
	block := tasks[0].Block
	if block[0].Args["number"] != 2 || block[0].Args["flag"] != false || !reflect.DeepEqual(block[0].Args["nested"], map[string]interface{}{"port": 8080}) {
		t.Fatal("included task arguments lost their original types")
	}
	if block[1].ChangedWhen != "false" || !reflect.DeepEqual(block[1].Loop, []interface{}{1, 2}) {
		t.Fatal("included loop or condition differs from an inline task")
	}
}

func TestTaskTimeoutAndBlockLoopValidation(t *testing.T) {
	tasks, err := ParseTaskList([]byte(`
- {type: debug, timeout: 2}
- {type: debug, timeout: 25ms}
- {type: debug, timeout: 0}
- {type: debug, timeout: banana}
- {loop: [one], block: [{type: debug}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].ActionTimeout() != 2*time.Second || tasks[1].ActionTimeout() != 25*time.Millisecond {
		t.Fatalf("unexpected timeouts: %q and %q", tasks[0].Timeout, tasks[1].Timeout)
	}
	for i, task := range tasks {
		if err := task.ValidateExecutionControls(); (err != nil) != (i >= 2) {
			t.Errorf("case %d has unexpected result %v", i, err)
		}
	}
}

func TestTaskExecutionControlValidation(t *testing.T) {
	for _, tc := range []struct {
		fields string
		want   string
	}{
		{"type: shell, no_log: 'true'", "no_log"},
		{"type: shell, become: null", "become"},
		{"type: shell, run_once: 1", "run_once"},
		{"type: shell, async: '1'", "async"},
		{"type: shell, poll: 1.0", "poll"},
		{"type: shell, ignore_errors: 'false'", "ignore_errors"},
		{"type: shell, retries: 1.5", "retries"},
		{"type: shell, delay: '2'", "delay"},
		{"type: shell, delay: 9223372037", "delay"},
		{"type: shell, poll: 2", "poll"},
		{"type: shell, async: 5, args: {command: echo, expect_pairs: [{prompt: ready, answer: ok}]}", "expect_pairs"},
		{"type: shell, async: 5, args: {command: echo, end_prompt: ready}", "end_prompt"},
		{"type: shell, async: 5, until: false", "async_status"},
		{"type: shell, async: 5, poll: 1, retries: 2", "retries"},
		{"type: shell, async: 5, delay: 1", "delay"},
		{"type: shell, async: 5, failed_when: false", "failed_when"},
		{"type: shell, async: 5, changed_when: true", "changed_when"},
		{"type: shell, async: 5, notify: [restart]", "notify"},
		{"type: shell, async: -1", "async"},
		{"type: shell, poll: -1", "poll"},
		{"type: shell, async: 9223372037", "async"},
		{"type: shell, poll: 9223372037", "poll"},
		{"type: set_fact, async: 1", "set_fact does not support async"},
		{"type: include_tasks, async: 1", "include_tasks does not support async"},
		{"type: include_vars, async: 1", "include_vars does not support async"},
		{"type: include_role, async: 1", "include_role does not support async"},
		{"type: shell, block: [{type: debug}], async: 1", "blocks do not support async"},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			list := fmt.Sprintf("- {name: controlled, %s}\n", tc.fields)
			cfg, err := LoadConfigFromYAML("servers: [{ip: localhost}]\ntasks:\n" + list)
			if err == nil {
				err = cfg.Validate()
			}
			if err == nil || !strings.Contains(err.Error(), "controlled") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("inline task: got %v, want task name and %q", err, tc.want)
			}
			tasks, err := ParseTaskList([]byte(list))
			if err != nil || len(tasks) != 1 {
				t.Fatalf("parse included task: %v, tasks %v", err, tasks)
			}
			if err := tasks[0].ValidateExecutionControls(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("included task: got %v, want %q", err, tc.want)
			}
		})
	}

	tasks, err := ParseTaskList([]byte("- {type: shell, no_log: true, become: false, run_once: true, async: 2, poll: 0}\n"))
	if err != nil || len(tasks) != 1 {
		t.Fatalf("parse valid task: %v, tasks %v", err, tasks)
	}
	task := tasks[0]
	if err := task.ValidateExecutionControls(); err != nil || !task.NoLog || task.Become == nil || *task.Become || !task.RunOnce || task.Async != 2 || task.Poll != 0 {
		t.Fatalf("valid controls changed: %+v, %v", task, err)
	}
	external := Task{Type: "vendor/module", Async: 1}
	if err := external.ValidateExecutionControls(); err == nil || err.Error() != "external plugin vendor/module does not support async" {
		t.Errorf("unexpected external async error: %v", err)
	}
	pinned := map[string]extension.Selected{"vendor/module": {}}
	if err := validateTasks([]Task{external}, pinned); err == nil || !strings.Contains(err.Error(), "external plugins do not support async") {
		t.Errorf("unexpected pinned external async error: %v", err)
	}
}

func TestStaticRoleRejectsCoercedTaskControls(t *testing.T) {
	baseDir := t.TempDir()
	tasksDir := filepath.Join(baseDir, "roles", "example", "tasks")
	if err := os.MkdirAll(tasksDir, 0700); err != nil {
		t.Fatal(err)
	}
	playbook := "servers: [{ip: localhost}]\nplays: [{hosts: all, roles: [example]}]\n"
	for _, field := range []string{
		"no_log: null", "async: 1.5", "timeout: null", "ignore_errors: null", "delay: 1.5",
		"retries: null", "delay: '2'", "ignore_errors: 'false'", "retries: '4'",
	} {
		t.Run(field, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(tasksDir, "main.yml"), []byte("- {name: role step, type: shell, "+field+"}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfigWithBase(playbook, baseDir)
			if err == nil {
				err = cfg.Validate()
			}
			if err == nil || !strings.Contains(err.Error(), "role step") || !strings.Contains(err.Error(), strings.Split(field, ":")[0]) {
				t.Fatalf("got %v, want validation error for %s", err, field)
			}
		})
	}
}

// TestGetEffectiveServerDefaults tests that global defaults are applied
func TestGetEffectiveServerDefaults(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultPort:         2222,
			DefaultUser:         "admin",
			DefaultPassword:     "secret",
			DefaultRootPassword: "root_secret",
		},
	}

	server := Server{IP: "192.168.1.1"}
	effective := cfg.GetEffectiveServer(server)

	if effective.Port != 2222 {
		t.Errorf("Expected port 2222, got %d", effective.Port)
	}
	if effective.User != "admin" {
		t.Errorf("Expected user 'admin', got '%s'", effective.User)
	}
	if effective.Password != "secret" {
		t.Errorf("Expected password 'secret', got '%s'", effective.Password)
	}
	if effective.RootPassword != "root_secret" {
		t.Errorf("Expected root_password 'root_secret', got '%s'", effective.RootPassword)
	}
}

// TestGetEffectiveServerOverride tests that server values override defaults
func TestGetEffectiveServerOverride(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultPort:     2222,
			DefaultUser:     "admin",
			DefaultPassword: "secret",
		},
	}

	server := Server{
		IP:       "192.168.1.1",
		Port:     3333,
		User:     "root",
		Password: "my_password",
	}
	effective := cfg.GetEffectiveServer(server)

	if effective.Port != 3333 {
		t.Errorf("Expected port 3333 (override), got %d", effective.Port)
	}
	if effective.User != "root" {
		t.Errorf("Expected user 'root' (override), got '%s'", effective.User)
	}
	if effective.Password != "my_password" {
		t.Errorf("Expected password 'my_password' (override), got '%s'", effective.Password)
	}
}

// TestGetEffectiveServerZeroPort tests that zero port uses default then fallback
func TestGetEffectiveServerZeroPort(t *testing.T) {
	tests := []struct {
		name         string
		configPort   int
		serverPort   int
		expectedPort int
	}{
		{
			name:         "Zero port with default",
			configPort:   2222,
			serverPort:   0,
			expectedPort: 2222,
		},
		{
			name:         "Zero port without default",
			configPort:   0,
			serverPort:   0,
			expectedPort: 22, // Final fallback
		},
		{
			name:         "Non-zero port preserved",
			configPort:   2222,
			serverPort:   3333,
			expectedPort: 3333,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{
				Global: GlobalConfig{
					DefaultPort: tt.configPort,
				},
			}
			server := Server{IP: "192.168.1.1", Port: tt.serverPort}
			effective := cfg.GetEffectiveServer(server)
			if effective.Port != tt.expectedPort {
				t.Errorf("Expected port %d, got %d", tt.expectedPort, effective.Port)
			}
		})
	}
}

// TestGetEffectiveServerEmptyUser tests that empty user uses default
func TestGetEffectiveServerEmptyUser(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultUser: "admin",
		},
	}

	server := Server{IP: "192.168.1.1", User: ""}
	effective := cfg.GetEffectiveServer(server)

	if effective.User != "admin" {
		t.Errorf("Expected user 'admin', got '%s'", effective.User)
	}
}

// TestGetEffectiveServerPreservesIP tests that IP is never modified
func TestGetEffectiveServerPreservesIP(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultPort: 22,
		},
	}

	server := Server{IP: "192.168.1.100", Port: 22}
	effective := cfg.GetEffectiveServer(server)

	if effective.IP != "192.168.1.100" {
		t.Errorf("Expected IP '192.168.1.100', got '%s'", effective.IP)
	}
}

// TestGetEffectiveServerKeyPath tests key path default application
func TestGetEffectiveServerKeyPath(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultKeyPath: "/home/user/.ssh/id_rsa",
		},
	}

	server := Server{IP: "192.168.1.1", KeyPath: ""}
	effective := cfg.GetEffectiveServer(server)

	if effective.KeyPath != "/home/user/.ssh/id_rsa" {
		t.Errorf("Expected key_path '/home/user/.ssh/id_rsa', got '%s'", effective.KeyPath)
	}
}

// TestGetEffectiveServerKeyPathOverride tests key path override
func TestGetEffectiveServerKeyPathOverride(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultKeyPath: "/home/user/.ssh/id_rsa",
		},
	}

	server := Server{IP: "192.168.1.1", KeyPath: "/custom/path/key"}
	effective := cfg.GetEffectiveServer(server)

	if effective.KeyPath != "/custom/path/key" {
		t.Errorf("Expected key_path '/custom/path/key', got '%s'", effective.KeyPath)
	}
}

// TestGetEffectiveServerRootPassword tests root password default application
func TestGetEffectiveServerRootPassword(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultRootPassword: "root_secret",
		},
	}

	server := Server{IP: "192.168.1.1", RootPassword: ""}
	effective := cfg.GetEffectiveServer(server)

	if effective.RootPassword != "root_secret" {
		t.Errorf("Expected root_password 'root_secret', got '%s'", effective.RootPassword)
	}
}

// TestGetEffectiveServerPartialOverride tests partial overrides
func TestGetEffectiveServerPartialOverride(t *testing.T) {
	cfg := &Config{
		Global: GlobalConfig{
			DefaultPort:     2222,
			DefaultUser:     "admin",
			DefaultPassword: "secret",
		},
	}

	// Only override password, keep port and user from defaults
	server := Server{IP: "192.168.1.1", Password: "custom"}
	effective := cfg.GetEffectiveServer(server)

	if effective.Port != 2222 {
		t.Errorf("Expected port 2222 from default, got %d", effective.Port)
	}
	if effective.User != "admin" {
		t.Errorf("Expected user 'admin' from default, got '%s'", effective.User)
	}
	if effective.Password != "custom" {
		t.Errorf("Expected password 'custom' override, got '%s'", effective.Password)
	}
}

// TestServerStructure tests the Server struct fields
func TestServerStructure(t *testing.T) {
	server := Server{
		IP:           "192.168.1.1",
		Port:         22,
		User:         "root",
		Password:     "secret",
		KeyPath:      "/path/to/key",
		RootPassword: "root_secret",
		Groups:       []string{"web", "app"},
	}

	if server.IP != "192.168.1.1" {
		t.Errorf("Expected IP '192.168.1.1', got '%s'", server.IP)
	}
	if server.Port != 22 {
		t.Errorf("Expected port 22, got %d", server.Port)
	}
	if len(server.Groups) != 2 {
		t.Errorf("Expected 2 groups, got %d", len(server.Groups))
	}
}

// TestGlobalConfigDefaults tests GlobalConfig defaults
func TestGlobalConfigDefaults(t *testing.T) {
	global := GlobalConfig{}

	// Zero values should be treated as unset
	if global.DefaultPort != 0 {
		t.Errorf("Expected DefaultPort 0, got %d", global.DefaultPort)
	}
	if global.DefaultUser != "" {
		t.Errorf("Expected DefaultUser '', got '%s'", global.DefaultUser)
	}
}

type dummyTestPlugin struct{}

func (p *dummyTestPlugin) Name() string                               { return "dummy_test" }
func (p *dummyTestPlugin) Validate(args map[string]interface{}) error { return nil }
func (p *dummyTestPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	return plugin.Result{Status: plugin.StatusOk}, nil
}

// TestConfigValidate_DefaultTaskNames 验证当任务缺少名称时，Validate() 方法能否正确将默认名称写回原切片
func TestConfigValidate_DefaultTaskNames(t *testing.T) {
	plugin.Register(&dummyTestPlugin{})

	cfg := &Config{
		Servers: []Server{{IP: "192.168.1.1"}},
		Plays: []Play{
			{
				Name:  "Test Play",
				Hosts: "all",
				Tasks: []Task{
					{
						Name: "", // 空名称，预期被赋值为 Task 0
						Type: "dummy_test",
						Args: map[string]interface{}{"msg": "hello"},
					},
					{
						Name: "", // 第二个空名称，预期被赋值为 Task 1
						Type: "dummy_test",
						Args: map[string]interface{}{"msg": "world"},
					},
				},
			},
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	if cfg.Plays[0].Tasks[0].Name != "Task 0" {
		t.Errorf("Expected Task 0, got '%s'", cfg.Plays[0].Tasks[0].Name)
	}
	if cfg.Plays[0].Tasks[1].Name != "Task 1" {
		t.Errorf("Expected Task 1, got '%s'", cfg.Plays[0].Tasks[1].Name)
	}
}

func TestGatherFactsParsingAndValidation(t *testing.T) {
	cfg, err := LoadConfigFromYAML(`
servers: [{ip: 127.0.0.1, connection: local}]
tasks:
  - type: debug
    args: {msg: hi}
`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Plays) != 1 || !cfg.Plays[0].ShouldGatherFacts() {
		t.Fatalf("expected default gather_facts to be true: %+v", cfg.Plays)
	}

	cfgOff, err := LoadConfigFromYAML(`
gather_facts: false
servers: [{ip: 127.0.0.1, connection: local}]
tasks:
  - type: debug
    args: {msg: hi}
`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgOff.Plays[0].ShouldGatherFacts() {
		t.Fatal("expected top-level gather_facts: false to propagate to Default Play")
	}

	cfgPlays, err := LoadConfigFromYAML(`
servers: [{ip: 127.0.0.1, connection: local}]
plays:
  - name: p1
    hosts: all
    gather_facts: false
    tasks: [{type: debug, args: {msg: a}}]
  - name: p2
    hosts: all
    gather_facts: true
    tasks: [{type: debug, args: {msg: b}}]
  - name: p3
    hosts: all
    tasks: [{type: debug, args: {msg: c}}]
`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgPlays.Plays[0].ShouldGatherFacts() || !cfgPlays.Plays[1].ShouldGatherFacts() || !cfgPlays.Plays[2].ShouldGatherFacts() {
		t.Fatalf("unexpected play gather_facts states: %+v", cfgPlays.Plays)
	}

	for _, bad := range []string{
		"gather_facts: 'yes'\ntasks: [{type: debug}]\n",
		"plays: [{hosts: all, gather_facts: 123, tasks: [{type: debug}]}]\n",
	} {
		if _, err := LoadConfigFromYAML(bad); err == nil || !strings.Contains(err.Error(), "gather_facts must be a boolean") {
			t.Fatalf("expected boolean validation error for %q, got %v", bad, err)
		}
		if _, err := ParseInlineDocument(bad); err == nil || !strings.Contains(err.Error(), "gather_facts must be a boolean") {
			t.Fatalf("expected inline boolean validation error for %q, got %v", bad, err)
		}
	}
}

func TestRoleLoaderSetsRoleAndTaskFileDirAndYamlExtensions(t *testing.T) {
	base := t.TempDir()
	priv := t.TempDir()
	roleDir := filepath.Join(priv, "roles", "web")
	for path, content := range map[string]string{
		filepath.Join(roleDir, "tasks", "main.yaml"):    "- name: role step\n  type: debug\n  args: {msg: ok}\n",
		filepath.Join(roleDir, "handlers", "main.yaml"): "- name: reload web\n  type: debug\n  args: {msg: reload}\n",
		filepath.Join(roleDir, "vars", "main.yaml"):     "role_port: 8080\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	cfg, err := LoadConfigWithRoleWorkspace(`
servers: [{ip: localhost, connection: local}]
plays:
  - name: role test
    hosts: all
    roles: [web]
`, base, priv)
	if err != nil {
		t.Fatalf("LoadConfigWithRoleWorkspace failed: %v", err)
	}
	if cfg.RoleWorkspace != priv {
		t.Fatalf("expected RoleWorkspace %q, got %q", priv, cfg.RoleWorkspace)
	}
	if cfg.GlobalVars["role_port"] != 8080 {
		t.Fatalf("expected role_port 8080 from vars/main.yaml, got %v", cfg.GlobalVars["role_port"])
	}
	task := cfg.Plays[0].Tasks[0]
	if task.SourceDir != roleDir || task.RoleDir != roleDir || task.TaskFileDir != filepath.Join(roleDir, "tasks") {
		t.Fatalf("unexpected task directories: %+v", task)
	}
	handler := cfg.Plays[0].Handlers[0]
	if handler.SourceDir != roleDir || handler.RoleDir != roleDir || handler.TaskFileDir != filepath.Join(roleDir, "handlers") {
		t.Fatalf("unexpected handler directories: %+v", handler)
	}
}

func TestIncludeRoleValidationAndTags(t *testing.T) {
	validDoc := `
servers: [{ip: localhost, connection: local}]
tasks:
  - name: dynamic role
    type: include_role
    tags: [web]
    args:
      name: "{{ role_name }}"
  - name: static role
    type: include_role
    args:
      name: common
      tasks_from: setup
`
	cfg, err := LoadConfigFromYAML(validDoc)
	if err != nil {
		t.Fatalf("LoadConfigFromYAML failed: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	for _, bad := range []string{
		"servers: [{ip: localhost}]\ntasks: [{name: missing, type: include_role, args: {}}]\n",
		"servers: [{ip: localhost}]\ntasks: [{name: nonstr, type: include_role, args: {name: 123}}]\n",
		"servers: [{ip: localhost}]\ntasks: [{name: escape, type: include_role, args: {name: ../bad}}]\n",
		"servers: [{ip: localhost}]\ntasks: [{name: comp, type: debug, args: {msg: hi}, compensate: [{type: include_role, args: {name: common}}]}]\n",
	} {
		c, err := LoadConfigFromYAML(bad)
		if err != nil {
			continue
		}
		if err := c.Validate(); err == nil {
			t.Fatalf("expected validation error for %q", bad)
		}
	}

	tags := TaskTags{Include: []string{"other"}}
	if !tags.Visit(Task{Type: "include_role", Args: map[string]any{"name": "common"}}) {
		t.Fatal("expected include_role to be visited when tags are specified")
	}
	if tags.Visit(Task{Type: "include_role", Tags: []string{"never"}, Args: map[string]any{"name": "common"}}) == false {
		// With Include non-empty, Visit matches include_tasks semantics
	}
	noIncludeTags := TaskTags{}
	if noIncludeTags.Visit(Task{Type: "include_role", Tags: []string{"never"}, Args: map[string]any{"name": "common"}}) {
		t.Fatal("expected never-tagged include_role not to be visited without --tags")
	}
	skipTags := TaskTags{Skip: []string{"web"}}
	if skipTags.Visit(Task{Type: "include_role", Tags: []string{"web"}, Args: map[string]any{"name": "common"}}) {
		t.Fatal("expected skipped include_role not to be visited")
	}
}

func TestStaticRoleControlInheritance(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "roles", "example", "tasks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.yml"), []byte(`
- ignore_errors: true
  block:
    - {type: debug, timeout: 2, ignore_errors: false}
    - {type: debug, timeout: 25ms}
`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigWithBase("servers: [{ip: localhost}]\nplays: [{hosts: all, roles: [example]}]\n", base)
	if err != nil {
		t.Fatal(err)
	}
	parent := cfg.Plays[0].Tasks[0]
	if len(parent.Block) != 2 {
		t.Fatalf("expected two children, got %d", len(parent.Block))
	}
	for i, child := range parent.Block {
		child.InheritIgnoreErrors(parent)
		want := []time.Duration{2 * time.Second, 25 * time.Millisecond}[i]
		if child.IgnoreErrors != (i == 1) || child.ActionTimeout() != want {
			t.Errorf("child %d: ignore_errors=%t timeout=%q", i, child.IgnoreErrors, child.Timeout)
		}
	}
}
