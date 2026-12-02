package sdk

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func installSample(t *testing.T, client *FleetKite, name string) extension.VerifiedBundle {
	t.Helper()
	bundle, err := extension.Store(client.Store().DataDir()).Install(extension.Directory(filepath.Join("..", "examples", "plugins", name)))
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func TestPluginProjectBundleRoundTrip(t *testing.T) {
	source, cleanup := setupTestSDK(t)
	defer cleanup()
	bundle := installSample(t, source, "service-status")
	project, err := source.CreateProject(&Project{Name: "external plugins", Config: `
servers: [{ip: 192.0.2.5, user: ops}]
tasks:
  - name: service
    type: fleetkite/service-status
    args: {unit: demo.service}
`})
	if err != nil {
		t.Fatal(err)
	}
	dir := source.Store().ProjectRolesDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := extension.PinProject(dir, bundle); err != nil {
		t.Fatal(err)
	}
	if err := extension.Store(source.Store().DataDir()).Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}

	var exported bytes.Buffer
	if err := source.WriteProjectBundle(&exported, project, false); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(exported.Bytes()), int64(exported.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range archive.File {
		switch entry.Name {
		case extension.LockName:
			f, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			lock, err := extension.DecodeLock(f)
			f.Close()
			if err != nil || lock.Plugins[bundle.Manifest.ID].Digest != bundle.Digest {
				t.Fatalf("project lock did not survive export: %+v %v", lock, err)
			}
			found = true
		case "playbook.yml", "README.txt":
		default:
			t.Fatalf("unexpected file exported: %s", entry.Name)
		}
	}
	if !found {
		t.Fatal("export is missing project lock")
	}

	destination, closeDestination := setupTestSDK(t)
	defer closeDestination()
	filename := filepath.Join(t.TempDir(), "project.zip")
	if err := os.WriteFile(filename, exported.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	imported, err := destination.ImportProject(filename)
	if err != nil || len(imported.MissingPlugins) != 1 {
		t.Fatalf("import should report the missing package: %+v %v", imported, err)
	}
	installSample(t, destination, "service-status")
	catalogue, err := destination.ProjectPlugins(imported.ID)
	if err != nil || len(catalogue.Missing) != 0 || len(catalogue.Plugins) != 1 || catalogue.Plugins[0].SHA256 != bundle.Digest {
		t.Fatalf("project metadata not resolved after install: %+v %v", catalogue, err)
	}
	if id, err := destination.Runner().StartWithOptions(t.Context(), imported.ID, ExecutionOptions{CheckMode: true, Queue: true}, nil); id != 0 ||
		err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("preflight must reject the used unapproved plugin before queueing: id=%d err=%v", id, err)
	}
	if records, err := destination.Executions().ListExecutions(t.Context(), imported.ID, 1); err != nil || len(records) != 0 {
		t.Fatalf("preflight rejection should not create a run: %v, %v", records, err)
	}
	if err := destination.Runner().Execute(t.Context(), imported.ID, nil); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("project unexpectedly inherited local trust: %v", err)
	}
	records, err := destination.Executions().ListExecutions(t.Context(), imported.ID, 1)
	if err != nil || len(records) != 1 {
		t.Fatalf("expected a recorded approval failure: %v, %v", records, err)
	}
	var summary ExecutionSummary
	if err := json.Unmarshal([]byte(records[0].Summary), &summary); err != nil {
		t.Fatal(err)
	}
	if records[0].Status != "failed" || summary.Result == nil || summary.Result.TotalServers != 0 ||
		!strings.Contains(summary.FailureReason, "not approved") {
		t.Fatalf("audit should identify the approval failure before any host is attempted: %+v", summary)
	}
	log, err := destination.Executions().ReadLog(t.Context(), records[0].ID)
	if err != nil || !strings.Contains(log, "inventory candidates") ||
		!strings.Contains(log, "before selecting or connecting to hosts") || !strings.Contains(log, "not approved") {
		t.Fatalf("execution log missing the approval failure: %s, %v", log, err)
	}
}

