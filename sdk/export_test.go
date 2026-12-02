package sdk

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"gopkg.in/yaml.v3"
)

func TestWriteProjectBundleIncludesCLIInputsAndAssetMemberships(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	base := client.Store().DataDir()
	for name, contents := range map[string]string{
		"roles/web/tasks/main.yml":      "- name: render\n  type: template\n  args: {src: templates/site.conf, dest: /tmp/site.conf}\n",
		"roles/web/vars/main.yml":       "from_role: true\n",
		"roles/web/templates/site.conf": "fixture",
		"tasks/more.yml":                "- type: include_vars\n  args: {file: values.yml}\n",
		"tasks/values.yml":              "included: yes\n",
		"group_vars/all.yml":            "from_workspace: true\n",
		"host_vars/192.0.2.21.yml":      "from_host_file: true\n",
		"host_vars/example.yml":         "unrelated_host_variable: true\n",
		"unrelated.txt":                 "do not export",
	} {
		path := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	web, err := client.CreateGroup(&Group{Name: "web", Vars: `{"group_setting":"fixture","user":"deploy","flags":[false,"0102"],"limits":{"port":8080}}`})
	if err != nil {
		t.Fatal(err)
	}
	db, err := client.CreateGroup(&Group{Name: "db"})
	if err != nil {
		t.Fatal(err)
	}
	hostID, err := client.CreateHost(&Host{IP: "192.0.2.21", Groups: []int64{web, db}, Password: "fixture-password", KeyPath: "/private/local/key", Vars: `{"host_setting":3}`})
	if err != nil {
		t.Fatal(err)
	}
	assets, err := client.ListHosts()
	if err != nil || len(assets) != 1 || !reflect.DeepEqual(assets[0].Groups, []int64{web, db}) {
		t.Fatalf("list lost asset memberships: %+v %v", assets, err)
	}
	if err := client.UpdateHost(hostID, &Host{IP: "192.0.2.21", Groups: []int64{db, web}, Password: "fixture-password", KeyPath: "/private/local/key", Vars: `{"host_setting":3}`}); err != nil {
		t.Fatal(err)
	}
	asset, err := client.GetHost(hostID)
	if err != nil || len(asset.Groups) != 2 || !strings.Contains(asset.Vars, "host_setting") {
		t.Fatalf("update lost memberships or vars: %v", err)
	}
	if err := client.UpdateGlobalConfig(&GlobalConfig{DefaultUser: "deploy", DefaultPassword: "global-fixture-password", TimeoutSeconds: 13}); err != nil {
		t.Fatal(err)
	}
	projectID, err := client.CreateProject(&Project{Name: "export", Config: "vars: {project_setting: true}\nplays: [{hosts: db, roles: [web], tasks: [{type: include_tasks, args: {file: tasks/more.yml}}]}]"})
	if err != nil {
		t.Fatal(err)
	}

	for _, includePasswords := range []bool{false, true} {
		var bundle bytes.Buffer
		if err := client.WriteProjectBundle(&bundle, projectID, includePasswords); err != nil {
			t.Fatal(err)
		}
		archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
		if err != nil {
			t.Fatal(err)
		}
		unpacked := t.TempDir()
		for _, entry := range archive.File {
			if entry.Name == "unrelated.txt" || !filepath.IsLocal(entry.Name) {
				t.Fatalf("unexpected entry %q", entry.Name)
			}
			src, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			payload, err := io.ReadAll(src)
			src.Close()
			if err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(unpacked, filepath.FromSlash(entry.Name))
			if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dest, payload, 0600); err != nil {
				t.Fatal(err)
			}
		}

		configPath := filepath.Join(unpacked, "playbook.yml")
		cfg, err := config.LoadConfig(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateExecutionConfig(cfg); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"project_setting", "from_role"} {
			if cfg.GlobalVars[key] != true {
				t.Fatalf("missing global variable %s", key)
			}
		}
		server := cfg.Servers[0]
		vars := cfg.TargetVars(server)
		if vars["from_workspace"] != true || vars["from_host_file"] != true || vars["unrelated_host_variable"] != nil ||
			cfg.GlobalVars["from_workspace"] != nil || cfg.GlobalVars["from_host_file"] != nil {
			t.Fatal("export lost variable scopes")
		}
		if len(server.Groups) != 2 || server.Vars["group_setting"] != "fixture" || server.Vars["host_setting"] != 3 {
			t.Fatalf("export lost asset groups or variables")
		}
		if !reflect.DeepEqual(server.Vars["flags"], []interface{}{false, "0102"}) || !reflect.DeepEqual(server.Vars["limits"], map[string]interface{}{"port": 8080}) {
			t.Fatal("export changed typed group variables")
		}
		if _, exists := server.Vars["user"]; exists || cfg.GetEffectiveServer(server).User != "deploy" {
			t.Fatal("export did not deduplicate the SSH user")
		}
		if (server.Password == "fixture-password") != includePasswords || (cfg.Global.DefaultPassword == "global-fixture-password") != includePasswords || server.KeyPath != "" {
			t.Fatal("incorrect credential handling")
		}
		for _, name := range []string{"roles/web/templates/site.conf", "tasks/more.yml", "tasks/values.yml"} {
			if _, err := os.Stat(filepath.Join(unpacked, filepath.FromSlash(name))); err != nil {
				t.Fatal(err)
			}
		}
		if binary := os.Getenv("FLEETKITE_TEST_CLI"); binary != "" {
			if out, err := exec.Command(binary, "validate", "--config", configPath).CombinedOutput(); err != nil {
				t.Fatalf("CLI rejected the extracted project: %v\n%s", err, out)
			}
		}
	}
}

