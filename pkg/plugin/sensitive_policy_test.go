package plugin

import (
	"slices"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func saveGlobalSensitiveState(t *testing.T) {
	t.Helper()
	sensitiveKeysMutex.RLock()
	origKeys := make(map[string]bool, len(sensitiveKeysMap))
	for k, v := range sensitiveKeysMap {
		origKeys[k] = v
	}
	origPatterns := make([]string, len(sensitivePatterns))
	copy(origPatterns, sensitivePatterns)
	sensitiveKeysMutex.RUnlock()

	t.Cleanup(func() {
		sensitiveKeysMutex.Lock()
		sensitiveKeysMap = origKeys
		sensitivePatterns = origPatterns
		sensitiveKeysMutex.Unlock()
	})
}

func TestSensitivePolicy_LocalRulesDoNotMutateGlobal(t *testing.T) {
	saveGlobalSensitiveState(t)

	beforeKeys := GetSensitiveKeys()
	beforePatterns := GetSensitivePatterns()

	policy := NewSensitivePolicy([]string{"Vault_Pin"}, []string{"session_id"})

	if !policy.IsSensitiveKey("vault_pin") || !policy.IsSensitiveKey("VAULT_PIN") {
		t.Fatalf("expected custom keyword to be sensitive in policy")
	}
	if !policy.IsSensitiveKey("user_session_id") {
		t.Fatalf("expected custom pattern to be sensitive in policy")
	}
	if !policy.IsSensitiveKey("password") {
		t.Fatalf("expected default key to be included in policy snapshot")
	}

	if IsSensitiveKey("vault_pin") || IsSensitiveKey("user_session_id") {
		t.Fatalf("expected global sensitive check not to include local policy rules")
	}

	afterKeys := GetSensitiveKeys()
	afterPatterns := GetSensitivePatterns()
	if len(afterKeys) != len(beforeKeys) {
		t.Fatalf("global sensitive keys mutated: before=%d after=%d", len(beforeKeys), len(afterKeys))
	}
	for k, v := range beforeKeys {
		if afterKeys[k] != v {
			t.Fatalf("global sensitive key %q mutated", k)
		}
	}
	if !slices.Equal(beforePatterns, afterPatterns) {
		t.Fatalf("global sensitive patterns mutated: before=%v after=%v", beforePatterns, afterPatterns)
	}
}

func TestSensitivePolicy_InputSliceCopied(t *testing.T) {
	keywords := []string{"My_Custom_Pin"}
	patterns := []string{"custom_pat"}

	policy := NewSensitivePolicy(keywords, patterns)

	// 构造后修改输入切片，不应影响策略
	keywords[0] = "changed_pin"
	patterns[0] = "changed_pat"

	if !policy.IsSensitiveKey("my_custom_pin") {
		t.Fatalf("mutating input keywords slice affected policy")
	}
	if policy.IsSensitiveKey("changed_pin") {
		t.Fatalf("policy unexpectedly picked up mutated keyword")
	}
	if !policy.IsSensitiveKey("foo_custom_pat_bar") {
		t.Fatalf("mutating input patterns slice affected policy")
	}
	if policy.IsSensitiveKey("foo_changed_pat_bar") {
		t.Fatalf("policy unexpectedly picked up mutated pattern")
	}
}

func TestSensitivePolicy_SnapshotUnaffectedByLaterGlobalConfig(t *testing.T) {
	saveGlobalSensitiveState(t)

	policy := NewSensitivePolicy([]string{"before_pin"}, []string{"before_pat"})
	ConfigureSensitiveKeys([]string{"after_pin"}, []string{"after_pat"})

	if policy.IsSensitiveKey("after_pin") || policy.IsSensitiveKey("x_after_pat_y") {
		t.Fatalf("existing policy snapshot should not see later global ConfigureSensitiveKeys")
	}
	if !policy.IsSensitiveKey("before_pin") || !policy.IsSensitiveKey("x_before_pat_y") {
		t.Fatalf("existing policy snapshot lost its own rules")
	}

	// nil receiver 和默认 VariableStore 仍跟随进程全局规则
	var nilPolicy *SensitivePolicy
	if !nilPolicy.IsSensitiveKey("after_pin") || !nilPolicy.IsSensitiveKey("x_after_pat_y") {
		t.Fatalf("nil policy should fall back to current global rules")
	}

	defaultStore := NewVariableStore()
	if defaultStore.SensitivePolicy() != nil {
		t.Fatalf("expected NewVariableStore().SensitivePolicy() to be nil")
	}
	defaultStore.Set("after_pin", "secret-after")
	if defaultStore.Get("after_pin") != "" {
		t.Fatalf("expected default store Get to follow global ConfigureSensitiveKeys")
	}
}

func TestSensitivePolicy_NilReceiverAndStoreFallback(t *testing.T) {
	var nilPolicy *SensitivePolicy
	var nilStore *VariableStore

	if nilStore.SensitivePolicy() != nil {
		t.Fatalf("expected nil store SensitivePolicy() to return nil")
	}
	if !nilPolicy.IsSensitiveKey("password") || nilPolicy.IsSensitiveKey("username") {
		t.Fatalf("nil policy IsSensitiveKey did not match default behavior")
	}

	data := map[string]any{
		"password":      "pw-123",
		"Authorization": "Bearer abc",
		"answer":        "yes",
		"public":        "ok",
	}
	vals := nilPolicy.SensitiveValues(data)
	for _, want := range []string{"pw-123", "Bearer abc", "yes"} {
		if !slices.Contains(vals, want) {
			t.Fatalf("expected nil policy SensitiveValues to contain %q, got %v", want, vals)
		}
	}
	if slices.Contains(vals, "ok") {
		t.Fatalf("did not expect public value in SensitiveValues: %v", vals)
	}

	vs := NewVariableStoreWithPolicy(nil)
	if vs.SensitivePolicy() != nil {
		t.Fatalf("expected NewVariableStoreWithPolicy(nil).SensitivePolicy() to be nil")
	}
	vs.Set("password", "secret")
	if vs.Get("password") != "" {
		t.Fatalf("expected store with nil policy to block default exact sensitive key")
	}
}

func TestSensitivePolicy_VariableStorePathsAndNestedMasking(t *testing.T) {
	saveGlobalSensitiveState(t)

	util.SetVaultPasswordOverride("test-vault-pass")
	t.Cleanup(func() {
		util.SetVaultPasswordOverride("")
	})

	encrypted, err := util.Encrypt("vault-plain", "test-vault-pass")
	if err != nil {
		t.Fatalf("failed to encrypt vault fixture: %v", err)
	}

	policy := NewSensitivePolicy([]string{"corp_pin"}, []string{"session_id"})
	vs := NewVariableStoreWithPolicy(policy)
	if vs.SensitivePolicy() != policy {
		t.Fatalf("expected store to return bound policy")
	}

	vs.Set("corp_pin", "1234")
	vs.Set("CORP_PIN", "5678")
	vs.Set("user_session_id", "sess-top")
	vs.Set("vault_pin", encrypted)
	vs.Set("username", "alice")
	vs.Set("nested", map[string]any{
		"corp_pin":        "nested-pin",
		"user_session_id": "sess-nested",
		"label":           "ok",
		"headers": map[string]string{
			"x_session_id": "hdr-sess",
			"accept":       "application/json",
		},
		"items": []any{
			map[string]any{"corp_pin": "item-pin", "name": "item-1"},
		},
		"entries": []map[string]any{
			{"user_session_id": "entry-sess", "id": 1},
		},
	})
	vs.Set("cmd_result", Result{
		Status: "ok",
		Data: map[string]any{
			"corp_pin": "res-pin",
			"stdout":   "done",
		},
	})

	// Get: 精确匹配 corp_pin（不区分大小写）被拦截，仅子串匹配 user_session_id 不被拦截
	if got := vs.Get("corp_pin"); got != "" {
		t.Fatalf("expected Get(corp_pin) to be blocked, got %v", got)
	}
	if got := vs.Get("CORP_PIN"); got != "" {
		t.Fatalf("expected Get(CORP_PIN) to be blocked, got %v", got)
	}
	if got := vs.Get("user_session_id"); got != "sess-top" {
		t.Fatalf("expected Get(user_session_id) to stay readable, got %v", got)
	}

	// GetAllForTemplate
	tpl := vs.GetAllForTemplate()
	if tpl["corp_pin"] != "***MASKED***" || tpl["user_session_id"] != "***MASKED***" {
		t.Fatalf("expected custom sensitive keys masked in GetAllForTemplate, got corp_pin=%v user_session_id=%v", tpl["corp_pin"], tpl["user_session_id"])
	}
	if tpl["vault_pin"] != "vault-plain" {
		t.Fatalf("expected non-sensitive vault value decrypted in GetAllForTemplate, got %v", tpl["vault_pin"])
	}
	if tpl["username"] != "alice" {
		t.Fatalf("expected username preserved, got %v", tpl["username"])
	}

	// GetAllForGoTemplate（含嵌套结构）
	goTpl := vs.GetAllForGoTemplate()
	assertNestedMasked(t, "GetAllForGoTemplate", goTpl)

	// GetAllForLogging（含嵌套结构）
	logged := vs.GetAllForLogging()
	assertNestedMasked(t, "GetAllForLogging", logged)

	// ActionVariables(includeHostVars, debug)
	execVars, debugVars := vs.ActionVariables(true, true)
	if execVars["corp_pin"] != "1234" || execVars["user_session_id"] != "sess-top" {
		t.Fatalf("expected ActionVariables execution values to remain unmasked, got %v %v", execVars["corp_pin"], execVars["user_session_id"])
	}
	assertNestedMasked(t, "ActionVariables.debug", map[string]any(debugVars))

	// SensitiveValues（保持既有 map[string]any / []any / string 遍历范围）
	secrets := policy.SensitiveValues(execVars)
	for _, want := range []string{"1234", "5678", "sess-top", "nested-pin", "sess-nested", "item-pin"} {
		if !slices.Contains(secrets, want) {
			t.Fatalf("expected SensitiveValues to include %q, got %v", want, secrets)
		}
	}
	if slices.Contains(secrets, "alice") || slices.Contains(secrets, "ok") {
		t.Fatalf("unexpected non-sensitive values in SensitiveValues: %v", secrets)
	}

	// 默认 store 不应脱敏自定义规则
	defaultStore := NewVariableStore()
	defaultStore.Set("corp_pin", "1234")
	defaultStore.Set("user_session_id", "sess-top")
	if defaultStore.Get("corp_pin") != "1234" {
		t.Fatalf("expected default store not to block corp_pin")
	}
	if defaultStore.GetAllForLogging()["user_session_id"] != "sess-top" {
		t.Fatalf("expected default store not to mask user_session_id")
	}
}

func assertNestedMasked(t *testing.T, label string, m map[string]any) {
	t.Helper()
	if m["corp_pin"] != "***MASKED***" || m["user_session_id"] != "***MASKED***" {
		t.Fatalf("%s: expected top-level custom keys masked, got %v / %v", label, m["corp_pin"], m["user_session_id"])
	}
	nested, ok := m["nested"].(map[string]any)
	if !ok {
		t.Fatalf("%s: expected nested map[string]any, got %T", label, m["nested"])
	}
	if nested["corp_pin"] != "***MASKED***" || nested["user_session_id"] != "***MASKED***" {
		t.Fatalf("%s: expected nested custom keys masked, got %v / %v", label, nested["corp_pin"], nested["user_session_id"])
	}
	if nested["label"] != "ok" {
		t.Fatalf("%s: expected nested label unmasked, got %v", label, nested["label"])
	}
	headers, ok := nested["headers"].(map[string]any)
	if !ok {
		t.Fatalf("%s: expected headers map[string]any, got %T", label, nested["headers"])
	}
	if headers["x_session_id"] != "***MASKED***" || headers["accept"] != "application/json" {
		t.Fatalf("%s: unexpected headers masking: %v", label, headers)
	}
	items, ok := nested["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("%s: expected items slice of len 1, got %T", label, nested["items"])
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["corp_pin"] != "***MASKED***" || item["name"] != "item-1" {
		t.Fatalf("%s: unexpected item masking: %v", label, items[0])
	}
	entries, ok := nested["entries"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("%s: expected entries slice of len 1, got %T", label, nested["entries"])
	}
	entry, ok := entries[0].(map[string]any)
	if !ok || entry["user_session_id"] != "***MASKED***" || entry["id"] != 1 {
		t.Fatalf("%s: unexpected entry masking: %v", label, entries[0])
	}
	res, ok := m["cmd_result"].(Result)
	if !ok {
		t.Fatalf("%s: expected cmd_result Result, got %T", label, m["cmd_result"])
	}
	if res.Data["corp_pin"] != "***MASKED***" || res.Data["stdout"] != "done" {
		t.Fatalf("%s: unexpected Result.Data masking: %v", label, res.Data)
	}
}

func TestSensitivePolicy_ConcurrentIsolation(t *testing.T) {
	saveGlobalSensitiveState(t)

	policyA := NewSensitivePolicy([]string{"alpha_pin"}, []string{"alpha_pat"})
	policyB := NewSensitivePolicy([]string{"beta_pin"}, []string{"beta_pat"})

	storeA := NewVariableStoreWithPolicy(policyA)
	storeB := NewVariableStoreWithPolicy(policyB)

	storeA.Set("alpha_pin", "secret-a")
	storeA.Set("beta_pin", "public-for-a")
	storeA.Set("item_alpha_pat", "pat-a")
	storeA.Set("item_beta_pat", "public-pat-a")

	storeB.Set("alpha_pin", "public-for-b")
	storeB.Set("beta_pin", "secret-b")
	storeB.Set("item_alpha_pat", "public-pat-b")
	storeB.Set("item_beta_pat", "pat-b")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if storeA.Get("alpha_pin") != "" {
					t.Errorf("storeA leaked alpha_pin")
				}
				if storeA.Get("beta_pin") != "public-for-a" {
					t.Errorf("storeA unexpectedly blocked beta_pin")
				}
				logged := storeA.GetAllForLogging()
				if logged["item_alpha_pat"] != "***MASKED***" || logged["item_beta_pat"] != "public-pat-a" {
					t.Errorf("storeA logging policy mismatch: %v", logged)
				}
				vals := policyA.SensitiveValues(map[string]any{"alpha_pin": "sa", "beta_pin": "pb"})
				if !slices.Contains(vals, "sa") || slices.Contains(vals, "pb") {
					t.Errorf("policyA SensitiveValues mismatch: %v", vals)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if storeB.Get("beta_pin") != "" {
					t.Errorf("storeB leaked beta_pin")
				}
				if storeB.Get("alpha_pin") != "public-for-b" {
					t.Errorf("storeB unexpectedly blocked alpha_pin")
				}
				logged := storeB.GetAllForLogging()
				if logged["item_beta_pat"] != "***MASKED***" || logged["item_alpha_pat"] != "public-pat-b" {
					t.Errorf("storeB logging policy mismatch: %v", logged)
				}
				vals := policyB.SensitiveValues(map[string]any{"alpha_pin": "pa", "beta_pin": "sb"})
				if !slices.Contains(vals, "sb") || slices.Contains(vals, "pa") {
					t.Errorf("policyB SensitiveValues mismatch: %v", vals)
				}
			}
		}()
	}
	wg.Wait()
}

func TestSensitivePolicyZeroAndTypedCollections(t *testing.T) {
	var zero SensitivePolicy
	if !zero.IsSensitiveKey("password") || !zero.isExactSensitiveKey("token") {
		t.Fatal("zero policy bypassed defaults")
	}
	policy := NewSensitivePolicy([]string{"badge"}, nil)
	got := policy.SensitiveValues([]map[string]any{{"badge": []string{"x", "y"}}, {"nested": map[string]string{"badge": "z", "other": "visible"}}})
	if !slices.Equal(got, []string{"x", "y", "z"}) {
		t.Fatal("typed collection was not scanned correctly")
	}
}
