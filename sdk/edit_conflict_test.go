package sdk

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func installEditConflictPlugin(t *testing.T, client *FleetKite, version string) ManagedPlugin {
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

func requireEditConflict(t *testing.T, err error, forbidden ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected edit conflict, got nil")
	}
	if !errors.Is(err, ErrProjectEditConflict) {
		t.Fatalf("expected errors.Is(ErrProjectEditConflict), got %v", err)
	}
	message := err.Error()
	if !strings.Contains(message, "PROJECT_EDIT_CONFLICT") {
		t.Fatalf("conflict message missing fixed marker: %q", message)
	}
	for _, text := range forbidden {
		if text != "" && strings.Contains(message, text) {
			t.Fatalf("conflict message echoed content %q: %q", text, message)
		}
	}
}

func TestUpdateProjectIfCurrentConflictSuccessConcurrencyAndPins(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	v1 := installEditConflictPlugin(t, client, "1.0.0")
	v2 := installEditConflictPlugin(t, client, "1.1.0")
	pluginID := v1.Info.Name

	oldConfig := "plays: [{hosts: all, tasks: [{type: debug, args: {msg: OLD_PLAYBOOK_SECRET}}]}]\n"
	newConfig := "plays: [{hosts: all, tasks: [{type: debug, args: {msg: NEW_PLAYBOOK_SECRET}}]}]\n"
	projectID, err := client.CreateProject(&Project{Name: "conditional", Config: oldConfig})
	if err != nil {
		t.Fatal(err)
	}
	privateDir := client.Store().ProjectRolesDir(projectID)
	lockName := filepath.Join(privateDir, extension.LockName)

	next := &Project{Name: "conditional updated", Config: newConfig}
	err = client.UpdateProjectIfCurrent(projectID, next, map[string]string{pluginID: v1.Info.SHA256}, "STALE_BASE_SECRET")
	requireEditConflict(t, err, oldConfig, newConfig, "OLD_PLAYBOOK_SECRET", "NEW_PLAYBOOK_SECRET")
	if _, err := os.Stat(lockName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflict must not create a plugin lock: %v", err)
	}
	unchanged, err := client.GetProject(projectID)
	if err != nil || unchanged.Name != "conditional" || unchanged.Config != oldConfig {
		t.Fatalf("conflict changed the project: %#v, %v", unchanged, err)
	}

	missingID := projectID + 100000
	err = client.UpdateProjectIfCurrent(missingID, next, map[string]string{pluginID: v1.Info.SHA256}, "")
	requireEditConflict(t, err, oldConfig, newConfig)
	if _, err := os.Stat(client.Store().ProjectRolesDir(missingID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing target conflict created a directory: %v", err)
	}

	if err := client.UpdateProjectIfCurrent(projectID, next, map[string]string{pluginID: v1.Info.SHA256}, oldConfig); err != nil {
		t.Fatalf("matching base save failed: %v", err)
	}
	saved, err := client.GetProject(projectID)
	if err != nil || saved.Name != next.Name || saved.Config != newConfig {
		t.Fatalf("saved project mismatch: %#v, %v", saved, err)
	}
	lock, err := extension.ReadLock(privateDir)
	if err != nil {
		t.Fatal(err)
	}
	if pin := lock.Plugins[pluginID]; pin.Digest != v1.Info.SHA256 || pin.Version != v1.Info.Version {
		t.Fatalf("unexpected project pin: %#v", pin)
	}

	staleConfig := "plays: [{hosts: all, tasks: [{type: debug, args: {msg: STALE_PLAYBOOK_SECRET}}]}]\n"
	err = client.UpdateProjectIfCurrent(projectID, &Project{Name: "stale", Config: staleConfig}, map[string]string{pluginID: v2.Info.SHA256}, oldConfig)
	requireEditConflict(t, err, oldConfig, newConfig, staleConfig, "OLD_PLAYBOOK_SECRET", "STALE_PLAYBOOK_SECRET")
	saved, err = client.GetProject(projectID)
	if err != nil || saved.Config != newConfig {
		t.Fatalf("stale conflict changed the project: %#v, %v", saved, err)
	}
	lock, err = extension.ReadLock(privateDir)
	if err != nil || lock.Plugins[pluginID].Digest != v1.Info.SHA256 {
		t.Fatalf("stale conflict changed the pin: %#v, %v", lock, err)
	}

	if err := client.UpdateProjectIfCurrent(projectID, &Project{Name: "switch pin", Config: staleConfig}, map[string]string{pluginID: v2.Info.SHA256}, newConfig); err == nil {
		t.Fatal("conditional save switched an existing pin")
	}
	saved, err = client.GetProject(projectID)
	if err != nil || saved.Config != newConfig {
		t.Fatalf("pin conflict changed the project: %#v, %v", saved, err)
	}
	lock, err = extension.ReadLock(privateDir)
	if err != nil || lock.Plugins[pluginID].Digest != v1.Info.SHA256 {
		t.Fatalf("pin conflict changed the pin: %#v, %v", lock, err)
	}

	updatedConfig := "plays: [{hosts: all, tasks: [{type: debug, args: {msg: UPDATED_PLAYBOOK_SECRET}}]}]\n"
	if err := client.UpdateProjectIfCurrent(projectID, &Project{Name: "conditional updated", Config: updatedConfig}, map[string]string{pluginID: v1.Info.SHA256}, newConfig); err != nil {
		t.Fatalf("same-pin conditional update failed: %v", err)
	}
	saved, err = client.GetProject(projectID)
	if err != nil || saved.Config != updatedConfig {
		t.Fatalf("same-pin update mismatch: %#v, %v", saved, err)
	}

	const workers = 12
	raceID, err := client.CreateProject(&Project{Name: "concurrent project", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	racePrivateDir := client.Store().ProjectRolesDir(raceID)
	start := make(chan struct{})
	errs := make([]error, workers)
	configs := make([]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		configs[i] = fmt.Sprintf("plays: [{hosts: all, tasks: [{type: debug, args: {msg: winner-%d-secret}}]}]\n", i)
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			errs[index] = client.UpdateProjectIfCurrent(raceID,
				&Project{Name: fmt.Sprintf("winner-%d", index), Config: configs[index]},
				map[string]string{pluginID: v1.Info.SHA256}, "plays: []\n")
		}(i)
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, err := range errs {
		if err == nil {
			if winner != -1 {
				t.Fatalf("multiple concurrent conditional saves succeeded: %d and %d", winner, i)
			}
			winner = i
			continue
		}
		requireEditConflict(t, err, configs[i], "winner-", "PLAYBOOK_SECRET")
	}
	if winner == -1 {
		t.Fatal("no concurrent conditional save succeeded")
	}
	raced, err := client.GetProject(raceID)
	if err != nil || raced.Config != configs[winner] || raced.Name != fmt.Sprintf("winner-%d", winner) {
		t.Fatalf("concurrent winner mismatch: %#v, %v", raced, err)
	}
	raceLock, err := extension.ReadLock(racePrivateDir)
	if err != nil || raceLock.Plugins[pluginID].Digest != v1.Info.SHA256 || len(raceLock.Plugins) != 1 {
		t.Fatalf("unexpected concurrent project pin: %#v, %v", raceLock, err)
	}

	legacyConfig := "plays: [{hosts: all, tasks: [{type: debug, args: {msg: legacy-secret}}]}]\n"
	if err := client.UpdateProject(raceID, &Project{Name: "legacy overwrite", Config: legacyConfig}); err != nil {
		t.Fatalf("old overwrite API regressed: %v", err)
	}
	raced, err = client.GetProject(raceID)
	if err != nil || raced.Config != legacyConfig {
		t.Fatalf("legacy overwrite mismatch: %#v, %v", raced, err)
	}
}

func TestSaveProjectTaskFileIfCurrentSemanticsConflictsPinsAndConcurrency(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	v1 := installEditConflictPlugin(t, client, "1.0.0")
	v2 := installEditConflictPlugin(t, client, "1.1.0")
	pluginID := v1.Info.Name

	wsDir := t.TempDir()
	if err := client.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: wsDir}); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(wsDir, "tasks", "shared.yml")
	oldWorkspace := "- name: OLD_WORKSPACE_SECRET\n  type: debug\n"
	newPrivate := "- name: NEW_PRIVATE_SECRET\n  type: debug\n"
	writeRoleFixture(t, workspacePath, oldWorkspace)

	plainID, err := client.CreateProject(&Project{Name: "conditional plain", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	privateDir := client.Store().ProjectRolesDir(plainID)
	privateTask := filepath.Join(privateDir, "tasks", "shared.yml")
	lockName := filepath.Join(privateDir, extension.LockName)

	err = client.SaveProjectTaskFileIfCurrent(plainID, "tasks/shared.yml", newPrivate,
		map[string]string{pluginID: v1.Info.SHA256}, "STALE_WORKSPACE_SECRET")
	requireEditConflict(t, err, oldWorkspace, newPrivate, "OLD_WORKSPACE_SECRET", "NEW_PRIVATE_SECRET")
	if _, err := os.Stat(privateTask); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflict wrote a private task file: %v", err)
	}
	if _, err := os.Stat(lockName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflict wrote a plugin lock: %v", err)
	}
	if got, err := os.ReadFile(workspacePath); err != nil || string(got) != oldWorkspace {
		t.Fatalf("conflict changed the workspace file: %q, %v", got, err)
	}
	if got, err := client.ReadProjectTaskFile(plainID, "tasks/shared.yml"); err != nil || got != oldWorkspace {
		t.Fatalf("conflict changed readable content: %q, %v", got, err)
	}

	err = client.SaveProjectTaskFileIfCurrent(plainID, "tasks/missing.yml", newPrivate,
		map[string]string{pluginID: v1.Info.SHA256}, "")
	requireEditConflict(t, err, oldWorkspace, newPrivate)
	if _, err := os.Stat(filepath.Join(privateDir, "tasks", "missing.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing target was created: %v", err)
	}
	if _, err := os.Stat(lockName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing target created a plugin lock: %v", err)
	}

	if err := client.SaveProjectTaskFileIfCurrent(plainID, "tasks/shared.yml", newPrivate,
		map[string]string{pluginID: v1.Info.SHA256}, oldWorkspace); err != nil {
		t.Fatalf("workspace-fallback conditional save failed: %v", err)
	}
	if got, err := client.ReadProjectTaskFile(plainID, "tasks/shared.yml"); err != nil || got != newPrivate {
		t.Fatalf("private override mismatch: %q, %v", got, err)
	}
	if got, err := os.ReadFile(workspacePath); err != nil || string(got) != oldWorkspace {
		t.Fatalf("workspace fallback save modified shared file: %q, %v", got, err)
	}
	lock, err := extension.ReadLock(privateDir)
	if err != nil || lock.Plugins[pluginID].Digest != v1.Info.SHA256 || len(lock.Plugins) != 1 {
		t.Fatalf("unexpected private pin: %#v, %v", lock, err)
	}

	third := "- name: THIRD_PRIVATE_SECRET\n  type: debug\n"
	err = client.SaveProjectTaskFileIfCurrent(plainID, "tasks/shared.yml", third,
		map[string]string{pluginID: v2.Info.SHA256}, oldWorkspace)
	requireEditConflict(t, err, oldWorkspace, newPrivate, third, "OLD_WORKSPACE_SECRET", "NEW_PRIVATE_SECRET", "THIRD_PRIVATE_SECRET")
	if got, err := client.ReadProjectTaskFile(plainID, "tasks/shared.yml"); err != nil || got != newPrivate {
		t.Fatalf("stale private conflict changed content: %q, %v", got, err)
	}
	lock, err = extension.ReadLock(privateDir)
	if err != nil || lock.Plugins[pluginID].Digest != v1.Info.SHA256 {
		t.Fatalf("stale private conflict changed the pin: %#v, %v", lock, err)
	}

	updatedPrivate := "- name: UPDATED_PRIVATE_SECRET\n  type: debug\n"
	if err := client.SaveProjectTaskFileIfCurrent(plainID, "tasks/shared.yml", updatedPrivate,
		map[string]string{pluginID: v1.Info.SHA256}, newPrivate); err != nil {
		t.Fatalf("same-pin task update failed: %v", err)
	}
	if got, err := client.ReadProjectTaskFile(plainID, "tasks/shared.yml"); err != nil || got != updatedPrivate {
		t.Fatalf("updated private content mismatch: %q, %v", got, err)
	}

	if err := client.SaveProjectTaskFileIfCurrent(plainID, "tasks/shared.yml", third,
		map[string]string{pluginID: v2.Info.SHA256}, updatedPrivate); err == nil {
		t.Fatal("conditional task save switched an existing pin")
	}
	if got, err := client.ReadProjectTaskFile(plainID, "tasks/shared.yml"); err != nil || got != updatedPrivate {
		t.Fatalf("pin conflict changed task content: %q, %v", got, err)
	}
	lock, err = extension.ReadLock(privateDir)
	if err != nil || lock.Plugins[pluginID].Digest != v1.Info.SHA256 {
		t.Fatalf("pin conflict changed the task pin: %#v, %v", lock, err)
	}

	zipPath := filepath.Join(t.TempDir(), "conditional-bundle.zip")
	oldBundle := "- name: OLD_BUNDLE_SECRET\n  type: debug\n"
	newBundle := "- name: NEW_BUNDLE_SECRET\n  type: debug\n"
	writeImportZip(t, zipPath, []importFixtureFile{
		{name: "playbook.yml", text: "plays:\n  - name: Main\n    hosts: all\n    tasks:\n      - type: include_tasks\n        args:\n          file: tasks/init.yml\n"},
		{name: "tasks/init.yml", text: oldBundle},
	})
	imported, err := client.ImportProject(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	bundleDir, err := client.Store().ProjectBundleDirectory(imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	bundleLockName := filepath.Join(bundleDir, extension.LockName)

	err = client.SaveProjectTaskFileIfCurrent(imported.ID, "tasks/init.yml", newBundle,
		map[string]string{pluginID: v1.Info.SHA256}, "STALE_BUNDLE_SECRET")
	requireEditConflict(t, err, oldBundle, newBundle, "OLD_BUNDLE_SECRET", "NEW_BUNDLE_SECRET")
	if got, err := client.ReadProjectTaskFile(imported.ID, "tasks/init.yml"); err != nil || got != oldBundle {
		t.Fatalf("bundle conflict changed content: %q, %v", got, err)
	}
	if _, err := os.Stat(bundleLockName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bundle conflict created a plugin lock: %v", err)
	}

	err = client.SaveProjectTaskFileIfCurrent(imported.ID, "tasks/missing.yml", newBundle,
		map[string]string{pluginID: v1.Info.SHA256}, "")
	requireEditConflict(t, err, newBundle)
	if _, err := os.Stat(filepath.Join(bundleDir, "tasks", "missing.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bundle missing target was created: %v", err)
	}
	if _, err := os.Stat(bundleLockName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bundle missing target created a lock: %v", err)
	}

	if err := client.SaveProjectTaskFileIfCurrent(imported.ID, "tasks/init.yml", newBundle,
		map[string]string{pluginID: v1.Info.SHA256}, oldBundle); err != nil {
		t.Fatalf("bundle conditional save failed: %v", err)
	}
	if got, err := client.ReadProjectTaskFile(imported.ID, "tasks/init.yml"); err != nil || got != newBundle {
		t.Fatalf("bundle saved content mismatch: %q, %v", got, err)
	}
	bundleLock, err := extension.ReadLock(bundleDir)
	if err != nil || bundleLock.Plugins[pluginID].Digest != v1.Info.SHA256 || len(bundleLock.Plugins) != 1 {
		t.Fatalf("unexpected bundle pin: %#v, %v", bundleLock, err)
	}

	const workers = 10
	start := make(chan struct{})
	errs := make([]error, workers)
	contents := make([]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		contents[i] = fmt.Sprintf("- name: BUNDLE_RACE_%d_SECRET\n  type: debug\n", i)
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			errs[index] = client.SaveProjectTaskFileIfCurrent(imported.ID, "tasks/init.yml", contents[index],
				map[string]string{pluginID: v1.Info.SHA256}, newBundle)
		}(i)
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, err := range errs {
		if err == nil {
			if winner != -1 {
				t.Fatalf("multiple concurrent task saves succeeded: %d and %d", winner, i)
			}
			winner = i
			continue
		}
		requireEditConflict(t, err, contents[i], "BUNDLE_RACE_", "NEW_BUNDLE_SECRET")
	}
	if winner == -1 {
		t.Fatal("no concurrent task save succeeded")
	}
	if got, err := client.ReadProjectTaskFile(imported.ID, "tasks/init.yml"); err != nil || got != contents[winner] {
		t.Fatalf("concurrent task winner mismatch: %q, %v", got, err)
	}
	bundleLock, err = extension.ReadLock(bundleDir)
	if err != nil || bundleLock.Plugins[pluginID].Digest != v1.Info.SHA256 || len(bundleLock.Plugins) != 1 {
		t.Fatalf("concurrent task save changed pins: %#v, %v", bundleLock, err)
	}
}

func TestSaveProjectRoleIfCurrentConflictSuccessBundleAndConcurrency(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	projectID, err := client.CreateProject(&Project{Name: "conditional roles", Config: "plays: []\n"})
	if err != nil {
		t.Fatal(err)
	}
	initial := &ProjectRoleFiles{
		TasksContent:     "- name: OLD_TASKS_SECRET\n  type: debug\n",
		VarsContent:      "old_var: OLD_VARS_SECRET\n",
		HandlersContent:  "- name: OLD_HANDLERS_SECRET\n  type: debug\n",
		TemplatesContent: "OLD_TEMPLATE_SECRET\n",
	}
	if err := client.SaveProjectRole(projectID, "web", true, initial); err != nil {
		t.Fatalf("old role create API regressed: %v", err)
	}
	base, err := client.GetProjectRole(projectID, "web")
	if err != nil || !reflect.DeepEqual(base, initial) {
		t.Fatalf("initial role mismatch: %#v, %v", base, err)
	}

	newFiles := &ProjectRoleFiles{
		TasksContent:     "- name: NEW_TASKS_SECRET\n  type: debug\n",
		VarsContent:      "new_var: NEW_VARS_SECRET\n",
		HandlersContent:  "- name: NEW_HANDLERS_SECRET\n  type: debug\n",
		TemplatesContent: "NEW_TEMPLATE_SECRET\n",
	}
	staleMutations := []func(*ProjectRoleFiles){
		func(f *ProjectRoleFiles) { f.TasksContent += "# stale\n" },
		func(f *ProjectRoleFiles) { f.VarsContent += "# stale\n" },
		func(f *ProjectRoleFiles) { f.HandlersContent += "# stale\n" },
		func(f *ProjectRoleFiles) { f.TemplatesContent += "# stale\n" },
	}
	for index, mutate := range staleMutations {
		stale := *base
		mutate(&stale)
		err := client.SaveProjectRoleIfCurrent(projectID, "web", newFiles, &stale)
		requireEditConflict(t, err, initial.TasksContent, initial.VarsContent, initial.HandlersContent, initial.TemplatesContent,
			newFiles.TasksContent, newFiles.VarsContent, newFiles.HandlersContent, newFiles.TemplatesContent,
			"OLD_TASKS_SECRET", "NEW_TASKS_SECRET", "OLD_VARS_SECRET", "NEW_VARS_SECRET")
		current, err := client.GetProjectRole(projectID, "web")
		if err != nil || !reflect.DeepEqual(current, initial) {
			t.Fatalf("role field mismatch %d changed stored role: %#v, %v", index, current, err)
		}
	}

	err = client.SaveProjectRoleIfCurrent(projectID, "missing", newFiles, base)
	requireEditConflict(t, err, "OLD_TASKS_SECRET", "NEW_TASKS_SECRET")
	err = client.SaveProjectRoleIfCurrent(projectID+100000, "web", newFiles, base)
	requireEditConflict(t, err, "OLD_TASKS_SECRET", "NEW_TASKS_SECRET")

	if err := client.SaveProjectRoleIfCurrent(projectID, "web", newFiles, base); err != nil {
		t.Fatalf("matching role save failed: %v", err)
	}
	current, err := client.GetProjectRole(projectID, "web")
	if err != nil || !reflect.DeepEqual(current, newFiles) {
		t.Fatalf("saved role mismatch: %#v, %v", current, err)
	}

	err = client.SaveProjectRoleIfCurrent(projectID, "web", initial, base)
	requireEditConflict(t, err, "OLD_TASKS_SECRET", "NEW_TASKS_SECRET", "OLD_VARS_SECRET", "NEW_VARS_SECRET")
	current, err = client.GetProjectRole(projectID, "web")
	if err != nil || !reflect.DeepEqual(current, newFiles) {
		t.Fatalf("stale role conflict changed role: %#v, %v", current, err)
	}

	if err := client.SaveProjectRoleIfCurrent(projectID, "web", initial, newFiles); err != nil {
		t.Fatalf("old role overwrite API regressed: %v", err)
	}
	current, err = client.GetProjectRole(projectID, "web")
	if err != nil || !reflect.DeepEqual(current, initial) {
		t.Fatalf("role overwrite mismatch: %#v, %v", current, err)
	}

	zipPath := filepath.Join(t.TempDir(), "conditional-role-bundle.zip")
	writeImportZip(t, zipPath, []importFixtureFile{
		{name: "playbook.yml", text: "plays: [{hosts: all, roles: [existing]}]\n"},
		{name: "roles/existing/tasks/main.yaml", text: "- name: OLD_BUNDLE_ROLE_SECRET\n  type: debug\n"},
		{name: "roles/existing/templates/custom.j2", text: "BUNDLE_ROLE_ASSET_SECRET"},
	})
	imported, err := client.ImportProject(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	bundleBase, err := client.GetProjectRole(imported.ID, "existing")
	if err != nil || bundleBase.TasksContent != "- name: OLD_BUNDLE_ROLE_SECRET\n  type: debug\n" {
		t.Fatalf("read imported bundle role: %#v, %v", bundleBase, err)
	}
	edited := *bundleBase
	edited.TasksContent = "- name: NEW_BUNDLE_ROLE_SECRET\n  type: debug\n"
	staleBundle := *bundleBase
	staleBundle.TasksContent += "# stale\n"
	err = client.SaveProjectRoleIfCurrent(imported.ID, "existing", &edited, &staleBundle)
	requireEditConflict(t, err, "OLD_BUNDLE_ROLE_SECRET", "NEW_BUNDLE_ROLE_SECRET", "BUNDLE_ROLE_ASSET_SECRET")
	if err := client.SaveProjectRoleIfCurrent(imported.ID, "existing", &edited, bundleBase); err != nil {
		t.Fatalf("bundle role conditional save failed: %v", err)
	}
	bundleCurrent, err := client.GetProjectRole(imported.ID, "existing")
	if err != nil || !reflect.DeepEqual(bundleCurrent, &edited) {
		t.Fatalf("bundle role saved mismatch: %#v, %v", bundleCurrent, err)
	}
	rawTasks, err := os.ReadFile(filepath.Join(imported.BundleDirectory, "roles/existing/tasks/main.yaml"))
	if err != nil || string(rawTasks) != edited.TasksContent {
		t.Fatalf("bundle role edit lost main.yaml entry: %q, %v", rawTasks, err)
	}
	asset, err := os.ReadFile(filepath.Join(imported.BundleDirectory, "roles/existing/templates/custom.j2"))
	if err != nil || string(asset) != "BUNDLE_ROLE_ASSET_SECRET" {
		t.Fatalf("bundle role edit lost asset: %q, %v", asset, err)
	}

	raceInitial := &ProjectRoleFiles{TasksContent: "- name: ROLE_RACE_BASE_SECRET\n  type: debug\n"}
	if err := client.SaveProjectRole(projectID, "race", true, raceInitial); err != nil {
		t.Fatal(err)
	}
	raceBase, err := client.GetProjectRole(projectID, "race")
	if err != nil || !reflect.DeepEqual(raceBase, raceInitial) {
		t.Fatalf("race role base mismatch: %#v, %v", raceBase, err)
	}
	const workers = 10
	start := make(chan struct{})
	errs := make([]error, workers)
	tasks := make([]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		tasks[i] = fmt.Sprintf("- name: ROLE_RACE_%d_SECRET\n  type: debug\n", i)
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			files := &ProjectRoleFiles{TasksContent: tasks[index]}
			errs[index] = client.SaveProjectRoleIfCurrent(projectID, "race", files, raceBase)
		}(i)
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, err := range errs {
		if err == nil {
			if winner != -1 {
				t.Fatalf("multiple concurrent role saves succeeded: %d and %d", winner, i)
			}
			winner = i
			continue
		}
		requireEditConflict(t, err, tasks[i], "ROLE_RACE_", "ROLE_RACE_BASE_SECRET")
	}
	if winner == -1 {
		t.Fatal("no concurrent role save succeeded")
	}
	racedRole, err := client.GetProjectRole(projectID, "race")
	if err != nil || racedRole.TasksContent != tasks[winner] || racedRole.VarsContent != "" ||
		racedRole.HandlersContent != "" || racedRole.TemplatesContent != "" {
		t.Fatalf("concurrent role winner mismatch: %#v, %v", racedRole, err)
	}
}
