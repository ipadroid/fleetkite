package sdk

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

const auditPinsHeader = `plays:
  - hosts: all
    gather_facts: false
    tasks:
`

func auditPinsTask(id, name string, enabled bool) string {
	enabledLine := ""
	if !enabled {
		enabledLine = ", enabled: false"
	}
	return "      - name: " + name + "\n" +
		"        type: " + id + "\n" +
		"        args: {unit: nginx.service}\n" +
		"        audit: {id: " + name + ", severity: medium, pass_when: \"result.exists && result.activeState == 'active'\"" + enabledLine + "}\n"
}

func auditPinsInstall(t *testing.T, store extension.Store, version string, approve bool) extension.VerifiedBundle {
	t.Helper()
	return auditPinsInstallAs(t, store, "fleetkite/service-status", version, approve)
}

func auditPinsInstallAs(t *testing.T, store extension.Store, id, version string, approve bool) extension.VerifiedBundle {
	t.Helper()
	example := filepath.Join("..", "examples", "plugins", "service-status")
	manifest, err := os.ReadFile(filepath.Join(example, "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(example, "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	manifest = []byte(strings.Replace(string(manifest), "version: 0.1.0", "version: "+version, 1))
	if id != "fleetkite/service-status" {
		manifest = []byte(strings.Replace(string(manifest), "id: fleetkite/service-status", "id: "+id, 1))
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{"manifest.yaml": manifest, "index.js": script} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	bundle, err := store.Install(extension.Directory(dir))
	if err != nil {
		t.Fatal(err)
	}
	if approve {
		if err := store.Approve(bundle, nil); err != nil {
			t.Fatal(err)
		}
	}
	return bundle
}

func auditPinsPin(bundle extension.VerifiedBundle) extension.Pin {
	return extension.Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
}

func auditPinsLock(pin extension.Pin, id string) extension.ProjectLock {
	return extension.ProjectLock{Version: 1, Plugins: map[string]extension.Pin{id: pin}}
}

func auditPinsStoreFiles(t *testing.T, store extension.Store) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(string(store), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestPrepareAuditPlanExampleLifecycle(t *testing.T) {
	const id = "fleetkite/service-status"
	source := auditPinsHeader + auditPinsTask(id, "nginx", true)
	store := extension.Store(t.TempDir())
	bundle := auditPinsInstall(t, store, "0.1.0", false)
	lock := auditPinsLock(auditPinsPin(bundle), id)

	if prepared, pins, err := prepareAuditPlan(source, store, extension.ProjectLock{}, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("missing pin and approval accepted: %v, %v", prepared, pins)
	}
	if prepared, pins, err := prepareAuditPlan(source, store, lock, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("unapproved plugin accepted: %v, %v", prepared, pins)
	}
	if err := store.Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}
	beforeFiles := auditPinsStoreFiles(t, store)
	lockBefore := maps.Clone(lock.Plugins)
	choices := map[string]string{id: bundle.Digest}
	choicesBefore := maps.Clone(choices)
	prepared, pins, err := prepareAuditPlan(source, store, lock, choices)
	if err != nil || prepared == nil {
		t.Fatalf("approved pin rejected: %v", err)
	}
	if len(pins) != 1 || pins[id] != auditPinsPin(bundle) {
		t.Fatalf("unexpected pins: %#v", pins)
	}
	if !maps.Equal(lock.Plugins, lockBefore) || !maps.Equal(choices, choicesBefore) {
		t.Fatal("inputs were modified")
	}
	afterFiles := auditPinsStoreFiles(t, store)
	if !maps.Equal(beforeFiles, afterFiles) {
		t.Fatal("prepare wrote files")
	}
	delete(pins, id)
	if _, ok := lock.Plugins[id]; !ok {
		t.Fatal("returned pins aliased the input lock")
	}

	if err := store.Revoke(bundle); err != nil {
		t.Fatal(err)
	}
	if prepared, pins, err := prepareAuditPlan(source, store, lock, choices); prepared != nil || pins != nil || err == nil {
		t.Fatalf("revoked approval accepted: %v, %v", prepared, pins)
	}
	if err := store.Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}

	disabled := auditPinsHeader + auditPinsTask(id, "disabled_nginx", false)
	if prepared, pins, err := prepareAuditPlan(disabled, store, lock, nil); err != nil || prepared == nil || len(pins) != 1 {
		t.Fatalf("disabled external check was not pinned: %v, %#v", err, pins)
	}
	if err := store.Revoke(bundle); err != nil {
		t.Fatal(err)
	}
	if prepared, pins, err := prepareAuditPlan(disabled, store, lock, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("disabled external check bypassed approval: %v, %v", prepared, pins)
	}
}

func TestPrepareAuditPlanOldNewLocksAndDuplicates(t *testing.T) {
	const id = "fleetkite/service-status"
	const other = "other/plugin"
	source := auditPinsHeader +
		auditPinsTask(id, "first", true) +
		auditPinsTask(id, "second", false) +
		auditPinsTask(id, "third", true)
	store := extension.Store(t.TempDir())
	v1 := auditPinsInstall(t, store, "0.1.0", true)
	v2 := auditPinsInstall(t, store, "0.2.0", true)
	oldLock := auditPinsLock(auditPinsPin(v1), id)
	oldLock.Plugins[other] = extension.Pin{Version: "9.9.9", Digest: strings.Repeat("a", 64)}

	prepared, pins, err := prepareAuditPlan(source, store, oldLock, nil)
	if err != nil || prepared == nil {
		t.Fatalf("existing pin failed: %v", err)
	}
	if len(pins) != 1 || pins[id] != auditPinsPin(v1) {
		t.Fatalf("existing pin changed or unrelated pin included: %#v", pins)
	}
	if _, ok := oldLock.Plugins[other]; !ok || oldLock.Plugins[id] != auditPinsPin(v1) {
		t.Fatal("old lock modified")
	}

	if prepared, pins, err := prepareAuditPlan(source, store, extension.ProjectLock{}, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("missing lock implicitly selected installed plugin: %v, %v", prepared, pins)
	}

	prepared, pins, err = prepareAuditPlan(source, store, extension.ProjectLock{}, map[string]string{id: v2.Digest})
	if err != nil || prepared == nil || len(pins) != 1 || pins[id] != auditPinsPin(v2) {
		t.Fatalf("new exact choice failed: %v, %#v", err, pins)
	}

	if prepared, pins, err := prepareAuditPlan(source, store, oldLock, map[string]string{id: v2.Digest}); prepared != nil || pins != nil || err == nil {
		t.Fatalf("existing pin switched implicitly: %v, %#v", err, pins)
	}
	prepared, pins, err = prepareAuditPlan(source, store, oldLock, map[string]string{id: v1.Digest})
	if err != nil || prepared == nil || len(pins) != 1 || pins[id] != auditPinsPin(v1) {
		t.Fatalf("matching existing choice failed: %v, %#v", err, pins)
	}

	newerOnly := extension.Store(t.TempDir())
	v2 = auditPinsInstall(t, newerOnly, "0.2.0", true)
	if prepared, pins, err := prepareAuditPlan(source, newerOnly, oldLock, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("missing old package silently switched to new version: %v, %v", prepared, pins)
	}
	if _, _, err := prepareAuditPlan(source, newerOnly, extension.ProjectLock{}, map[string]string{id: v2.Digest}); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareAuditPlanChoicesValidationAndIsolation(t *testing.T) {
	const id = "fleetkite/service-status"
	source := auditPinsHeader + auditPinsTask(id, "nginx", true)
	store := extension.Store(t.TempDir())
	bundle := auditPinsInstall(t, store, "0.1.0", true)
	lock := auditPinsLock(auditPinsPin(bundle), id)
	otherBundle := auditPinsInstallAs(t, store, "fleetkite/other-service", "0.1.0", true)

	for name, choices := range map[string]map[string]string{
		"empty":      {id: ""},
		"short":      {id: strings.Repeat("a", 63)},
		"long":       {id: strings.Repeat("a", 65)},
		"uppercase":  {id: strings.ToUpper(bundle.Digest)},
		"prefix":     {id: "sha256:" + bundle.Digest},
		"whitespace": {id: " " + bundle.Digest},
		"nonhex":     {id: strings.Repeat("g", 64)},
		"secret":     {id: "SECRET-DIGEST-VALUE"},
	} {
		t.Run(name, func(t *testing.T) {
			prepared, pins, err := prepareAuditPlan(source, store, lock, choices)
			if prepared != nil || pins != nil || err == nil {
				t.Fatalf("invalid choice accepted: %v, %#v", prepared, pins)
			}
			if strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("choice value leaked: %v", err)
			}
		})
	}

	missingDigest := strings.Repeat("b", 64)
	if prepared, pins, err := prepareAuditPlan(source, store, lock, map[string]string{id: missingDigest}); prepared != nil || pins != nil || err == nil {
		t.Fatalf("uninstalled digest accepted: %v, %#v", prepared, pins)
	}
	if prepared, pins, err := prepareAuditPlan(source, store, lock, map[string]string{id: otherBundle.Digest}); prepared != nil || pins != nil || err == nil {
		t.Fatalf("digest belonging to another plugin accepted: %v, %#v", prepared, pins)
	}
	if prepared, pins, err := prepareAuditPlan(source, store, lock, map[string]string{"SECRET-EXTRA": bundle.Digest}); prepared != nil || pins != nil || err == nil {
		t.Fatalf("extra choice accepted: %v, %#v", prepared, pins)
	} else if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("extra choice key leaked: %v", err)
	}
	if prepared, pins, err := prepareAuditPlan(source, store, lock, map[string]string{"other/plugin": otherBundle.Digest}); prepared != nil || pins != nil || err == nil {
		t.Fatalf("unreferenced choice accepted: %v, %#v", prepared, pins)
	}

	builtinOnly := auditPinsHeader + `      - name: Health
        type: audit_check
        args: {check: system_health}
        audit: {id: health}
`
	prepared, pins, err := prepareAuditPlan(builtinOnly, extension.Store(t.TempDir()), extension.ProjectLock{}, nil)
	if err != nil || prepared == nil || pins == nil || len(pins) != 0 {
		t.Fatalf("builtin-only plan failed: %v, %#v", err, pins)
	}
	if prepared, pins, err := prepareAuditPlan(builtinOnly, extension.Store(t.TempDir()), extension.ProjectLock{}, map[string]string{id: bundle.Digest}); prepared != nil || pins != nil || err == nil {
		t.Fatalf("extra choice on builtin-only plan accepted: %v, %#v", prepared, pins)
	}
}

func TestPrepareAuditPlanSchemaPermissionAndParseErrors(t *testing.T) {
	const id = "fleetkite/service-status"
	store := extension.Store(t.TempDir())
	bundle := auditPinsInstall(t, store, "0.1.0", true)
	lock := auditPinsLock(auditPinsPin(bundle), id)

	badArgs := auditPinsHeader + `      - name: Nginx
        type: fleetkite/service-status
        args: {unit: nginx.service, token: SECRET-ARG-VALUE}
        audit: {id: nginx, severity: medium, pass_when: "true"}
`
	if prepared, pins, err := prepareAuditPlan(badArgs, store, lock, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("schema violation accepted: %v, %#v", prepared, pins)
	} else if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("plan source leaked: %v", err)
	}

	writeStore := extension.Store(t.TempDir())
	writeDir := filepath.Join("..", "examples", "plugins", "test-text-file")
	writeBundle, err := writeStore.Install(extension.Directory(writeDir))
	if err != nil {
		t.Fatal(err)
	}
	roots := []extension.TextRoots{{Target: extension.Target{Address: "host.invalid", Port: 22, User: "ops"}, Roots: map[string]string{"test": "/var/tmp/fleetkite-test"}}}
	if err := writeStore.Approve(writeBundle, roots); err != nil {
		t.Fatal(err)
	}
	writeSource := auditPinsHeader + `      - name: Write
        type: fleetkite/test-text-file
        args: {root: test, path: hello.txt, content: SECRET-CONTENT}
        audit: {id: write, severity: medium, pass_when: "true"}
`
	writeLock := auditPinsLock(auditPinsPin(writeBundle), writeBundle.Manifest.ID)
	if prepared, pins, err := prepareAuditPlan(writeSource, writeStore, writeLock, nil); prepared != nil || pins != nil || err == nil {
		t.Fatalf("out-of-scope permission accepted: %v, %#v", prepared, pins)
	} else if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("permission error leaked source: %v", err)
	}

	for name, source := range map[string]string{
		"invalid yaml": "plays: [SECRET-YAML-VALUE\n",
		"invalid when": strings.Replace(auditPinsTask(id, "nginx", true), "args:", "when: \"host.id == SECRET-WHEN-VALUE\"\n        args:", 1),
	} {
		t.Run(name, func(t *testing.T) {
			prepared, pins, err := prepareAuditPlan(auditPinsHeader+source, store, lock, nil)
			if prepared != nil || pins != nil || err == nil {
				t.Fatalf("invalid plan accepted: %v, %#v", prepared, pins)
			}
			if strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("parse error leaked source: %v", err)
			}
		})
	}
}
