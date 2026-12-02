package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestGatherFactsDefaultLocalAndSSHAndTagsAndCheckMode(t *testing.T) {
	t.Run("connection local gathers facts for role tasks", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "roles", "checkfacts", "tasks", "main.yml"), `
- name: assert gathered hostname and os_family
  type: assert
  args:
    that:
      - 'fleetkite_hostname != ""'
      - 'fleetkite_os_family != ""'
`)
		cfg, err := config.LoadConfigWithBase(`
servers: [{ip: localhost, connection: local}]
plays:
  - name: local facts
    hosts: all
    roles: [checkfacts]
`, dir)
		if err != nil {
			t.Fatal(err)
		}
		tr := NewTaskRunner(cfg, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
		if err := tr.Run(); err != nil {
			t.Fatalf("expected local gather_facts and role assert to succeed: %v", err)
		}
	})

	t.Run("ssh fixture gathers facts by default and works in check mode", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "roles", "inspect", "tasks", "main.yml"), `
- name: assert ssh facts
  type: assert
  args:
    that:
      - 'fleetkite_hostname == "web-01"'
      - 'fleetkite_os_family == "Debian"'
`)
		var setupCalls atomic.Int64
		server, global, _ := reviewSSHWithReply(t, false, func(command string) string {
			switch command {
			case "cat /etc/os-release":
				setupCalls.Add(1)
				return "ID=debian\nVERSION_ID=12\n"
			case "hostname":
				return "web-01\n"
			case "uname -m":
				return "x86_64\n"
			default:
				return ""
			}
		})
		cfg, err := config.LoadConfigWithBase(`
plays:
  - name: ssh facts
    hosts: all
    roles: [inspect]
`, dir)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Global = global
		cfg.Servers = []config.Server{server}

		for _, checkMode := range []bool{false, true} {
			tr := NewTaskRunner(cfg, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
			tr.SetCheckMode(checkMode)
			if err := tr.Run(); err != nil {
				t.Fatalf("checkMode=%v failed: %v", checkMode, err)
			}
		}
		if setupCalls.Load() != 2 {
			t.Fatalf("expected setup to run in both normal and check mode, got %d", setupCalls.Load())
		}
	})

	t.Run("gather_facts false skips setup and avoids SSH for local-only tasks", func(t *testing.T) {
		cfg, err := config.LoadConfigFromYAML(`
servers: [{ip: 192.0.2.10, port: 22, user: nobody}]
plays:
  - name: offline no ssh
    hosts: all
    gather_facts: false
    tasks:
      - name: local fact
        type: set_fact
        connection: local
        args: {local_ready: true}
      - name: assert no gathered hostname
        type: assert
        connection: local
        args:
          that:
            - 'local_ready == true'
`)
		if err != nil {
			t.Fatal(err)
		}
		var sawSetup bool
		tr := NewTaskRunner(cfg, 100*time.Millisecond, logger.NewDiscardLogger(), 1, nil)
		var cachedFacts int
		tr.SetProgressEventCallback(func(e ProgressEvent) {
			if e.Task == "Gathering Facts" {
				sawSetup = true
			}
			if e.Type == eventPlayEnd {
				cachedFacts = len(tr.facts.values)
			}
		})
		if err := tr.Run(); err != nil {
			t.Fatalf("expected gather_facts: false offline tasks not to dial SSH: %v", err)
		}
		if sawSetup || cachedFacts != 0 {
			t.Fatalf("expected setup not to run when gather_facts is false")
		}
	})

	t.Run("tags foo still gathers facts and skip-tags always skips setup", func(t *testing.T) {
		playbook := `
servers: [{ip: localhost, connection: local}]
plays:
  - name: tagged facts
    hosts: all
    tasks:
      - name: tagged assert
        type: assert
        tags: [foo]
        args:
          that:
            - 'fleetkite_hostname != ""'
`
		cfgWithTag, err := config.LoadConfigFromYAML(playbook)
		if err != nil {
			t.Fatal(err)
		}
		trWithTag := NewTaskRunner(cfgWithTag, 5*time.Second, logger.NewDiscardLogger(), 1, []string{"foo"})
		if err := trWithTag.Run(); err != nil {
			t.Fatalf("--tags foo should still gather facts: %v", err)
		}

		cfgSkipAlways, err := config.LoadConfigFromYAML(`
servers: [{ip: localhost, connection: local}]
plays:
  - name: skip always
    hosts: all
    tasks:
      - name: tagged ok
        type: set_fact
        tags: [foo]
        args: {tagged_ok: true}
`)
		if err != nil {
			t.Fatal(err)
		}
		var sawSetup bool
		trSkipAlways := NewTaskRunner(cfgSkipAlways, 5*time.Second, logger.NewDiscardLogger(), 1, []string{"foo"})
		trSkipAlways.SetSkipTags([]string{"always"})
		var cachedFacts int
		trSkipAlways.SetProgressEventCallback(func(e ProgressEvent) {
			if e.Task == "Gathering Facts" {
				sawSetup = true
			}
			if e.Type == eventPlayEnd {
				cachedFacts = len(trSkipAlways.facts.values)
			}
		})
		if err := trSkipAlways.Run(); err != nil {
			t.Fatalf("--skip-tags always should skip gather_facts: %v", err)
		}
		if sawSetup || cachedFacts != 0 {
			t.Fatalf("--skip-tags always should not run setup")
		}
	})
}

