package auditruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

type statusHost struct {
	status extension.ServiceStatus
	err    error
	units  []string
}

func (h *statusHost) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, errors.New("unexpected facts read")
}

func (h *statusHost) ServiceStatus(_ context.Context, unit string) (extension.ServiceStatus, error) {
	h.units = append(h.units, unit)
	return h.status, h.err
}

func testPlugin(t *testing.T, name, script string) (extension.Store, extension.ProjectLock, extension.VerifiedBundle) {
	t.Helper()
	dir := filepath.Join("..", "..", "examples", "plugins", name)
	if script != "" {
		manifest, err := os.ReadFile(filepath.Join(dir, "manifest.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		dir = t.TempDir()
		for path, data := range map[string][]byte{"manifest.yaml": manifest, "index.js": []byte(script)} {
			if err := os.WriteFile(filepath.Join(dir, path), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	store := extension.Store(t.TempDir())
	bundle, err := store.Install(extension.Directory(dir))
	if err != nil {
		t.Fatal(err)
	}
	var roots []extension.TextRoots
	if name == "test-text-file" {
		roots = []extension.TextRoots{{Target: extension.Target{Address: "host.invalid", Port: 22, User: "ops"}, Roots: map[string]string{"test": "/var/tmp/fleetkite-test"}}}
	}
	if err := store.Approve(bundle, roots); err != nil {
		t.Fatal(err)
	}
	lock := extension.ProjectLock{Version: 1, Plugins: map[string]extension.Pin{bundle.Manifest.ID: {Version: bundle.Manifest.Version, Digest: bundle.Digest}}}
	return store, lock, bundle
}

func prepareStatus(t *testing.T, script string) *externalCheck {
	t.Helper()
	store, lock, bundle := testPlugin(t, "service-status", script)
	args := map[string]any{"unit": "nginx.service"}
	check, err := prepareExample(t, store.NewResolver(lock, true), bundle.Manifest.ID, args, "result.exists && result.activeState == 'active'", "medium", "check secret")
	if err != nil {
		t.Fatal(err)
	}
	args["unit"] = "other.service"
	return check
}

func mask(text string) string { return strings.ReplaceAll(text, "secret", "***") }

func TestServiceStatusExample(t *testing.T) {
	check := prepareStatus(t, "")
	for _, tc := range []struct {
		name     string
		status   extension.ServiceStatus
		queryErr error
		want     string
	}{
		{"running", extension.ServiceStatus{Exists: true, LoadState: "loaded", ActiveState: "active"}, nil, "pass"},
		{"stopped", extension.ServiceStatus{Exists: true, LoadState: "loaded", ActiveState: "inactive"}, nil, "medium"},
		{"absent", extension.ServiceStatus{LoadState: "not-found"}, nil, "medium"},
		{"incomplete", extension.ServiceStatus{Exists: true, LoadState: "loaded"}, nil, ""},
		{"missing receipt", extension.ServiceStatus{}, nil, ""},
		{"failed", extension.ServiceStatus{}, errors.New("secret"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &statusHost{status: tc.status, err: tc.queryErr}
			v, err := check.run(t.Context(), h, mask)
			if len(h.units) != 1 || h.units[0] != "nginx.service" {
				t.Fatalf("queries: %v", h.units)
			}
			if tc.want == "" {
				if !errors.Is(err, errRead) || v != (auditplan.Verdict{}) || strings.Contains(err.Error(), "secret") {
					t.Fatalf("expected incomplete, got %+v, %v", v, err)
				}
				return
			}
			if err != nil || v.Severity != tc.want || v.Evidence != "" || strings.Contains(v.Summary, "nginx.service") {
				t.Fatalf("verdict %+v, %v", v, err)
			}
			if (tc.want == "pass" && v.Recommendation != "") || (tc.want == "medium" && v.Recommendation != "check ***") {
				t.Fatalf("recommendation %q", v.Recommendation)
			}
		})
	}
	h := &statusHost{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := check.run(ctx, h, mask); !errors.Is(err, context.Canceled) || len(h.units) != 0 {
		t.Fatalf("pre-cancel: %v, %v", err, h.units)
	}
}

func TestCaughtHostErrorIsStillIncomplete(t *testing.T) {
	check := prepareStatus(t, `module.exports = function(host,args) {
		try { host.service.status(args.unit); } catch (e) {}
		return {message:"secret", data:{exists:true,activeState:"active"}};
	}`)
	h := &statusHost{err: errors.New("secret")}
	v, err := check.run(t.Context(), h, mask)
	if len(h.units) != 1 || v != (auditplan.Verdict{}) || !errors.Is(err, errRead) {
		t.Fatalf("ignored query failure: %+v %v", v, err)
	}
}

func TestExternalRequiresReadOnlyApprovedPin(t *testing.T) {
	store, lock, bundle := testPlugin(t, "test-text-file", "")
	_, err := prepareExample(t, store.NewResolver(lock, true), bundle.Manifest.ID, bundle.Manifest.Examples[0].Args, "true", "medium", "")
	if err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Fatalf("approved write permission not rejected: %v", err)
	}
	store, lock, bundle = testPlugin(t, "service-status", "")
	if err := store.Revoke(bundle); err != nil {
		t.Fatal(err)
	}
	for _, pins := range []extension.ProjectLock{lock, {}} {
		if _, err := prepareExample(t, store.NewResolver(pins, true), bundle.Manifest.ID, bundle.Manifest.Examples[0].Args, "true", "medium", ""); err == nil {
			t.Fatal("missing pin or approval accepted")
		}
	}
}

func TestExternalOutputFailsClosed(t *testing.T) {
	for name, body := range map[string]string{
		"guest error":         "throw new Error('secret')",
		"missing field":       "return {data:{exists:true}}",
		"conflicting verdict": "return {data:{exists:true,activeState:'active',audit:{severity:'pass'}}}",
	} {
		t.Run(name, func(t *testing.T) {
			check := prepareStatus(t, "module.exports = function(host,args){"+body+";}")
			v, err := check.run(t.Context(), &statusHost{}, mask)
			if v != (auditplan.Verdict{}) || err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unexpected result: %+v, %v", v, err)
			}
		})
	}
}

func prepareExample(t *testing.T, resolver *extension.PluginResolver, id string, args map[string]any, expr, severity, recommendation string) (*externalCheck, error) {
	t.Helper()
	condition, err := auditplan.CompilePassWhen(expr)
	if err != nil {
		t.Fatal(err)
	}
	return prepareExternal(resolver, auditplan.Task{Type: id, Args: args, PassIf: condition, Audit: auditplan.Metadata{Severity: severity, Recommendation: recommendation}}, logger.NewDiscardLogger())
}
