package plugin

import (
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDeferredHostVarsReadsAndOverrides(t *testing.T) {
	vs := NewVariableStore()
	var calls atomic.Int64
	vs.SetHostVarsLoader(func() map[string]any {
		calls.Add(1)
		return map[string]any{"other": map[string]any{"role": "worker", "password": "secret"}}
	})
	restore := vs.Preserve("hostvars")
	vs.Set("hostvars", "override")
	raw, masked := vs.ActionVariables(false, true)
	if raw["hostvars"] != "override" || masked["hostvars"] != "override" {
		t.Fatal("lost explicit override")
	}
	restore()
	raw, masked = vs.ActionVariables(false, true)
	if _, ok := raw["hostvars"]; ok || masked["hostvars"] != nil || calls.Load() != 0 {
		t.Fatal("unexpected early read")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if v := vs.Get("hostvars.other.role"); v != "worker" {
				t.Errorf("nested read: %v", v)
			}
			for _, m := range []map[string]any{vs.GetAllForGoTemplate(), vs.GetAllForLogging()} {
				if v := m["hostvars"].(map[string]any)["other"].(map[string]any)["password"]; v != "***MASKED***" {
					t.Error("unmasked nested secret")
				}
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("loader ran %d times", calls.Load())
	}
	raw, masked = vs.ActionVariables(false, true)
	if raw["hostvars"] == nil || masked.Lookup("hostvars.other.password") != "***MASKED***" {
		t.Fatal("previously read binding missing from secret scan")
	}
	vs.Delete("hostvars")
	if _, ok := vs.GetAll()["hostvars"]; ok {
		t.Fatal("deleted binding reappeared")
	}
}

func TestHostVarsLoaderMutationIsolation(t *testing.T) {
	source := map[string]any{
		"other": map[string]any{
			"role":  "worker",
			"items": []any{"a", "b"},
			"tags":  []string{"t1", "t2"},
		},
	}
	var calls atomic.Int64
	vs := NewVariableStore()
	vs.SetHostVarsLoader(func() map[string]any {
		calls.Add(1)
		return source
	})

	// 首次读取后立即篡改外部 source，不得影响缓存快照。
	got1 := vs.Get("hostvars").(map[string]any)
	source["other"].(map[string]any)["role"] = "external"
	source["other"].(map[string]any)["items"].([]any)[0] = "external"
	source["other"].(map[string]any)["tags"].([]string)[0] = "external"
	delete(source, "other")

	// 篡改 Get / GetAll / ActionVariables 返回值，不得污染同 store 后续读取。
	got1["other"].(map[string]any)["role"] = "mutated-get"
	got1["other"].(map[string]any)["items"].([]any)[0] = "mutated-get"
	got1["other"].(map[string]any)["tags"].([]string)[0] = "mutated-get"
	delete(got1, "other")

	gotAll := vs.GetAll()["hostvars"].(map[string]any)
	gotAll["other"].(map[string]any)["role"] = "mutated-getall"

	raw, _ := vs.ActionVariables(true, false)
	raw["hostvars"].(map[string]any)["other"].(map[string]any)["role"] = "mutated-action"

	if v := vs.Get("hostvars.other.role"); v != "worker" {
		t.Fatalf("role polluted: got %v, want worker", v)
	}
	if v := vs.Get("hostvars.other.items[0]"); v != "a" {
		t.Fatalf("items[0] polluted: got %v, want a", v)
	}
	if got := vs.Get("hostvars.other.tags").([]string); !reflect.DeepEqual(got, []string{"t1", "t2"}) {
		t.Fatalf("tags polluted: got %#v", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("loader ran %d times, want 1", calls.Load())
	}
}

type countingSnapshot struct {
	allCalls    atomic.Int64
	lookupCalls atomic.Int64
	data        map[string]any
}

func (s *countingSnapshot) All() map[string]any {
	s.allCalls.Add(1)
	return cloneValue(s.data).(map[string]any)
}

func (s *countingSnapshot) Lookup(path []string) (any, bool) {
	s.lookupCalls.Add(1)
	v, ok := traversePath(s.data, path)
	if !ok {
		return nil, false
	}
	return cloneValue(v), true
}

func TestHostVarsSnapshotLookupAndTemplateFastPath(t *testing.T) {
	snap := &countingSnapshot{
		data: map[string]any{
			"worker": map[string]any{
				"role":  "backend",
				"path":  "health",
				"items": []any{"first", "second"},
			},
			"db": map[string]any{
				"role": "postgres",
			},
		},
	}

	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)

	// 单字段与数组下标读取不应触发 All。
	if got := vs.Get("hostvars.worker.role"); got != "backend" {
		t.Fatalf("got %v, want backend", got)
	}
	if got := vs.Get("hostvars.worker.items[1]"); got != "second" {
		t.Fatalf("got %v, want second", got)
	}
	if got := vs.Get("hostvars.missing.role"); got != "" {
		t.Fatalf("got %v, want empty", got)
	}

	// 单主机字面量模板不应触发 All。
	for _, tpl := range []string{
		"{{ hostvars.worker.role }}",
		"http://{{ hostvars.worker.role }}/{{ hostvars.worker.path }}",
		"{{ hostvars.worker.role | default('fallback') }}",
	} {
		vars := vs.VariablesFor(tpl)
		hv := vars["hostvars"].(map[string]any)
		if len(hv) != 1 || hv["worker"] == nil {
			t.Fatalf("template %q unexpected hostvars: %#v", tpl, hv)
		}
	}
	if vars, _ := vs.ActionVariables(false, false); vars["hostvars"] != nil {
		t.Fatal("unrelated action materialized immutable inventory")
	}
	if snap.allCalls.Load() != 0 {
		t.Fatalf("single-host reads unexpectedly called All %d times", snap.allCalls.Load())
	}
	if snap.lookupCalls.Load() == 0 {
		t.Fatal("expected Lookup to be called")
	}

	// 非平凡或无法证明安全的表达式必须回退到 All。
	for _, expr := range []string{
		"{{ hostvars }}",
		"{{ hostvars['worker'].role }}",
		"hostvars.worker.role == 'backend'",
		"{{ hostvars.worker.role }} && hostvars.db.role == 'postgres'",
		"{{ hostvars.worker.role | default(hostvars.db.role) }}",
		"{{ index hostvars \"worker\" }}",
	} {
		before := snap.allCalls.Load()
		_ = vs.VariablesFor(expr)
		if snap.allCalls.Load() != before+1 {
			t.Fatalf("expression %q did not fall back to All", expr)
		}
	}

	// eager=true 时 ActionVariables(false, true) 包含 hostvars，但单字段 Get 仍走 Lookup。
	eagerStore := NewVariableStore()
	eagerSnap := &countingSnapshot{data: snap.data}
	eagerStore.SetHostVarsSnapshot(eagerSnap, true)
	if got := eagerStore.Get("hostvars.worker.role"); got != "backend" {
		t.Fatalf("eager Get got %v, want backend", got)
	}
	if eagerSnap.allCalls.Load() != 0 {
		t.Fatalf("eager single-field Get called All %d times", eagerSnap.allCalls.Load())
	}
	raw, masked := eagerStore.ActionVariables(false, true)
	if raw["hostvars"] == nil || masked["hostvars"] == nil {
		t.Fatal("eager snapshot missing from ActionVariables(false, true)")
	}
	if eagerSnap.allCalls.Load() != 1 {
		t.Fatalf("expected ActionVariables(false, true) to call All once, got %d", eagerSnap.allCalls.Load())
	}
}

func TestHostVarsSnapshotMultiHostTemplateFastPath(t *testing.T) {
	snap := &countingSnapshot{
		data: map[string]any{
			"worker": map[string]any{
				"role":     "backend",
				"path":     "health",
				"password": "worker-secret",
			},
			"db": map[string]any{
				"role":  "postgres",
				"items": []any{"primary", "replica"},
			},
			"cache": map[string]any{
				"role": "redis",
			},
		},
	}

	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)

	// 多主机字面量模板应去重并每主机仅调用一次 Lookup，且不触发 All。
	expr := "{{ hostvars.worker.role }}-{{ hostvars.db.role }}-{{ hostvars.worker.path }}-{{ hostvars.db.items[0] }}"
	vars := vs.VariablesFor(expr)
	hv := vars["hostvars"].(map[string]any)
	if len(hv) != 2 || hv["worker"] == nil || hv["db"] == nil {
		t.Fatalf("unexpected subset hostvars: %#v", hv)
	}
	if _, exists := hv["cache"]; exists {
		t.Fatalf("unrelated host leaked into subset: %#v", hv)
	}
	if snap.allCalls.Load() != 0 {
		t.Fatalf("multi-host template called All %d times, want 0", snap.allCalls.Load())
	}
	if snap.lookupCalls.Load() != 2 {
		t.Fatalf("multi-host template called Lookup %d times, want 2", snap.lookupCalls.Load())
	}

	// 缺失主机与已存在主机混用：缺失主机也仅查一次且不出现在结果 map 中。
	beforeLookups := snap.lookupCalls.Load()
	vars = vs.VariablesFor("{{ hostvars.worker.role }}-{{ hostvars.missing.role }}-{{ hostvars.missing.path }}")
	hv = vars["hostvars"].(map[string]any)
	if len(hv) != 1 || hv["worker"] == nil {
		t.Fatalf("unexpected subset with missing host: %#v", hv)
	}
	if _, exists := hv["missing"]; exists {
		t.Fatalf("missing host should be omitted from subset: %#v", hv)
	}
	if snap.lookupCalls.Load()-beforeLookups != 2 {
		t.Fatalf("expected 2 deduplicated lookups, got %d", snap.lookupCalls.Load()-beforeLookups)
	}
	if snap.allCalls.Load() != 0 {
		t.Fatalf("missing-host multi-host template called All %d times, want 0", snap.allCalls.Load())
	}

	// 篡改返回子集不得污染快照。
	hv["worker"].(map[string]any)["role"] = "mutated"
	if got := vs.Get("hostvars.worker.role"); got != "backend" {
		t.Fatalf("snapshot polluted by subset mutation: got %v, want backend", got)
	}

	// 非 eager 快照在多主机模板读取后仍不得被标记为已激活。
	if raw, _ := vs.ActionVariables(false, false); raw["hostvars"] != nil {
		t.Fatal("multi-host template unexpectedly activated non-eager snapshot")
	}

	// 显式覆盖 hostvars 时仍返回覆盖值。
	restore := vs.Preserve("hostvars")
	vs.Set("hostvars", "override")
	overrideVars := vs.VariablesFor("{{ hostvars.worker.role }}-{{ hostvars.db.role }}")
	if overrideVars["hostvars"] != "override" {
		t.Fatalf("expected explicit override, got %#v", overrideVars["hostvars"])
	}
	restore()

	// eager=true 快照在多主机模板读取后仍参与完整脱敏扫描。
	eagerSnap := &countingSnapshot{data: snap.data}
	eagerStore := NewVariableStore()
	eagerStore.SetHostVarsSnapshot(eagerSnap, true)
	eagerVars := eagerStore.VariablesFor("{{ hostvars.worker.role }}-{{ hostvars.db.role }}")
	eagerHV := eagerVars["hostvars"].(map[string]any)
	if len(eagerHV) != 2 || eagerSnap.allCalls.Load() != 0 || eagerSnap.lookupCalls.Load() != 2 {
		t.Fatalf("eager multi-host fast path unexpected: len=%d all=%d lookup=%d", len(eagerHV), eagerSnap.allCalls.Load(), eagerSnap.lookupCalls.Load())
	}
	raw, masked := eagerStore.ActionVariables(false, true)
	if raw["hostvars"] == nil || masked.Lookup("hostvars.worker.password") != "***MASKED***" {
		t.Fatal("eager snapshot missing or unmasked after multi-host template read")
	}
	if eagerSnap.allCalls.Load() != 1 {
		t.Fatalf("expected ActionVariables(false, true) to call All once, got %d", eagerSnap.allCalls.Load())
	}
}