func TestRoleAndPrivateWorkspaceIncludePathResolution(t *testing.T) {
	base := t.TempDir()
	priv := t.TempDir()

	// 角色内 Ansible 路径与向后兼容旧路径测试
	roleDir := filepath.Join(base, "roles", "app")
	writeTestFile(t, filepath.Join(roleDir, "tasks", "main.yml"), `
- type: include_vars
  args: {file: defaults.yml}
- type: include_vars
  args: {file: files/legacy.yml}
- type: include_tasks
  args: {file: sub/step1.yml}
- type: include_tasks
  args: {file: tasks/legacy_task.yml}
`)
	writeTestFile(t, filepath.Join(roleDir, "tasks", "sub", "step1.yml"), `
- type: include_tasks
  args: {file: step2.yml}
- type: template
  connection: local
  args:
    src: templates/app.conf.j2
    dest: `+filepath.Join(base, "out_role.conf")+`
`)
	writeTestFile(t, filepath.Join(roleDir, "tasks", "sub", "step2.yml"), `
- type: set_fact
  args: {sub_step_ok: true}
`)
	writeTestFile(t, filepath.Join(roleDir, "tasks", "legacy_task.yml"), `
- type: set_fact
  args: {legacy_task_ok: true}
`)
	writeTestFile(t, filepath.Join(roleDir, "vars", "defaults.yml"), "role_var_ok: true\n")
	writeTestFile(t, filepath.Join(roleDir, "files", "legacy.yml"), "legacy_var_ok: true\n")
	writeTestFile(t, filepath.Join(roleDir, "templates", "app.conf.j2"), "rendered={{ role_var_ok }}")

	// 普通项目私有目录优先于共享目录测试
	writeTestFile(t, filepath.Join(priv, "tasks", "project_step.yml"), `
- type: include_vars
  args: {file: local_vars.yml}
`)
	writeTestFile(t, filepath.Join(priv, "tasks", "local_vars.yml"), "priv_override: private\n")
	writeTestFile(t, filepath.Join(base, "tasks", "project_step.yml"), `
- type: set_fact
  args: {priv_override: shared}
`)
	writeTestFile(t, filepath.Join(base, "vars", "shared_only.yml"), "shared_var: from_shared\n")

	cfg, err := config.LoadConfigWithRoleWorkspace(`
servers: [{ip: localhost, connection: local}]
plays:
  - name: path resolution
    hosts: all
    gather_facts: false
    roles: [app]
    tasks:
      - type: include_tasks
        args: {file: tasks/project_step.yml}
      - type: include_vars
        args: {file: vars/shared_only.yml}
      - type: assert
        args:
          that:
            - 'role_var_ok == true'
            - 'legacy_var_ok == true'
            - 'sub_step_ok == true'
            - 'legacy_task_ok == true'
            - 'priv_override == "private"'
            - 'shared_var == "from_shared"'
`, base, priv)
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(cfg, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.Run(); err != nil {
		t.Fatalf("path resolution execution failed: %v", err)
	}
	rendered, err := os.ReadFile(filepath.Join(base, "out_role.conf"))
	if err != nil || string(rendered) != "rendered=true" {
		t.Fatalf("template inside nested role include_tasks failed: %q %v", rendered, err)
	}
}

func TestIncludeRoleFullFeaturesAndControlFields(t *testing.T) {
	base := t.TempDir()
	priv := t.TempDir()

	// 私有角色覆盖同名公共角色，并测试 tasks_from / vars_from / handlers_from / notify / loop / tags / become / delegate_to
	privRole := filepath.Join(priv, "roles", "svc")
	writeTestFile(t, filepath.Join(base, "roles", "svc", "tasks", "main.yml"), `
- type: fail
  args: {msg: "should not load public role"}
`)
	writeTestFile(t, filepath.Join(privRole, "tasks", "custom.yaml"), `
- name: run custom step
  type: set_fact
  changed_when: "true"
  notify:
    - dynamic role handler
    - play handler
  args:
    loaded_role_var: "{{ svc_msg }}-{{ item.index }}-{{ item.value }}"
- name: capture become user in args
  type: shell
  tags: [run_me]
  args:
    command: "printf '%s' '{{ loaded_role_var }}'"
  register: role_cmd
`)
	writeTestFile(t, filepath.Join(privRole, "vars", "custom_vars.yml"), "svc_msg: ok\n")
	writeTestFile(t, filepath.Join(privRole, "handlers", "custom_handlers.yaml"), `
- name: dynamic role handler
  type: set_fact
  args: {role_handler_ran: true}
- name: shared handler
  type: set_fact
  args: {shared_handler_source: role_override}
`)

	// 第二个角色测试默认 main.yml、缺失 vars/handlers 不报错、以及 ignore_errors 和 delegate_to
	writeTestFile(t, filepath.Join(base, "roles", "minimal", "tasks", "main.yml"), `
- name: check default main
  type: set_fact
  args: {minimal_ok: true}
- name: ping delegated host
  type: shell
  tags: [run_me]
  args: {command: "printf delegated"}
`)

	var recordedCommands []string
	var delegateCommands []string
	server, global, _ := reviewSSHWithReply(t, false, func(command string) string {
		recordedCommands = append(recordedCommands, command)
		return "ok-output"
	})
	server.Groups = []string{"primary"}
	delegateServer, _, _ := reviewSSHWithReply(t, false, func(command string) string {
		delegateCommands = append(delegateCommands, command)
		return "delegated"
	})
	delegateServer.Groups = []string{"db"}

	cfg, err := config.LoadConfigWithRoleWorkspace(`
plays:
  - name: include_role play
    hosts: primary
    gather_facts: false
    vars:
      role_name: svc
      handler_file: custom_handlers
      run_items: [alpha, beta]
    tasks:
      - name: include svc in loop
        type: include_role
        tags: [run_me]
        become: true
        become_method: sudo
        become_user: appuser
        loop: "{{ run_items }}"
        loop_control: {indexed_items: true}
        when: item.value == "beta"
        args:
          name: "{{ role_name }}"
          tasks_from: custom
          vars_from: custom_vars
          handlers_from: "{{ handler_file }}"
      - name: include minimal role
        type: include_role
        tags: [run_me]
        args:
          name: minimal
      - name: ignored missing role
        type: include_role
        tags: [run_me]
        ignore_errors: true
        args:
          name: does_not_exist
      - name: delegate role to secondary host
        type: include_role
        tags: [run_me]
        delegate_to: db
        args:
          name: minimal
      - name: notify shared handler
        type: set_fact
        tags: [run_me]
        changed_when: "true"
        notify: [shared handler]
        args: {after_role: true}
      - name: verify role variables
        type: assert
        tags: [run_me]
        args:
          that:
            - 'loaded_role_var == "ok-1-beta"'
            - 'minimal_ok == true'
    handlers:
      - name: shared handler
        type: set_fact
        args: {shared_handler_source: play_default}
      - name: play handler
        type: set_fact
        args: {play_handler_ran: true}
`, base, priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Global = global
	cfg.Servers = []config.Server{server, delegateServer}

	tr := NewTaskRunner(cfg, 5*time.Second, logger.NewDiscardLogger(), 1, []string{"run_me"})
	if err := tr.Run(); err != nil {
		t.Fatalf("include_role execution failed: %v", err)
	}
	// 验证 become 被透传到角色中的 shell 命令
	if !slices.ContainsFunc(recordedCommands, func(cmd string) bool {
		return strings.Contains(cmd, "sudo") && strings.Contains(cmd, "appuser") && strings.Contains(cmd, "ok-1-beta")
	}) {
		t.Fatalf("expected become sudo -u appuser to propagate to include_role shell task, got %v", recordedCommands)
	}
	if !slices.ContainsFunc(delegateCommands, func(cmd string) bool {
		return strings.Contains(cmd, "printf delegated")
	}) {
		t.Fatalf("expected delegate_to db to execute minimal role shell task on delegate host, got %v", delegateCommands)
	}
}

func TestIncludeRoleErrorsAndHandlerOrderDedup(t *testing.T) {
	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "roles", "r1", "tasks", "main.yml"), `
- type: set_fact
  changed_when: "true"
  notify: [h1, h2]
  args: {v1: 1}
`)
	writeTestFile(t, filepath.Join(base, "roles", "r1", "handlers", "main.yml"), `
- name: h1
  type: shell
  connection: local
  args: {command: "printf 'h1-old\\n'"}
- name: h2
  type: shell
  connection: local
  args: {command: "printf 'h2\\n'"}
`)
	writeTestFile(t, filepath.Join(base, "roles", "r2", "tasks", "main.yml"), `
- type: set_fact
  args: {v2: 2}
`)
	writeTestFile(t, filepath.Join(base, "roles", "r2", "handlers", "main.yml"), `
- name: h1
  type: shell
  connection: local
  args: {command: "printf 'h1-new\\n'"}
`)

	outFile := filepath.Join(base, "handler_order.txt")
	writeTestFile(t, filepath.Join(base, "roles", "r1", "handlers", "main.yml"), fmt.Sprintf(`
- name: h1
  type: shell
  connection: local
  args: {command: "printf 'h1-old\\n' >> %s"}
- name: h2
  type: shell
  connection: local
  args: {command: "printf 'h2\\n' >> %s"}
`, outFile, outFile))
	writeTestFile(t, filepath.Join(base, "roles", "r2", "handlers", "main.yml"), fmt.Sprintf(`
- name: h1
  type: shell
  connection: local
  args: {command: "printf 'h1-new\\n' >> %s"}
`, outFile))

	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: localhost, connection: local}]