func TestWriteProjectBundleMakesUploadPathsPortable(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	workspace := client.Store().DataDir()
	external := filepath.Join(t.TempDir(), "upload.conf")
	internal := filepath.Join(workspace, "configs", "upload.conf")
	included := filepath.Join(workspace, "tasks", "child.yml")
	for name, contents := range map[string]string{
		external: "external payload",
		internal: "workspace payload",
		included: fmt.Sprintf("- type: transfer_file\n  args: {local_path: %q, remote_path: /tmp/nested.conf}\n", external),
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	playbook := fmt.Sprintf(`servers: [{ip: 192.0.2.21}]
plays:
- hosts: all
  tasks:
  - type: transfer_file
    args: {local_path: %q, remote_path: /tmp/internal.conf}
  - type: transfer_file
    args: {local_path: %q, remote_path: /tmp/external.conf}
  - type: include_tasks
    args: {file: %q}
`, internal, external, included)
	id, err := client.CreateProject(&Project{Name: "upload", Config: playbook})
	if err != nil {
		t.Fatal(err)
	}
	var bundle bytes.Buffer
	if err := client.WriteProjectBundle(&bundle, id, false); err == nil || !strings.Contains(err.Error(), "outside the workspace") || bundle.Len() != 0 {
		t.Fatalf("default export allowed the external file: %v", err)
	}
	if err := client.WriteProjectBundleWithOptions(&bundle, id, ProjectExportOptions{IncludeExternalTransfers: true}); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
	if err != nil {
		t.Fatal(err)
	}
	extracted := t.TempDir()
	for _, entry := range archive.File {
		if !filepath.IsLocal(entry.Name) {
			t.Fatalf("nonlocal entry: %s", entry.Name)
		}
		data, err := fs.ReadFile(archive, entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(extracted, filepath.FromSlash(entry.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.LoadConfig(filepath.Join(extracted, "playbook.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateExecutionConfig(cfg); err != nil {
		t.Fatal(err)
	}
	tasks := cfg.Plays[0].Tasks
	paths := []string{
		tasks[0].Args["local_path"].(string),
		tasks[1].Args["local_path"].(string),
	}
	includePath := tasks[2].Args["file"].(string)
	if includePath != "tasks/child.yml" {
		t.Fatalf("include path was not made relative: %s", includePath)
	}
	includedYAML, err := os.ReadFile(filepath.Join(extracted, includePath))
	if err != nil {
		t.Fatal(err)
	}
	var child []config.Task
	if err := yaml.Unmarshal(includedYAML, &child); err != nil {
		t.Fatal(err)
	}
	paths = append(paths, filepath.Join(filepath.Dir(includePath), child[0].Args["local_path"].(string)))
	for i, portable := range paths {
		if !filepath.IsLocal(portable) {
			t.Fatalf("task contains a nonportable path: %s", portable)
		}
		data, err := os.ReadFile(filepath.Join(extracted, filepath.FromSlash(portable)))
		want := []string{"workspace payload", "external payload", "external payload"}[i]
		if err != nil || string(data) != want {
			t.Fatalf("task does not resolve to the exported file: %s (%v)", portable, err)
		}
	}
	saved, err := client.GetProject(id)
	if err != nil || saved.Config != playbook {
		t.Fatalf("export modified the saved project: %v", err)
	}
}

func TestRecursiveUploadBundleRoundTripAndJumpCredentials(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	workspace := client.Store().DataDir()
	for _, dir := range []string{"dist/empty", "dist/.git"} {
		if err := os.MkdirAll(filepath.Join(workspace, filepath.FromSlash(dir)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, contents := range map[string]string{
		"dist/payload.txt": "exported",
		"dist/.git/config": "excluded metadata",
		"dist/preview.log": "excluded log",
	} {
		if err := os.WriteFile(filepath.Join(workspace, filepath.FromSlash(name)), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id, err := client.CreateProject(&Project{Name: "Recursive upload", Config: `global:
  proxy_jump:
    - ip: jump.example.test
      user: ops
      password: fixture-jump-password
      key_path: /private/fixture-key
      key_passphrase: fixture-key-passphrase
servers: [{ip: app.example.test}]
tasks:
  - type: transfer_file
    args: {local_path: dist, remote_path: /tmp/drop, recursive: true, exclude: ['*.log', '.git']}
`})
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := client.WriteProjectBundle(&archive, id, false); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "recursive.zip")
	if err := os.WriteFile(filename, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	project, err := client.ImportProject(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fixture-jump-password", "fixture-key-passphrase", "/private/fixture-key"} {
		if strings.Contains(project.Config, secret) {
			t.Fatal("SSH secret was included in portable bundle")
		}
	}
	if !strings.Contains(project.Config, "jump.example.test") {
		t.Fatal("portable bundle lost SSH jump endpoint")
	}
	data, err := os.ReadFile(filepath.Join(project.BundleDirectory, "dist", "payload.txt"))
	if err != nil || string(data) != "exported" {
		t.Fatal("recursive upload bundle lost payload", err)
	}
	if info, err := os.Stat(filepath.Join(project.BundleDirectory, "dist", "empty")); err != nil || !info.IsDir() {
		t.Fatal("recursive upload bundle lost empty directory", err)
	}
	for _, excluded := range []string{".git", "preview.log"} {
		if _, err := os.Stat(filepath.Join(project.BundleDirectory, "dist", excluded)); !os.IsNotExist(err) {
			t.Fatal("recursive upload bundle included excluded file", err)
		}
	}
}

func TestWriteProjectBundleWithIncludeRoleAnsiblePathsAndPrivateTasks(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	shared := client.Store().DataDir()
	for name, contents := range map[string]string{
		// 共享工作区内的角色，使用 include_role(tasks_from/handlers_from/vars_from) 与角色内 Ansible 相对路径
		"roles/dyn/tasks/custom.yml":         "- type: include_tasks\n  args: {file: nested/step.yml}\n- type: include_vars\n  args: {file: extra.yml}\n",
		"roles/dyn/tasks/nested/step.yml":    "- type: template\n  args: {src: templates/dyn.j2, dest: /tmp/dyn.conf}\n",
		"roles/dyn/handlers/custom_h.yml":    "- name: dyn handler\n  type: template\n  args: {src: templates/handler.j2, dest: /tmp/h.conf}\n",
		"roles/dyn/vars/custom_v.yml":        "dyn_val: ok\n",
		"roles/dyn/vars/extra.yml":           "extra_val: yes\n",
		"roles/dyn/templates/dyn.j2":         "dyn={{ dyn_val }}\n",
		"roles/dyn/templates/handler.j2":     "handler\n",
		"tasks/shared_step.yml":              "- type: set_fact\n  args: {step_src: shared}\n",
		"tasks/shared_only_include.yml":      "- type: set_fact\n  args: {shared_only: true}\n",
	} {
		path := filepath.Join(shared, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}

	id, err := client.CreateProject(&Project{Name: "include_role export", Config: `
servers: [{ip: localhost, connection: local}]
plays:
  - hosts: all
    tasks:
      - type: include_role
        args:
          name: dyn
          tasks_from: custom
          handlers_from: custom_h
          vars_from: custom_v
      - type: include_tasks
        args: {file: tasks/shared_step.yml}
      - type: include_tasks
        args: {file: tasks/shared_only_include.yml}
`})
	if err != nil {
		t.Fatal(err)
	}

	// 在项目私有目录放置 tasks/shared_step.yml（覆盖共享）与 tasks/extra_priv.yml（未显式引用也应打包）
	privDir := client.Store().ProjectRolesDir(id)
	for name, contents := range map[string]string{
		"tasks/shared_step.yml": "- type: set_fact\n  args: {step_src: private}\n",
		"tasks/extra_priv.yml":  "- type: debug\n  args: {msg: extra}\n",
	} {
		path := filepath.Join(privDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var buf bytes.Buffer
	if err := client.WriteProjectBundle(&buf, id, false); err != nil {
		t.Fatalf("WriteProjectBundle failed: %v", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string]string)
	for _, f := range archive.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[f.Name] = string(data)
	}

	for _, want := range []string{
		"roles/dyn/tasks/custom.yml",
		"roles/dyn/tasks/nested/step.yml",
		"roles/dyn/handlers/custom_h.yml",
		"roles/dyn/vars/custom_v.yml",
		"roles/dyn/vars/extra.yml",
		"roles/dyn/templates/dyn.j2",
		"roles/dyn/templates/handler.j2",
		"tasks/shared_step.yml",
		"tasks/shared_only_include.yml",
		"tasks/extra_priv.yml",
	} {
		if _, ok := entries[want]; !ok {
			t.Fatalf("expected bundle entry %q, missing from archive", want)
		}
	}
	if !strings.Contains(entries["tasks/shared_step.yml"], "private") {
		t.Fatalf("expected private tasks/shared_step.yml to take precedence over shared, got %q", entries["tasks/shared_step.yml"])
	}
}
