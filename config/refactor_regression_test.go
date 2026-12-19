package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func taskNames(tasks []Task) []string {
	names := make([]string, len(tasks))
	for i, task := range tasks {
		names[i] = task.Name
	}
	return names
}

func TestConfigRefactor_EntryDifferences(t *testing.T) {
	yamlText := `
servers:
  - ip: 10.0.0.[1-2]
tasks:
  - name: top-task
    type: shell
    args: {command: echo hi}
handlers:
  - name: top-handler
    type: shell
    args: {command: echo notify}
`

	// ParseInlineDocument 不执行默认值填充、目标展开或敏感配置装配，但生成带 Handlers 的 Default Play。
	inlineCfg, err := ParseInlineDocument(yamlText)
	if err != nil {
		t.Fatalf("ParseInlineDocument failed: %v", err)
	}
	if inlineCfg.Concurrency != 0 {
		t.Fatalf("inline config should not set default concurrency, got %d", inlineCfg.Concurrency)
	}
	if inlineCfg.Global.StrictHostKeyCheck != nil || inlineCfg.Global.TransferSecurity != nil ||
		inlineCfg.Global.InventoryScript != nil || inlineCfg.Global.ConnectionPool != nil {
		t.Fatal("inline config should not apply default security pointers")
	}
	if len(inlineCfg.Servers) != 1 || inlineCfg.Servers[0].IP != "10.0.0.[1-2]" {
		t.Fatalf("inline config should not expand IP range, got %+v", inlineCfg.Servers)
	}
	if len(inlineCfg.Plays) != 1 || inlineCfg.Plays[0].Name != "Default Play" {
		t.Fatalf("inline config should create Default Play, got %+v", inlineCfg.Plays)
	}
	if !slices.Equal(taskNames(inlineCfg.Plays[0].Handlers), []string{"top-handler"}) {
		t.Fatalf("inline Default Play handlers mismatch: %v", taskNames(inlineCfg.Plays[0].Handlers))
	}

	// LoadConfigFromYAML 经 processConfig 装配默认值与展开主机，并把顶层 Handlers 合并到 Default Play。
	fullCfg, err := LoadConfigFromYAML(yamlText)
	if err != nil {
		t.Fatalf("LoadConfigFromYAML failed: %v", err)
	}
	if fullCfg.Concurrency != 5 {
		t.Fatalf("expected default concurrency 5, got %d", fullCfg.Concurrency)
	}
	if len(fullCfg.Servers) != 2 || fullCfg.Servers[0].IP != "10.0.0.1" || fullCfg.Servers[1].IP != "10.0.0.2" {
		t.Fatalf("expected expanded servers, got %+v", fullCfg.Servers)
	}
	if len(fullCfg.Plays) != 1 || fullCfg.Plays[0].Name != "Default Play" {
		t.Fatalf("expected Default Play, got %+v", fullCfg.Plays)
	}
	if !slices.Equal(taskNames(fullCfg.Plays[0].Handlers), []string{"top-handler"}) {
		t.Fatalf("full Default Play handlers mismatch: %v", taskNames(fullCfg.Plays[0].Handlers))
	}
}