plays:
  - name: handler dedup order
    hosts: all
    gather_facts: false
    tasks:
      - type: include_role
        args: {name: r1}
      - type: include_role
        args: {name: r2}
`, base)
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTaskRunner(cfg, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.Run(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "h1-new\nh2\n" {
		t.Fatalf("expected deduplicated in-order handlers h1-new then h2, got %q", string(data))
	}

	// 测试越界路径、显式 missing vars_from / handlers_from / tasks_from 报错
	for _, args := range []map[string]any{
		{"name": "r1", "tasks_from": "../secret"},
		{"name": "r1", "vars_from": "missing_vars"},
		{"name": "r1", "handlers_from": "missing_handlers"},
		{"name": "r1", "tasks_from": "missing_tasks"},
	} {
		badCfg := &config.Config{
			BaseDir: base,
			Servers: []config.Server{{IP: "localhost", Connection: "local"}},
			Plays: []config.Play{{
				Name:        "bad",
				Hosts:       "all",
				GatherFacts: boolPtr(false),
				Tasks:       []config.Task{{Name: "bad", Type: "include_role", Args: args}},
			}},
		}
		badTR := NewTaskRunner(badCfg, 5*time.Second, logger.NewDiscardLogger(), 1, nil)
		if err := badTR.Run(); err == nil {
			t.Fatalf("expected error for include_role args %+v", args)
		}
	}
}
