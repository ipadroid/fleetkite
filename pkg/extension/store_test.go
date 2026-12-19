package extension

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func installNamedPlugin(t *testing.T, store Store, id string, permissions ...string) VerifiedBundle {
	t.Helper()
	raw := "apiVersion: " + APIVersion + "\nkind: Plugin\nid: " + id + "\nversion: 1.0.0\ntitle: Demo\ndescription: Fixture\nruntime: {type: goja, entry: index.js}\nargsSchema: {type: object, additionalProperties: false}\nexamples: [{name: Example, args: {}}]\n"
	raw += "permissions: [" + strings.Join(permissions, ", ") + "]\n"
	bundle, err := store.Install(fixtureSource{
		manifestName: []byte(raw),
		"index.js":   []byte("module.exports = () => ({});"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

// TestResolverRevocationMidRun 验证中途撤销授权不会影响已建 resolver 的快照，
// 但会阻止新建执行 resolver 解析已撤销插件。
func TestResolverRevocationMidRun(t *testing.T) {
	store := Store(t.TempDir())
	bundleA := installNamedPlugin(t, store, "acme/alpha", FactsRead)
	bundleB := installNamedPlugin(t, store, "acme/beta", FactsRead)

	if err := store.Approve(bundleA, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundleB, nil); err != nil {
		t.Fatal(err)
	}

	lock := ProjectLock{
		Version: 1,
		Plugins: map[string]Pin{
			bundleA.Manifest.ID: {Version: bundleA.Manifest.Version, Digest: bundleA.Digest},
			bundleB.Manifest.ID: {Version: bundleB.Manifest.Version, Digest: bundleB.Digest},
		},
	}

	existing := store.NewResolver(lock, true)
	if selA, err := existing.Resolve(bundleA.Manifest.ID); err != nil || selA.Bundle.Digest != bundleA.Digest {
		t.Fatalf("resolve alpha before revoke: %v", err)
	}

	if err := store.Revoke(bundleA); err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke(bundleB); err != nil {
		t.Fatal(err)
	}

	// 已建 resolver 对已缓存插件与尚未解析但已在快照中的插件都应保持原状态。
	if selA, err := existing.Resolve(bundleA.Manifest.ID); err != nil || selA.Bundle.Digest != bundleA.Digest {
		t.Fatalf("existing resolver lost cached alpha after revoke: %v", err)
	}
	if selB, err := existing.Resolve(bundleB.Manifest.ID); err != nil || selB.Bundle.Digest != bundleB.Digest {
		t.Fatalf("existing resolver saw revocation for beta: %v", err)
	}

	// 新建执行 resolver 应拒绝已撤销的插件。
	fresh := store.NewResolver(lock, true)
	for _, id := range []string{bundleA.Manifest.ID, bundleB.Manifest.ID} {
		if _, err := fresh.Resolve(id); err == nil || !strings.Contains(err.Error(), "is not approved") {
			t.Fatalf("fresh execution resolver accepted revoked plugin %s: %v", id, err)
		}
	}
	if _, err := store.Resolve(lock, true); err == nil || !strings.Contains(err.Error(), "is not approved") {
		t.Fatalf("store.Resolve(execution=true) accepted revoked plugins: %v", err)
	}

	// 只验证模式不依赖授权状态，仍可正常解析。
	if _, err := store.Resolve(lock, false); err != nil {
		t.Fatalf("validation-only resolve failed after revoke: %v", err)
	}
}

// TestCorruptTrustFileAndValidationMode 验证损坏的 trust.json 会在执行模式和
// Approvals 查询中明确报错，但不会阻塞只验证模式。
func TestCorruptTrustFileAndValidationMode(t *testing.T) {
	store := Store(t.TempDir())
	bundle := installNamedPlugin(t, store, "acme/corrupt-check", FactsRead)
	lock := ProjectLock{
		Version: 1,
		Plugins: map[string]Pin{
			bundle.Manifest.ID: {Version: bundle.Manifest.Version, Digest: bundle.Digest},
		},
	}
	trustPath := filepath.Join(store.directory(), "trust.json")
	if err := os.MkdirAll(filepath.Dir(trustPath), 0700); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		content string
	}{
		{name: "malformed json", content: "{not json"},
		{name: "unsupported version", content: `{"version": 2, "approvals": {}}`},
		{name: "missing approvals map", content: `{"version": 1}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(trustPath, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Approvals([]VerifiedBundle{bundle}); err == nil {
				t.Fatal("Approvals accepted corrupt trust file")
			}
			if _, err := store.NewResolver(lock, true).Resolve(bundle.Manifest.ID); err == nil || !strings.Contains(err.Error(), "read plugin trust") {
				t.Fatalf("execution resolver did not report corrupt trust file: %v", err)
			}
			if _, err := store.Resolve(lock, true); err == nil || !strings.Contains(err.Error(), "read plugin trust") {
				t.Fatalf("store.Resolve(execution=true) did not report corrupt trust file: %v", err)
			}
			if sel, err := store.NewResolver(lock, false).Resolve(bundle.Manifest.ID); err != nil || sel.Bundle.Digest != bundle.Digest {
				t.Fatalf("validation-only resolver failed with corrupt trust file: %v", err)
			}
			if _, err := store.Resolve(lock, false); err != nil {
				t.Fatalf("store.Resolve(execution=false) failed with corrupt trust file: %v", err)
			}
		})
	}
}

// TestInvalidApprovalSkippedByApprovalsButRejectedOnExecution 验证 Approvals 会跳过
// 无效授权，而执行模式 Resolve 会明确返回 invalid approval 错误。
func TestInvalidApprovalSkippedByApprovalsButRejectedOnExecution(t *testing.T) {
	store := Store(t.TempDir())
	bundle := installNamedPlugin(t, store, "acme/invalid-grant", FactsRead)
	lock := ProjectLock{
		Version: 1,
		Plugins: map[string]Pin{
			bundle.Manifest.ID: {Version: bundle.Manifest.Version, Digest: bundle.Digest},
		},
	}

	trustPath := filepath.Join(store.directory(), "trust.json")
	if err := os.MkdirAll(filepath.Dir(trustPath), 0700); err != nil {
		t.Fatal(err)
	}
	trust := trustFile{
		Version: 1,
		Approvals: map[string]map[string]Approval{
			bundle.Manifest.ID: {
				bundle.Digest: {
					Grants:     nil, // 缺少声明的 FactsRead 权限，应被 validateApproval 拒绝。
					ApprovedAt: time.Now().UTC(),
				},
			},
		},
	}
	if err := atomicJSON(trustPath, trust); err != nil {
		t.Fatal(err)
	}

	approved, err := store.Approvals([]VerifiedBundle{bundle})
	if err != nil {
		t.Fatalf("Approvals returned error for invalid approval entry: %v", err)
	}
	if len(approved) != 0 {
		t.Fatalf("Approvals did not skip invalid approval: %+v", approved)
	}
	if _, err := store.Resolve(lock, true); err == nil || !strings.Contains(err.Error(), "has invalid approval") {
		t.Fatalf("execution resolve did not reject invalid approval: %v", err)
	}
	if _, err := store.Resolve(lock, false); err != nil {
		t.Fatalf("validation-only resolve failed with invalid approval entry: %v", err)
	}
}

func TestTrustUpdatesPreserveOtherEntriesAndCorruptFile(t *testing.T) {
	store := Store(t.TempDir())
	a := installNamedPlugin(t, store, "acme/a", FactsRead)
	b := installNamedPlugin(t, store, "acme/b", FactsRead)
	if err := store.Approve(a, nil); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	go func() { errs <- store.Revoke(a) }()
	go func() { errs <- store.Approve(b, nil) }()
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	approved, err := store.Approvals([]VerifiedBundle{a, b})
	if _, ok := approved[b.Digest]; err != nil || !ok || len(approved) != 1 {
		t.Fatalf("concurrent updates: %+v, %v", approved, err)
	}

	filename := filepath.Join(store.directory(), "trust.json")
	const corrupt = "{invalid"
	if err := os.WriteFile(filename, []byte(corrupt), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(a, nil); err == nil {
		t.Fatal("approve ignored corrupt trust file")
	}
	if err := store.Revoke(b); err == nil {
		t.Fatal("revoke ignored corrupt trust file")
	}
	if data, err := os.ReadFile(filename); err != nil || string(data) != corrupt {
		t.Fatalf("trust file changed: %q, %v", data, err)
	}
}