func TestUnusedPluginPinDoesNotBlockExecution(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	bundle := installSample(t, client, "service-status")
	id, err := client.CreateProject(&Project{Name: "unused plugin fixture", Config: `
servers: [{ip: localhost, connection: local}]
tasks:
  - type: debug
    args: {msg: fixture}
`})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(id, bundle.Manifest.ID, "", bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if err := client.Runner().Execute(t.Context(), id, nil); err != nil {
		t.Fatalf("an installed, unapproved but unused pin blocked execution: %v", err)
	}
	packages := extension.Store(client.Store().DataDir())
	if err := packages.Uninstall(bundle.Manifest.ID, bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if err := client.Runner().Execute(t.Context(), id, nil); err != nil {
		t.Fatalf("a missing but unused package blocked execution: %v", err)
	}
}

func TestDynamicIncludeReportsPluginApprovalWhenReached(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	bundle := installSample(t, client, "service-status")
	host, port, _, _ := sdkReviewSSH(t)
	id, err := client.CreateProject(&Project{Name: "dynamic plugin fixture", Config: fmt.Sprintf(`
global: {strict_host_key_check: false}
servers: [{ip: %s, port: %d, user: fixture, password: fixture-auth}]
vars: {fragment: included.yml}
tasks:
  - type: include_tasks
    args: {file: "{{ fragment }}"}
`, host, port)})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(id, bundle.Manifest.ID, "", bundle.Digest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(client.Store().DataDir(), "included.yml"),
		[]byte("- name: included plugin\n  type: fleetkite/service-status\n  args: {unit: demo.service}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Runner().Execute(t.Context(), id, nil); err == nil {
		t.Fatal("a dynamically included plugin executed without approval")
	}
	records, err := client.Executions().ListExecutions(t.Context(), id, 1)
	if err != nil || len(records) != 1 {
		t.Fatalf("expected a run for the dynamic include: %v, %v", records, err)
	}
	log, err := client.Executions().ReadLog(t.Context(), records[0].ID)
	if err != nil || !strings.Contains(log, "included plugin") || !strings.Contains(log, "not approved") ||
		strings.Contains(log, "before selecting or connecting to hosts") {
		t.Fatalf("expected a runtime task approval failure: %s, %v", log, err)
	}
}

// The OrbStack fixture is opt-in and uses dedicated hosts and credentials.
func TestPluginOrbStackProject(t *testing.T) {
	fixture := os.Getenv("FLEETKITE_PLUGIN_TEST_PROJECT")
	if fixture == "" {
		t.Skip("set FLEETKITE_PLUGIN_TEST_PROJECT and FLEETKITE_PLUGIN_TEST_ROOTS for real SSH")
	}
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	project, err := client.ImportProject(fixture)
	if err != nil || len(project.MissingPlugins) != 2 {
		t.Fatalf("expected both dependencies on clean import: %+v %v", project, err)
	}
	rootsFile, err := os.Open(os.Getenv("FLEETKITE_PLUGIN_TEST_ROOTS"))
	if err != nil {
		t.Fatal(err)
	}
	defer rootsFile.Close()
	roots, err := extension.DecodeRoots(rootsFile)
	if err != nil {
		t.Fatal(err)
	}
	store := extension.Store(client.Store().DataDir())
	if err := store.Approve(installSample(t, client, "service-status"), nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(installSample(t, client, "test-text-file"), roots); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var predictions []Progress
	record := func(p Progress) {
		if p.Diff != "" {
			mu.Lock()
			predictions = append(predictions, p)
			mu.Unlock()
		}
	}
	options := ExecutionOptions{CheckMode: true, DiffMode: true}
	if err := client.Runner().ExecuteWithOptions(t.Context(), project.ID, options, record); err != nil {
		t.Fatal(err)
	}
	if len(predictions) != len(roots) {
		t.Fatalf("expected a diff per host, got %d", len(predictions))
	}
	for _, progress := range predictions {
		if progress.Status != "changed" || !strings.Contains(progress.Diff, "+FleetKite plugin regression") {
			t.Fatalf("bad preview: %+v", progress)
		}
	}
	if os.Getenv("FLEETKITE_PLUGIN_TEST_WRITE") == "1" {
		for _, phase := range []struct {
			action  string
			applied string
			changed int
		}{{"create", "true", len(roots)}, {"unchanged", "false", 0}} {
			config := strings.Replace(project.Config, "expected_action: create", "expected_action: "+phase.action, 1)
			config = strings.Replace(config, "expected_applied: false", "expected_applied: "+phase.applied, 1)
			updated := *project
			updated.Config = config
			if err := client.UpdateProject(project.ID, &updated); err != nil {
				t.Fatal(err)
			}
			predictions = nil
			if err := client.Runner().ExecuteWithOptions(t.Context(), project.ID, ExecutionOptions{DiffMode: true}, record); err != nil {
				t.Fatal(err)
			}
			if len(predictions) != phase.changed {
				t.Fatalf("%s: expected %d diffs, got %d", phase.action, phase.changed, len(predictions))
			}
		}
	}
	var exported bytes.Buffer
	if err := client.WriteProjectBundle(&exported, project.ID, false); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(exported.Bytes()), int64(exported.Len()))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := reader.Open(extension.LockName)
	if err != nil {
		t.Fatal(err)
	}
	pins, err := extension.DecodeLock(lock)
	lock.Close()
	if err != nil || len(pins.Plugins) != 2 {
		t.Fatalf("exported locks: %+v %v", pins, err)
	}
	if output := os.Getenv("FLEETKITE_PLUGIN_TEST_EXPORT"); output != "" {
		file, err := os.Create(output)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(file, &exported)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagePluginLifecycle(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	source := filepath.Join("..", "examples", "plugins", "json-config")
	first, err := client.InstallPlugin(source)
	if err != nil {
		t.Fatal(err)
	}
	id, digest := first.Info.Name, first.Info.SHA256
	if err := client.ApprovePlugin(id, digest, nil); err == nil {
		t.Fatal("approved a writing plugin without a directory range")
	}
	roots := []extension.TextRoots{{
		Target: extension.Target{Address: "example.test", Port: 22, User: "ops"},
		Roots:  map[string]string{"test": "/home/ops/fleetkite-tests"},
	}}
	if err := client.ApprovePlugin(id, digest, roots); err != nil {
		t.Fatal(err)
	}
	project, err := client.CreateProject(&Project{Name: "operations"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(project, id, "", digest); err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(project, id, "", digest); err == nil {
		t.Fatal("stale project dependency edit was accepted")
	}
	if err := client.UninstallPlugin(id, digest); err == nil || !strings.Contains(err.Error(), "operations") {
		t.Fatalf("pinned package uninstall was not blocked: %v", err)
	}
	state, err := client.PluginManagement()
	if err != nil || len(state.Plugins) != 1 || len(state.Projects) != 1 ||
		state.Plugins[0].Approval == nil || state.Projects[0].Pins[id].Digest != digest {
		t.Fatalf("unexpected management state: %+v, %v", state, err)
	}
	if suggested, err := client.PluginSuggestedRoots(id, digest); err != nil || len(suggested) != 1 || suggested[0].Roots["test"] != roots[0].Roots["test"] {
		t.Fatalf("missing saved approval range: %+v, %v", suggested, err)
	}
	if err := client.RevokePlugin(id, digest); err != nil {
		t.Fatal(err)
	}
	if after, err := client.PluginManagement(); err != nil || after.Plugins[0].Approval != nil {
		t.Fatalf("revocation was not reflected: %+v, %v", after, err)
	}
	if err := client.ApprovePlugin(id, digest, roots); err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(project, id, digest, ""); err != nil {
		t.Fatal(err)
	}
	if err := client.UninstallPlugin(id, digest); err != nil {
		t.Fatal(err)
	}
	if after, err := client.PluginManagement(); err != nil || len(after.Plugins) != 0 || len(after.Projects[0].Pins) != 0 {
		t.Fatalf("uninstall was not reflected: %+v, %v", after, err)
	}
	if _, err := client.InstallPlugin(source); err != nil {
		t.Fatal(err)
	}
	if after, err := client.PluginManagement(); err != nil || len(after.Plugins) != 1 || after.Plugins[0].Approval != nil {
		t.Fatalf("reinstall unexpectedly restored the removed approval: %+v, %v", after, err)
	}
}

func TestProjectFirstUsePinsAndUpgradeCandidates(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	install := func(version string) ManagedPlugin {
		t.Helper()
		source := filepath.Join("..", "examples", "plugins", "service-health")
		dir := t.TempDir()
		for _, name := range []string{"index.js", "manifest.yaml"} {
			data, err := os.ReadFile(filepath.Join(source, name))
			if err != nil {
				t.Fatal(err)
			}
			if name == "manifest.yaml" {
				data = []byte(strings.Replace(string(data), "version: 0.1.0", "version: "+version, 1))
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		item, err := client.InstallPlugin(dir)
		if err != nil || item.Info.Version != version {
			t.Fatalf("install %s: %#v, %v", version, item, err)
		}
		return item
	}
	old, next := install("1.9.0"), install("1.10.0")
	id := old.Info.Name
	production, err := client.CreateProject(&Project{Name: "production"})
	if err != nil {
		t.Fatal(err)
	}
	staging, err := client.CreateProject(&Project{Name: "staging"})
	if err != nil {
		t.Fatal(err)
	}
	catalogue, err := client.ProjectPlugins(production)
	if err != nil || len(catalogue.Available) != 2 || catalogue.Available[0].SHA256 != next.Info.SHA256 {
		t.Fatalf("first use must recommend the higher SemVer: %#v, %v", catalogue, err)
	}
	saved := &Project{Name: "production", Config: "tasks: [{type: fleetkite/service-health}]"}
	if err := client.UpdateProjectWithPluginPins(production, saved, map[string]string{id: old.Info.SHA256}); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateProjectWithPluginPins(staging, &Project{Name: "staging", Config: saved.Config}, map[string]string{id: next.Info.SHA256}); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateProjectWithPluginPins(production, &Project{Name: "unexpected"}, map[string]string{id: next.Info.SHA256}); err == nil {
		t.Fatal("editing a task switched an existing pin")
	}
	project, err := client.GetProject(production)
	if err != nil || project.Name != saved.Name || project.Config != saved.Config {
		t.Fatalf("conflict unexpectedly changed the playbook: %#v, %v", project, err)
	}
	catalogue, err = client.ProjectPlugins(production)
	if err != nil || len(catalogue.Available) != 0 || len(catalogue.Plugins) != 1 || catalogue.Plugins[0].SHA256 != old.Info.SHA256 {
		t.Fatalf("subsequent tasks must use the project pin: %#v, %v", catalogue, err)
	}
	state, err := client.PluginManagement()
	if err != nil || len(state.Plugins) != 2 || len(state.Plugins[0].UpgradeProjects) != 1 ||
		state.Plugins[0].UpgradeProjects[0] != production || len(state.Plugins[1].UpgradeProjects) != 0 {
		t.Fatalf("upgrade should target only projects using older versions: %#v, %v", state, err)
	}
	if err := client.ChangeProjectPlugin(production, id, old.Info.SHA256, next.Info.SHA256); err != nil {
		t.Fatal(err)
	}
	if err := client.UninstallPlugin(id, old.Info.SHA256); err != nil {
		t.Fatal(err)
	}
}

func TestPluginTaskDraftReportsInvalidNestedArgument(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	plugin, err := client.InstallPlugin(filepath.Join("..", "examples", "plugins", "service-health"))
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"checks": []any{"nginx.service"}}
	issues, err := client.ValidatePluginTask(plugin.Info.Name, plugin.Info.SHA256, args)
	if err != nil || len(issues) != 1 || issues[0].Path != "/checks/0" || !strings.Contains(issues[0].Message, "expected object") {
		t.Fatalf("invalid array item should identify its location: %+v %v", issues, err)
	}
	example := plugin.Info.Manifest.Examples[0].Args
	if issues, err = client.ValidatePluginTask(plugin.Info.Name, plugin.Info.SHA256, example); err != nil || len(issues) != 0 {
		t.Fatalf("usage example should pass task validation: %+v %v", issues, err)
	}
}

func TestPluginApprovalInventoryUsesEffectiveSSHAndSnapshotsGroups(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	if err := client.UpdateGlobalConfig(&GlobalConfig{DefaultUser: "workspace-ops", DefaultPort: 2222}); err != nil {
		t.Fatal(err)
	}
	group, err := client.CreateGroup(&Group{Name: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	credential, err := client.Inventory().CreateSSHCredential(SSHCredentialInput{
		Name: "shared", User: "credential-ops", Method: "password", Password: "fixture-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	host, err := client.CreateHost(&Host{
		Name: "QA", IP: "qa.example.test", Groups: []int64{group}, AuthMode: "credential", CredentialID: credential,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreateHost(&Host{IP: "workspace.example.test", Groups: []int64{group}, AuthMode: "global"}); err != nil {
		t.Fatal(err)
	}
	targets, err := client.PluginApprovalTargets()
	if err != nil || len(targets.Hosts) != 2 || len(targets.Groups) != 1 || targets.Groups[0].ID != group {
		t.Fatalf("unexpected approval inventory: %+v, %v", targets, err)
	}
	roots := make([]extension.TextRoots, 0, 2)
	for _, asset := range targets.Hosts {
		expected := "workspace-ops"
		if asset.ID == host {
			expected = "credential-ops"
		}
		if asset.Issue != "" || len(asset.Groups) != 1 || asset.Groups[0] != group || asset.Target.User != expected ||
			asset.Target.Port != 2222 {
			t.Fatalf("incorrect effective SSH target: %+v", asset)
		}
		roots = append(roots, extension.TextRoots{Target: asset.Target, Roots: map[string]string{"test": "/tmp/fleetkite-tests"}})
	}
	bundle := installSample(t, client, "test-text-file")
	if err := client.ApprovePlugin(bundle.Manifest.ID, bundle.Digest, roots); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreateHost(&Host{IP: "added-later.example.test", Groups: []int64{group}, AuthMode: "global"}); err != nil {
		t.Fatal(err)
	}
	approval, err := client.PluginSuggestedRoots(bundle.Manifest.ID, bundle.Digest)
	if err != nil || len(approval) != 2 {
		t.Fatalf("editing a group widened a stored approval: %+v, %v", approval, err)
	}
	for _, entry := range approval {
		if entry.Target.Address == "added-later.example.test" {
			t.Fatal("new group member inherited write approval")
		}
	}
}

func TestSignedPluginPublisherExposureAndIndependentApproval(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	pub, priv, err := extension.GenerateSigningKeypair()
	if err != nil {
		t.Fatal(err)
	}
	expectedPublisher := extension.PublisherFingerprint(pub)

	zipPath := filepath.Join(t.TempDir(), "signed-service-status.zip")
	signed, err := extension.WriteSignedArchive(extension.Directory(filepath.Join("..", "examples", "plugins", "service-status")), zipPath, priv)
	if err != nil {
		t.Fatal(err)
	}

	installed, err := client.InstallPlugin(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if installed.Info.Publisher != expectedPublisher || installed.Info.SHA256 != signed.Digest {
		t.Fatalf("InstallPlugin did not expose verified publisher: %+v", installed.Info)
	}

	mgmt, err := client.PluginManagement()
	if err != nil || len(mgmt.Plugins) != 1 || mgmt.Plugins[0].Info.Publisher != expectedPublisher || mgmt.Plugins[0].Approval != nil {
		t.Fatalf("PluginManagement mismatch for unapproved signed plugin: %+v %v", mgmt, err)
	}

	id, err := client.CreateProject(&Project{Name: "signed-plugin-test", Config: `
servers: [{ip: 192.0.2.10, user: ops}]
tasks:
  - name: check service
    type: fleetkite/service-status
    args: {unit: demo.service}
`})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(id, signed.Manifest.ID, "", signed.Digest); err != nil {
		t.Fatal(err)
	}
	catalogue, err := client.ProjectPlugins(id)
	if err != nil || len(catalogue.Plugins) != 1 || catalogue.Plugins[0].Publisher != expectedPublisher {
		t.Fatalf("ProjectPlugins did not expose publisher: %+v %v", catalogue, err)
	}

	// 即使签名有效，未经本机审批仍必须拒绝执行与预检
	if _, err := client.Runner().StartWithOptions(t.Context(), id, ExecutionOptions{CheckMode: true, Queue: true}, nil); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("signed unapproved plugin passed preflight: %v", err)
	}
	if err := client.Runner().Execute(t.Context(), id, nil); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("signed unapproved plugin executed without approval: %v", err)
	}

	// 显式批准后可以进入正常执行（本机审批仍独立记录）
	if err := client.ApprovePlugin(signed.Manifest.ID, signed.Digest, nil); err != nil {
		t.Fatal(err)
	}
	after, err := client.PluginManagement()
	if err != nil || after.Plugins[0].Approval == nil || after.Plugins[0].Info.Publisher != expectedPublisher {
		t.Fatalf("unexpected state after explicit approval: %+v %v", after, err)
	}
}

func TestIncludeRoleReportsPluginApprovalWhenReached(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	bundle := installSample(t, client, "service-status")
	host, port, _, _ := sdkReviewSSH(t)
	id, err := client.CreateProject(&Project{Name: "include_role plugin fixture", Config: fmt.Sprintf(`
global: {strict_host_key_check: false}
servers: [{ip: %s, port: %d, user: fixture, password: fixture-auth}]
plays:
  - name: dynamic role plugin
    hosts: all
    gather_facts: false
    tasks:
      - type: include_role
        args: {name: extrole}
`, host, port)})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ChangeProjectPlugin(id, bundle.Manifest.ID, "", bundle.Digest); err != nil {
		t.Fatal(err)
	}
	roleDir := filepath.Join(client.Store().ProjectRolesDir(id), "roles", "extrole", "tasks")
	if err := os.MkdirAll(roleDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roleDir, "main.yml"),
		[]byte("- name: role external plugin\n  type: fleetkite/service-status\n  args: {unit: demo.service}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Runner().Execute(t.Context(), id, nil); err == nil {
		t.Fatal("an unapproved plugin inside include_role executed without approval")
	}
	records, err := client.Executions().ListExecutions(t.Context(), id, 1)
	if err != nil || len(records) != 1 {
		t.Fatalf("expected an execution record: %v, %v", records, err)
	}
	log, err := client.Executions().ReadLog(t.Context(), records[0].ID)
	if err != nil || !strings.Contains(log, "role external plugin") || !strings.Contains(log, "not approved") ||
		strings.Contains(log, "before selecting or connecting to hosts") {
		t.Fatalf("expected runtime task approval failure inside include_role: %s, %v", log, err)
	}
}