func TestConfigRefactor_RoleAndHandlerOrderAndErrors(t *testing.T) {
	baseDir := t.TempDir()
	for _, spec := range []struct {
		name    string
		task    string
		handler string
	}{
		{"top1", "t1", "h-top1"},
		{"top2", "t2", "h-top2"},
		{"play1", "p1", "h-play1"},
		{"play2", "p2", "h-play2"},
	} {
		roleDir := filepath.Join(baseDir, "roles", spec.name)
		writeTestFile(t, filepath.Join(roleDir, "tasks", "main.yml"),
			"- name: "+spec.task+"\n  type: shell\n  args: {command: echo "+spec.task+"}\n")
		writeTestFile(t, filepath.Join(roleDir, "handlers", "main.yml"),
			"- name: "+spec.handler+"\n  type: shell\n  args: {command: echo "+spec.handler+"}\n")
	}

	playbook := `
roles: [top1, top2]
tasks:
  - name: top-task
    type: shell
    args: {command: echo top}
handlers:
  - name: top-handler
    type: shell
    args: {command: echo top-h}
plays:
  - name: web
    hosts: all
    roles: [play1, play2]
    tasks:
      - name: play-task
        type: shell
        args: {command: echo play}
    handlers:
      - name: play-handler
        type: shell
        args: {command: echo play-h}
`
	cfg, err := LoadConfigWithBase(playbook, baseDir)
	if err != nil {
		t.Fatalf("LoadConfigWithBase failed: %v", err)
	}

	wantTopTasks := []string{"[top1] t1", "[top2] t2", "top-task"}
	if !slices.Equal(taskNames(cfg.Tasks), wantTopTasks) {
		t.Fatalf("top-level tasks order = %v, want %v", taskNames(cfg.Tasks), wantTopTasks)
	}
	wantTopHandlers := []string{"h-top1", "h-top2", "top-handler"}
	if !slices.Equal(taskNames(cfg.Handlers), wantTopHandlers) {
		t.Fatalf("top-level handlers order = %v, want %v", taskNames(cfg.Handlers), wantTopHandlers)
	}
	wantPlayTasks := []string{"[play1] p1", "[play2] p2", "play-task"}
	if !slices.Equal(taskNames(cfg.Plays[0].Tasks), wantPlayTasks) {
		t.Fatalf("play tasks order = %v, want %v", taskNames(cfg.Plays[0].Tasks), wantPlayTasks)
	}
	wantPlayHandlers := []string{"h-play1", "h-play2", "h-top1", "h-top2", "top-handler", "play-handler"}
	if !slices.Equal(taskNames(cfg.Plays[0].Handlers), wantPlayHandlers) {
		t.Fatalf("play handlers order = %v, want %v", taskNames(cfg.Plays[0].Handlers), wantPlayHandlers)
	}

	// 顶层缺失角色错误上下文
	_, err = LoadConfigWithBase("roles: [missing_top]\n", baseDir)
	if err == nil || !strings.Contains(err.Error(), "failed to load role 'missing_top':") {
		t.Fatalf("unexpected top-level missing role error: %v", err)
	}

	// Play 缺失角色错误上下文
	_, err = LoadConfigWithBase("plays:\n  - name: api\n    hosts: all\n    roles: [missing_play]\n", baseDir)
	if err == nil || !strings.Contains(err.Error(), "failed to load role 'missing_play' for play 'api':") {
		t.Fatalf("unexpected play missing role error: %v", err)
	}
}

func TestConfigRefactor_DefaultPointersAreIsolated(t *testing.T) {
	cfg1, err := LoadConfigFromYAML("servers:\n  - ip: 127.0.0.1\n")
	if err != nil {
		t.Fatalf("first LoadConfigFromYAML failed: %v", err)
	}
	cfg2, err := LoadConfigFromYAML("servers:\n  - ip: 127.0.0.1\n")
	if err != nil {
		t.Fatalf("second LoadConfigFromYAML failed: %v", err)
	}

	if cfg1.Global.StrictHostKeyCheck == nil || !*cfg1.Global.StrictHostKeyCheck {
		t.Fatal("expected StrictHostKeyCheck default true")
	}
	if cfg1.Global.TransferSecurity == nil || cfg1.Global.InventoryScript == nil || cfg1.Global.ConnectionPool == nil {
		t.Fatal("expected non-nil default security configs")
	}

	*cfg1.Global.StrictHostKeyCheck = false
	cfg1.Global.TransferSecurity.MaxFileSize = 1
	cfg1.Global.InventoryScript.AllowedDirs[0] = "/mutated"
	cfg1.Global.ConnectionPool.MaxPoolSize = 1

	if !*cfg2.Global.StrictHostKeyCheck {
		t.Fatal("StrictHostKeyCheck pointer shared across configs")
	}
	if cfg2.Global.TransferSecurity.MaxFileSize != 100*1024*1024 {
		t.Fatal("TransferSecurity pointer shared across configs")
	}
	if cfg2.Global.InventoryScript.AllowedDirs[0] != "./" {
		t.Fatal("InventoryScript.AllowedDirs slice shared across configs")
	}
	if cfg2.Global.ConnectionPool.MaxPoolSize != 100 {
		t.Fatal("ConnectionPool pointer shared across configs")
	}
}

