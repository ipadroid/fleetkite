package plugin

import (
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
