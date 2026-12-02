package extension

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