func TestConfigRefactor_RelativeBaseDirAndRoleWorkspace(t *testing.T) {
	parent := t.TempDir()
	project := filepath.Join(parent, "proj")
	workspace := filepath.Join(parent, "ws")
	writeTestFile(t, filepath.Join(project, "roles", "demo", "tasks", "main.yml"),
		"- name: from-project\n  type: shell\n  args: {command: echo proj}\n")
	writeTestFile(t, filepath.Join(workspace, "roles", "demo", "tasks", "main.yml"),
		"- name: from-workspace\n  type: shell\n  args: {command: echo ws}\n")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	cfg, err := LoadConfigWithBase("roles: [demo]\n", "proj")
	if err != nil {
		t.Fatalf("LoadConfigWithBase with relative dir failed: %v", err)
	}
	wantAbs, err := filepath.Abs("proj")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseDir != wantAbs {
		t.Fatalf("BaseDir = %q, want %q", cfg.BaseDir, wantAbs)
	}
	if !slices.Equal(taskNames(cfg.Tasks), []string{"[demo] from-project"}) {
		t.Fatalf("unexpected role tasks: %v", taskNames(cfg.Tasks))
	}

	wsCfg, err := LoadConfigWithRoleWorkspace("roles: [demo]\n", "proj", "ws")
	if err != nil {
		t.Fatalf("LoadConfigWithRoleWorkspace failed: %v", err)
	}
	if wsCfg.RoleWorkspace != "ws" || wsCfg.BaseDir != wantAbs {
		t.Fatalf("unexpected dirs: base=%q workspace=%q", wsCfg.BaseDir, wsCfg.RoleWorkspace)
	}
	if !slices.Equal(taskNames(wsCfg.Tasks), []string{"[demo] from-workspace"}) {
		t.Fatalf("workspace role should take precedence, got %v", taskNames(wsCfg.Tasks))
	}

	// 空 configDir 时 BaseDir 为当前工作目录
	cwdCfg, err := LoadConfigFromYAML("servers: []\n")
	if err != nil {
		t.Fatalf("LoadConfigFromYAML failed: %v", err)
	}
	gotCWD, _ := os.Getwd()
	if cwdCfg.BaseDir != gotCWD {
		t.Fatalf("BaseDir for empty configDir = %q, want %q", cwdCfg.BaseDir, gotCWD)
	}
}

func TestConfigRefactor_SensitiveKeysTiming(t *testing.T) {
	// 当 loadGroupAndHostVars 失败时，global.sensitive 不应被提前注册到 plugin。
	badDir := t.TempDir()
	writeTestFile(t, filepath.Join(badDir, "group_vars", "all.yml"), ": [invalid yaml")

	unregisteredKey := "fk_refactor_should_not_register_key"
	unregisteredPattern := "fk_refactor_should_not_register_pat"

	_, err := LoadConfigFromMap(map[string]any{
		"servers": []any{},
	}, badDir, "")
	if err == nil {
		t.Fatal("expected group_vars parse error")
	}

	// 直接构造带 global.sensitive 的 Config 验证 processConfig 在 loadGroupAndHostVars 失败前不会调用 ConfigureSensitiveKeys。
	cfg := &Config{
		Global: GlobalConfig{
			Sensitive: &SensitiveConfig{
				Keywords: []string{unregisteredKey},
				Patterns: []string{unregisteredPattern},
			},
		},
	}
	if _, err := processConfig(cfg, badDir, ""); err == nil {
		t.Fatal("expected processConfig error on bad group_vars")
	}
	if plugin.GetSensitiveKeys()[unregisteredKey] {
		t.Fatalf("sensitive keyword %q was registered before group_vars succeeded", unregisteredKey)
	}
	if slices.Contains(plugin.GetSensitivePatterns(), unregisteredPattern) {
		t.Fatalf("sensitive pattern %q was registered before group_vars succeeded", unregisteredPattern)
	}

	// 正常流程完成后，global.sensitive 应生效。
	goodDir := t.TempDir()
	registeredKey := "fk_refactor_registered_key"
	registeredPattern := "fk_refactor_registered_pat"
	goodCfg := &Config{
		Global: GlobalConfig{
			Sensitive: &SensitiveConfig{
				Keywords: []string{registeredKey},
				Patterns: []string{registeredPattern},
			},
		},
	}
	if _, err := processConfig(goodCfg, goodDir, ""); err != nil {
		t.Fatalf("processConfig failed: %v", err)
	}
	if !plugin.GetSensitiveKeys()[registeredKey] {
		t.Fatalf("expected sensitive keyword %q to be registered", registeredKey)
	}
	if !slices.Contains(plugin.GetSensitivePatterns(), registeredPattern) {
		t.Fatalf("expected sensitive pattern %q to be registered", registeredPattern)
	}
}
