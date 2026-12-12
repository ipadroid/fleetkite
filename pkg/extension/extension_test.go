package extension

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

func TestInstallLocksAndTrustByDigest(t *testing.T) {
	source := Directory(filepath.Join("..", "..", "examples", "plugins", "test-text-file"))
	store := Store(t.TempDir())
	original, err := store.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "sample.zip")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, data := range original.files {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	offline, err := store.Install(Archive(archive))
	if err != nil || offline.Digest != original.Digest {
		t.Fatalf("offline identity differs: %s %v", offline.Digest, err)
	}

	dir := t.TempDir()
	if err := PinProject(dir, original); err != nil {
		t.Fatal(err)
	}
	lock, err := ReadLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(lock, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(lock, true); err == nil {
		t.Fatal("an installed package must not be executed before approval")
	}
	roots := []TextRoots{{Target: Target{"example.test", 22, "ops"}, Roots: map[string]string{"test": "/var/tmp/fleetkite-test"}}}
	if err := store.Approve(original, roots); err != nil {
		t.Fatal(err)
	}
	session, err := store.Resolve(lock, true)
	if err != nil {
		t.Fatal(err)
	}

	changed := t.TempDir()
	for name, data := range original.files {
		if name == original.Manifest.Runtime.Entry {
			data = append(append([]byte(nil), data...), []byte("\n// updated content\n")...)
		}
		if err := os.WriteFile(filepath.Join(changed, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	next, err := store.Install(Directory(changed))
	if err != nil || next.Digest == original.Digest {
		t.Fatalf("install updated content: %v", err)
	}
	if err := PinProject(dir, next); err != nil {
		t.Fatal(err)
	}
	lock, err = ReadLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(lock, true); err == nil {
		t.Fatal("approval from an earlier digest transferred to a changed package")
	}
	suggested, err := store.SuggestedRoots(next)
	if err != nil || len(suggested) != 1 || suggested[0].Roots["test"] != roots[0].Roots["test"] {
		t.Fatalf("historical roots missing: %#v %v", suggested, err)
	}
	if session[original.Manifest.ID].Bundle.Digest != original.Digest {
		t.Fatal("re-pinning mutated the running snapshot")
	}
	if err := os.WriteFile(filepath.Join(store.cacheDirectory(next.Digest), next.Manifest.Runtime.Entry), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(lock, false); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("tampering was not rejected: %v", err)
	}
}

type testHost struct {
	facts    int
	services int
	err      error
}

func (h *testHost) Facts(ctx context.Context) (HostFacts, error) {
	h.facts++
	return HostFacts{OSID: "rocky"}, ctx.Err()
}
func (h *testHost) ServiceStatus(ctx context.Context, unit string) (ServiceStatus, error) {
	h.services++
	if h.err != nil {
		return ServiceStatus{}, h.err
	}
	return ServiceStatus{Unit: unit, Exists: true}, ctx.Err()
}
func (*testHost) EnsureText(context.Context, TextRequest) (TextOutcome, error) {
	panic("unexpected file access")
}

func runtimeFixture(t *testing.T, script string, permissions ...string) Selected {
	t.Helper()
	return runtimeVersionFixture(t, APIVersion, script, permissions...)
}

func runtimeVersionFixture(t *testing.T, apiVersion, script string, permissions ...string) Selected {
	t.Helper()
	raw := "apiVersion: " + apiVersion + "\nkind: Plugin\nid: demo/unit\nversion: 1.0.0\ntitle: Demo\ndescription: Fixture\nruntime: {type: goja, entry: index.js}\nargsSchema: {type: object, additionalProperties: false}\nexamples: [{name: Example, args: {}}]\n"
	raw += "permissions: [" + strings.Join(permissions, ", ") + "]\n"
	bundle, err := verify(map[string][]byte{manifestName: []byte(raw), "index.js": []byte(script)})
	if err != nil {
		t.Fatal(err)
	}
	return Selected{Bundle: bundle, Approval: Approval{Grants: permissions}}
}

func TestGojaErrorsBoundaryAndOptionalFacts(t *testing.T) {
	host := &testHost{}
	for _, key := range []string{"status", "msg", "diff"} {
		fixture := runtimeFixture(t, "module.exports = () => ({ data: { "+key+": 'reserved' } });")
		_, err := (Goja{}).Execute(t.Context(), fixture, Invocation{}, host)
		if err == nil || !strings.Contains(err.Error(), "reserved key "+key) {
			t.Fatalf("invalid output %s was accepted: %v", key, err)
		}
	}
	fail := runtimeFixture(t, "module.exports = () => { throw new Error('business failure'); };")
	_, err := (Goja{}).Execute(t.Context(), fail, Invocation{}, host)
	var business *ScriptError
	if !errors.As(err, &business) {
		t.Fatalf("business failure lost: %v", err)
	}
	core := errors.New("core failure")
	host.err = core
	caught := runtimeFixture(t, "module.exports = h => { try {h.service.status('demo.service')} catch (_) {} return {}; };", ServiceStatusPermission)
	_, err = (Goja{}).Execute(t.Context(), caught, Invocation{}, host)
	if !errors.Is(err, core) || host.services != 1 {
		t.Fatalf("caught Core failure escaped enforcement: %v", err)
	}
	if host.facts != 0 {
		t.Fatal("facts collected without a declared permission")
	}
	facts := runtimeFixture(t, "module.exports = h => ({ data: { distro: h.facts.osId, frozen: Object.isFrozen(h.facts) } });", FactsRead)
	result, err := (Goja{}).Execute(t.Context(), facts, Invocation{}, host)
	if err != nil || result.Data["distro"] != "rocky" || result.Data["frozen"] != true || host.facts != 1 {
		t.Fatalf("facts not injected as a read-only snapshot: %#v %v", result, err)
	}
	facts.Approval.Grants = nil
	if _, err := (Goja{}).Execute(t.Context(), facts, Invocation{}, host); err == nil || host.facts != 1 {
		t.Fatal("facts called without approval")
	}
}

func TestGojaStopsRunawayAndRecursion(t *testing.T) {
	deadline, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	forever := runtimeFixture(t, "module.exports = () => { while (true) {} };")
	_, err := (Goja{}).Execute(deadline, forever, Invocation{}, &testHost{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("runaway exceeded request deadline: %v", err)
	}
	recurse := runtimeFixture(t, "module.exports = function rec() { rec(); };")
	if _, err := (Goja{}).Execute(t.Context(), recurse, Invocation{}, &testHost{}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "stack") {
		t.Fatalf("recursive script should hit stack limit: %v", err)
	}
}

func TestGojaValidatesDirectExecution(t *testing.T) {
	selected := runtimeFixture(t, "module.exports = () => ({data: {host_operations: []}});", FactsRead)
	host := &testHost{}
	wrongRuntime := selected
	wrongRuntime.Bundle.Manifest.Runtime.Type = WasmRuntimeType
	if _, err := (Goja{}).Execute(t.Context(), wrongRuntime, Invocation{}, host); err == nil || !strings.Contains(err.Error(), "expected a goja plugin") {
		t.Fatalf("accepted another runtime: %v", err)
	}
	if _, err := (Goja{}).Execute(t.Context(), selected, Invocation{Args: map[string]any{"unexpected": true}}, host); err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Fatalf("accepted an argument outside the schema: %v", err)
	}
	if host.facts != 0 {
		t.Fatalf("collected facts before validation: %d calls", host.facts)
	}
	out, err := (Goja{}).Execute(t.Context(), selected, Invocation{}, host)
	if _, ok := out.Data["host_operations"].([]any); err != nil || !ok {
		t.Fatalf("v1 host_operations was not preserved: %+v, %v", out, err)
	}
}

func TestGojaHostCallBudget(t *testing.T) {
	for _, api := range []string{APIVersion, APIVersion15} {
		t.Run(api, func(t *testing.T) {
			prefix := ""
			prefixCalls := 1 // Eager facts snapshot.
			if api == APIVersion15 {
				prefix = "h.sleep(0); std.codec.base64.encode('demo');"
				prefixCalls += 2
			}
			serviceCalls := protocol.MaxHostCalls - prefixCalls
			for _, extra := range []bool{false, true, false} {
				suffix := ""
				if extra {
					suffix = "try { h.service.status('demo.service'); } catch (_) {}"
				}
				script := fmt.Sprintf(`module.exports = h => {
					%s
					for (let i = 0; i < %d; i++) h.service.status('demo.service');
					%s
					return {message: 'done'};
				};`, prefix, serviceCalls, suffix)
				selected := runtimeVersionFixture(t, api, script, FactsRead, ServiceStatusPermission)
				host := &testHost{}
				out, err := (Goja{}).Execute(t.Context(), selected, Invocation{}, host)
				if extra {
					if err == nil || !strings.Contains(err.Error(), "Host call budget") {
						t.Fatalf("caught budget error escaped enforcement: %v", err)
					}
				} else if err != nil || out.Message != "done" {
					t.Fatalf("execution at the budget failed: %+v, %v", out, err)
				}
				if host.facts != 1 || host.services != serviceCalls {
					t.Fatalf("wrong Host call counts: facts=%d, service=%d", host.facts, host.services)
				}
			}
		})
	}
}

func TestSchemaDomainRejectsUnsafeIntegers(t *testing.T) {
	bundle := runtimeFixture(t, "module.exports = () => ({});").Bundle
	err := bundle.Validate(map[string]any{"serial": int64(9007199254740993)})
	if err == nil || !strings.Contains(err.Error(), "safe range") {
		t.Fatalf("unsafe integer was accepted: %v", err)
	}
}

func TestSaveWithProjectPinsRollsBackOnFailedProjectSave(t *testing.T) {
	dir := t.TempDir()
	original := Pin{Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	if err := SetProjectPin(dir, "acme/existing", "", &original); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("save failed")
	pins := map[string]Pin{"acme/new": {Version: "1.1.0", Digest: strings.Repeat("b", 64)}}
	if err := SaveWithProjectPins(dir, pins, func() error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("expected project save error, got %v", err)
	}
	lock, err := ReadLock(dir)
	if err != nil || len(lock.Plugins) != 1 || lock.Plugins["acme/existing"] != original {
		t.Fatalf("unexpected lock after failure: %+v, %v", lock, err)
	}
}

func TestResolverCapturesProjectPins(t *testing.T) {
	store := Store(t.TempDir())
	fixture := runtimeFixture(t, "module.exports = () => ({});")
	bundle, err := store.Install(fixtureSource(fixture.Bundle.files))
	if err != nil {
		t.Fatal(err)
	}
	id := bundle.Manifest.ID
	lock := ProjectLock{Version: 1, Plugins: map[string]Pin{id: {Version: bundle.Manifest.Version, Digest: bundle.Digest}}}
	resolver := store.NewResolver(lock, false)
	delete(lock.Plugins, id)
	lock.Plugins["acme/new"] = Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
	if selected, err := resolver.Resolve(id); err != nil || selected.Bundle.Digest != bundle.Digest {
		t.Fatalf("resolver lost the original pin: %v", err)
	}
	if _, err := resolver.Resolve("acme/new"); err == nil || !strings.Contains(err.Error(), "has no pin") {
		t.Fatalf("resolver saw a pin added after creation: %v", err)
	}
}

func TestProjectLockRejectsInvalidPinWrites(t *testing.T) {
	dir := t.TempDir()
	id := "acme/existing"
	pin := Pin{Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	if err := SetProjectPin(dir, id, "", &pin); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(dir, LockName)
	original, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		write func() error
	}{
		{"invalid ID", func() error {
			return SetProjectPin(dir, "Invalid", "", &pin)
		}},
		{"invalid version", func() error {
			return SetProjectPin(dir, id, pin.Digest, &Pin{Version: "latest", Digest: pin.Digest})
		}},
		{"invalid digest", func() error {
			bundle := runtimeFixture(t, "module.exports = () => ({});").Bundle
			bundle.Digest = "not-a-digest"
			return PinProject(dir, bundle)
		}},
		{"invalid first-use pin", func() error {
			return SaveWithProjectPins(dir, map[string]Pin{"acme/new": {}}, func() error {
				t.Error("project save called with invalid pins")
				return nil
			})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.write(); err == nil || !strings.Contains(err.Error(), "invalid pin") {
				t.Fatalf("expected invalid pin error, got %v", err)
			}
			current, err := os.ReadFile(filename)
			if err != nil || !bytes.Equal(current, original) {
				t.Fatalf("invalid write changed the project lock: %s, %v", current, err)
			}
		})
	}
}
