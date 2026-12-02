package sdk

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestWorkspaceBackupRestoresDataAndManagedFiles(t *testing.T) {
	const passphrase = "workspace-test-passphrase"
	const sshPassword = "workspace-backup-ssh-fixture"
	const projectConfig = "plays: [{hosts: lab, tasks: [{type: debug, args: {msg: restored}}]}]"
	ctx := context.Background()
	data, assets, result := t.TempDir(), t.TempDir(), t.TempDir()
	source, err := New(data)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := source.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: assets, DefaultUser: "fixture"}); err != nil {
		t.Fatal(err)
	}
	group, err := source.CreateGroup(&Group{Name: "lab", Vars: `{"site":"test"}`})
	if err != nil {
		t.Fatal(err)
	}
	credential, err := source.Inventory().CreateSSHCredential(SSHCredentialInput{Name: "shared", User: "operator", Method: "password", Password: sshPassword})
	if err != nil {
		t.Fatal(err)
	}
	host, err := source.CreateHost(&Host{Name: "fixture host", IP: "127.0.0.1", Port: 22, Groups: []int64{group}, AuthMode: "credential", CredentialID: credential})
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Inventory().SaveSSHProxy(host, SSHProxyInput{Protocol: "socks5", Address: "localhost:1080", Username: "proxy", Password: "fixture-proxy"}); err != nil {
		t.Fatal(err)
	}
	terminalPreset := TerminalPreset{ID: "test", Name: "Prompt fixture", Command: "fixture", Steps: []TerminalStep{{Prompt: "Password:", Secret: true, Timeout: 15}}}
	if err := source.SaveTerminalPresets([]TerminalPreset{terminalPreset}); err != nil {
		t.Fatal(err)
	}
	terminalPreset.Steps[0].Reply = "secret-replies-must-not-be-stored"
	if err := source.SaveTerminalPresets([]TerminalPreset{terminalPreset}); err == nil {
		t.Fatal("saved a secret reply in a terminal preset")
	}
	commands, err := source.GetQuickCommands()
	if err != nil || len(commands) < 15 {
		t.Fatalf("default quick commands unavailable: %v", err)
	}
	custom := QuickCommand{ID: "scoped", Name: "Inspect", Command: "df -h\nfree -h", Category: "custom",
		TerminalScope: TerminalScope{ScopeType: "group", ScopeID: group}, ExecMode: "insert", RiskLevel: "confirm", Pinned: true}
	if err := source.SaveQuickCommands(append(commands, custom)); err != nil {
		t.Fatal(err)
	}
	rule := AutoRespondRule{ID: "credential-rule", Name: "Fixture prompt", Pattern: "Password:",
		TerminalScope: TerminalScope{ScopeType: "host", ScopeID: host}, ActionType: "send_secret", SecretRef: credential,
		OneShot: true, Enabled: true, AppendEnter: true, CooldownMS: 3000}
	if err := source.SaveAutoRespondRules([]AutoRespondRule{rule}); err != nil {
		t.Fatal(err)
	}
	macro := TerminalMacro{
		ID:            "bastion-login",
		Name:          "Bastion Login",
		TerminalScope: TerminalScope{ScopeType: "host", ScopeID: host},
		Shortcut:      "Alt+Shift+1",
		RunOnConnect:  true,
		Enabled:       true,
		Steps: []TerminalMacroStep{
			{ID: "s1", Expect: "Username:", ActionType: "send_text", SendText: "ops", AppendEnter: true, TimeoutSec: 10},
			{ID: "s2", Expect: "Password:", ActionType: "send_secret", SecretRef: credential, AppendEnter: true, TimeoutSec: 10},
		},
	}
	if err := source.SaveTerminalMacros([]TerminalMacro{macro}); err != nil {
		t.Fatal(err)
	}
	export, err := source.ExportQuickCommandsJSON()
	if err != nil || strings.Contains(export, "secret_ref") || strings.Contains(export, sshPassword) {
		t.Fatalf("command export exposed response credentials or failed: %v", err)
	}
	if imported, err := source.ImportQuickCommandsJSON(export); err != nil || len(imported) != len(commands)+1 {
		t.Fatalf("command import did not deduplicate: %v", err)
	}

	bundle := "project-bundles/bundle-test/roles/local/tasks/main.yml"
	project, _, err := source.Store().CreateImportedProject("Example project", projectConfig, "bundle-test")
	if err != nil {
		t.Fatal(err)
	}
	plugin := installSample(t, source, "json-config")
	approval := []extension.TextRoots{{
		Target: extension.Target{Address: "example.test", Port: 22, User: "ops"},
		Roots:  map[string]string{"fixture": "/home/ops/fixture"},
	}}
	if err := source.ApprovePlugin(plugin.Manifest.ID, plugin.Digest, approval); err != nil {
		t.Fatal(err)
	}
	unapproved := installSample(t, source, "service-status")
	const roleTasks = "roles/shared/tasks/main.yaml"
	const roleVars = "roles/shared/vars/main.yml"
	roleID, err := source.CreateRole(&Role{Name: "shared", TasksPath: filepath.Join(assets, roleTasks), VarsPath: filepath.Join(assets, roleVars)})
	if err != nil {
		t.Fatal(err)
	}
	writeFile := func(base, name, content string, mode os.FileMode) {
		t.Helper()
		filename := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(data, bundle, "bundle role fixture", 0600)
	if err := source.ChangeProjectPlugin(project, plugin.Manifest.ID, "", plugin.Digest); err != nil {
		t.Fatal(err)
	}
	writeFile(assets, roleTasks, "public role tasks fixture", 0600)
	writeFile(assets, roleVars, "public role vars fixture", 0600)
	writeFile(assets, "projects/example.yml", projectConfig, 0600)
	writeFile(assets, "files/install.sh", "workspace script fixture", 0700)
	writeFile(data, "executions/fixture.log", "saved output\n", 0600)
	writeFile(data, "terminal-logs/fixture.log", "terminal recording\n", 0600)
	writeFile(data, "plugins/cache/.install-in-progress/plugin.yaml", "incomplete package", 0600)
	writeFile(data, "web-audit.jsonl", "local-only audit fixture", 0600)
	writeFile(assets, "outside-key", "private key kept outside managed directories", 0600)
	now := time.Now()
	run, err := source.Store().CreateExecution(&store.Execution{ProjectID: project, StartedAt: now, Status: "running", LogPath: filepath.Join(data, "executions/fixture.log")})
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(result, "workspace.fkbackup")
	if err := source.WriteWorkspaceBackup(ctx, backup, passphrase); err != nil {
		t.Fatal(err)
	}
	writeFile(assets, roleTasks, "modified after backup", 0600)
	ciphertext, err := os.ReadFile(backup)
	if err != nil || !bytes.HasPrefix(ciphertext, []byte("age-encryption.org/v1\n")) ||
		bytes.Contains(ciphertext, []byte(sshPassword)) || bytes.Contains(ciphertext, []byte("workspace script fixture")) {
		t.Fatal("workspace backup was not encrypted", err)
	}
	if _, err := RestoreWorkspaceBackup(ctx, backup, result, "incorrect-passphrase"); err == nil {
		t.Fatal("incorrect passphrase unlocked the backup")
	}
	if entries, err := os.ReadDir(result); err != nil || len(entries) != 1 {
		t.Fatal("failed restore left workspace files", err)
	}
	path, err := RestoreWorkspaceBackup(ctx, backup, result, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	restoredCommands, err := restored.GetQuickCommands()
	if err != nil || len(restoredCommands) != len(commands)+1 || !restoredCommands[len(commands)].Pinned ||
		restoredCommands[len(commands)].Command != custom.Command {
		t.Fatalf("restored quick commands did not match: %v", err)
	}
	restoredRules, err := restored.ActiveTerminalResponses(host)
	if err != nil || len(restoredRules) != 1 || restoredRules[0] != rule {
		t.Fatalf("restored auto-response rule did not match: %v", err)
	}
	if resolved, err := restored.TerminalResponseSecret(host, credential); err != nil || resolved != sshPassword {
		t.Fatalf("restored credential reference failed: %v", err)
	}
	restoredMacros, err := restored.ActiveTerminalMacros(host)
	if err != nil || len(restoredMacros) != 1 || restoredMacros[0].Name != macro.Name || len(restoredMacros[0].Steps) != 2 {
		t.Fatalf("restored terminal macros did not match: %v", err)
	}
	if resolved, err := restored.TerminalMacroSecret(credential); err != nil || resolved != sshPassword {
		t.Fatalf("restored macro credential failed: %v", err)
	}

	if saved, err := restored.GetHost(host); err != nil || saved.Name != "fixture host" || saved.CredentialID != credential || !slices.Equal(saved.Groups, []int64{group}) {
		t.Fatal("host links were not restored", err)
	}
	if saved, err := restored.GetGroup(group); err != nil || saved.Name != "lab" || saved.Vars != `{"site":"test"}` {
		t.Fatal("group was not restored", err)
	}
	if saved, err := restored.Store().GetSSHCredential(credential); err != nil || saved.Password != sshPassword {
		t.Fatal("shared credential was not restored", err)
	}
	if saved, err := restored.Store().GetSSHProxy(host); err != nil || saved.Protocol != "socks5" || saved.Password != "fixture-proxy" {
		t.Fatal("SSH proxy configuration was not restored", err)
	}
	if presets, err := restored.GetTerminalPresets(); err != nil || len(presets) != 1 || len(presets[0].Steps) != 1 ||
		!presets[0].Steps[0].Secret || presets[0].Steps[0].Reply != "" {
		t.Fatal("terminal preset was not restored without its secret reply", err)
	}
	if saved, err := restored.GetProject(project); err != nil || saved.Config != projectConfig ||
		saved.BundleDirectory != filepath.Join(path, "project-bundles", "bundle-test") {
		t.Fatal("project was not restored", err)
	}
	if config, err := restored.GetGlobalConfig(); err != nil || config.WorkspaceDir != filepath.Join(path, "workspace") {
		t.Fatal("workspace asset directory was not rebased", err)
	}
	savedRole, err := restored.GetRole(roleID)
	if err != nil || savedRole.TasksPath != filepath.Join(path, "workspace", roleTasks) ||
		savedRole.VarsPath != filepath.Join(path, "workspace", roleVars) {
		t.Fatalf("restored role paths were not rebased: %+v, %v", savedRole, err)
	}
	pluginState, err := restored.PluginManagement()
	if err != nil || len(pluginState.Plugins) != 2 || len(pluginState.Projects) != 1 ||
		pluginState.Projects[0].Pins[plugin.Manifest.ID].Digest != plugin.Digest {
		t.Fatalf("restored plugin state mismatch: %+v, %v", pluginState, err)
	}
	for _, item := range pluginState.Plugins {
		switch item.Info.SHA256 {
		case plugin.Digest:
			if item.Approval == nil || len(item.Approval.TextRoots) != 1 ||
				item.Approval.TextRoots[0].Target != approval[0].Target ||
				item.Approval.TextRoots[0].Roots["fixture"] != approval[0].Roots["fixture"] {
				t.Fatalf("plugin approval scope changed: %+v", item.Approval)
			}
		case unapproved.Digest:
			if item.Approval != nil {
				t.Fatal("previously unapproved plugin gained an approval")
			}
		default:
			t.Fatalf("unexpected plugin package: %s", item.Info.SHA256)
		}
	}
	for name, content := range map[string]string{
		bundle: "bundle role fixture", "workspace/files/install.sh": "workspace script fixture",
		"workspace/" + roleTasks: "public role tasks fixture", "workspace/" + roleVars: "public role vars fixture",
		"workspace/projects/example.yml": projectConfig, "terminal-logs/fixture.log": "terminal recording\n",
	} {
		if actual, err := os.ReadFile(filepath.Join(path, name)); err != nil || string(actual) != content {
			t.Fatalf("missing restored file %s: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(path, "workspace", "files", "install.sh")); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("restored workspace script lost execute permission", err)
	}
	for _, name := range []string{"web-audit.jsonl", "workspace/outside-key", "plugins/cache/.install-in-progress", "plugins/packages.lck", "plugins/trust.json.lck"} {
		if _, err := os.Stat(filepath.Join(path, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected file in restored workspace %s: %v", name, err)
		}
	}
	if saved, err := restored.Executions().GetExecution(ctx, run); err != nil || saved.Status != "interrupted" {
		t.Fatal("snapshot showed an old run as running", err)
	}
	if log, err := restored.Executions().ReadLog(ctx, run); err != nil || log != "saved output\n" {
		t.Fatal("execution log was not rebased", err)
	}
}

func TestWorkspaceRestoreLegacyRolePaths(t *testing.T) {
	ctx := context.Background()
	sourceDir, result := t.TempDir(), t.TempDir()
	source, err := New(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := source.CreateRole(&Role{Name: "renamed-legacy", TasksPath: `C:\old\roles\legacy\tasks\main.yaml`, VarsPath: "/old/roles/legacy/vars/main.yml"})
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}

	const passphrase = "legacy-test-passphrase"
	file, err := os.Create(filepath.Join(result, "legacy.fkbackup"))
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	recipient.SetWorkFactor(10)
	sealed, err := age.Encrypt(file, recipient)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(sealed)
	entries := map[string][]byte{"roles/legacy/tasks/main.yaml": []byte("legacy tasks\n")}
	for _, name := range []string{"fleetkite.db", "credentials.key"} {
		entries[name], err = os.ReadFile(filepath.Join(sourceDir, name))
		if err != nil {
			t.Fatal(err)
		}
	}
	writeEntry := func(name string, payload []byte) {
		t.Helper()
		if err := archive.WriteHeader(&tar.Header{Name: name, Size: int64(len(payload)), Mode: 0600}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry(backupManifestName, []byte(`{"version":1}`))
	for name, contents := range entries {
		writeEntry(name, contents)
	}
	for _, closer := range []interface{ Close() error }{archive, sealed, file} {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	dest, err := RestoreWorkspaceBackup(ctx, file.Name(), result, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := New(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	role, err := restored.GetRole(id)
	if err != nil || role.TasksPath != filepath.Join(dest, "roles", "legacy", "tasks", "main.yaml") || role.VarsPath != "" {
		t.Fatalf("legacy role was not safely relocated: %+v, %v", role, err)
	}
}

func TestWorkspaceRestoreRejectsUnsafeArchiveEntries(t *testing.T) {
	for _, entry := range []tar.Header{
		{Name: "files/../../outside", Typeflag: tar.TypeReg},
		{Name: "files/link", Typeflag: tar.TypeSymlink, Linkname: "/tmp"},
		{Name: "web-audit.jsonl", Typeflag: tar.TypeReg},
	} {
		t.Run(strings.ReplaceAll(entry.Name, "/", "_"), func(t *testing.T) {
			var data bytes.Buffer
			writer := tar.NewWriter(&data)
			if err := writer.WriteHeader(&entry); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := unpackWorkspaceBackup(context.Background(), t.TempDir(), tar.NewReader(&data), backupManifest{}); err == nil {
				t.Fatal("accepted unsafe archive entry")
			}
		})
	}
}
