package plugin

import "testing"

func TestActionVariablesForArgsFastPath(t *testing.T) {
	snap := &countingSnapshot{
		data: map[string]any{
			"worker": map[string]any{
				"role":     "backend",
				"path":     "health",
				"password": "worker-secret-value",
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

	// 无 hostvars 引用时不触发 Lookup 也不触发 All。
	raw, masked := vs.ActionVariablesForArgs(true, map[string]any{"msg": "plain"}, "sudo", "root", "")
	if raw["hostvars"] != nil || masked["hostvars"] != nil {
		t.Fatalf("unexpected hostvars for plain args: raw=%#v masked=%#v", raw["hostvars"], masked["hostvars"])
	}
	if snap.allCalls.Load() != 0 || snap.lookupCalls.Load() != 0 {
		t.Fatalf("plain args touched snapshot: all=%d lookup=%d", snap.allCalls.Load(), snap.lookupCalls.Load())
	}
	if vs.HostVarsPlanIsSubset(map[string]any{"msg": "plain"}) {
		t.Fatal("expected plain args not to be a subset plan")
	}

	// 递归多类型容器与去重多主机字面量模板。
	inputs := []any{
		map[string]any{
			"url":   "http://{{ hostvars.worker.role }}/{{ hostvars.worker.path }}",
			"slice": []any{"{{ hostvars.db.items[0] }}", map[string]any{"dup": "{{ hostvars.worker.role }}"}},
			"smap":  map[string]string{"db_role": "{{ hostvars.db.role }}"},
			"slist": []string{"{{ hostvars.db.role }}", "static"},
			"mlist": []map[string]any{{"again": "{{ hostvars.worker.path }}"}},
			"num":   42,
			"flag":  true,
		},
		"{{ hostvars.missing.role }}",
	}
	if !vs.HostVarsPlanIsSubset(inputs...) {
		t.Fatal("expected literal multi-host snapshot args to be a subset plan")
	}

	raw, masked = vs.ActionVariablesForArgs(true, inputs...)
	hv := raw["hostvars"].(map[string]any)
	if len(hv) != 2 || hv["worker"] == nil || hv["db"] == nil {
		t.Fatalf("unexpected hostvars subset: %#v", hv)
	}
	if _, exists := hv["cache"]; exists {
		t.Fatalf("unrelated host leaked into subset: %#v", hv)
	}
	if _, exists := hv["missing"]; exists {
		t.Fatalf("missing host should be omitted: %#v", hv)
	}
	if masked.Lookup("hostvars.worker.password") != "***MASKED***" {
		t.Fatalf("expected masked password in subset, got %v", masked.Lookup("hostvars.worker.password"))
	}
	if snap.allCalls.Load() != 0 {
		t.Fatalf("literal multi-host args called All %d times, want 0", snap.allCalls.Load())
	}
	if snap.lookupCalls.Load() != 3 {
		t.Fatalf("expected 3 deduplicated lookups (worker, db, missing), got %d", snap.lookupCalls.Load())
	}

	// 修改返回子集不得污染快照。
	hv["worker"].(map[string]any)["role"] = "mutated"
	if got := vs.Get("hostvars.worker.role"); got != "backend" {
		t.Fatalf("snapshot polluted by subset mutation: got %v, want backend", got)
	}

	// 非 eager 快照在按需读取后仍未被激活。
	if after, _ := vs.ActionVariablesForArgs(false, map[string]any{"msg": "plain"}); after["hostvars"] != nil {
		t.Fatal("non-eager snapshot unexpectedly activated after subset read")
	}
}

func TestActionVariablesForArgsFallbacks(t *testing.T) {
	type customArg struct{ Value string }

	data := map[string]any{
		"worker": map[string]any{"role": "backend"},
		"db":     map[string]any{"role": "postgres"},
	}

	cases := []struct {
		name   string
		inputs []any
	}{
		{"dynamic bracket", []any{map[string]any{"a": "{{ hostvars['worker'].role }}"}}},
		{"whole hostvars", []any{map[string]any{"a": "{{ hostvars }}"}}},
		{"cel expression", []any{map[string]any{"a": "hostvars.worker.role == 'backend'"}}},
		{"mixed literal and dynamic", []any{map[string]any{"a": "{{ hostvars.worker.role }}"}, "{{ hostvars['db'].role }}"}},
		{"uncertain container", []any{map[string]any{"a": "{{ hostvars.worker.role }}", "b": []int{1, 2}}}},
		{"custom struct", []any{map[string]any{"a": customArg{Value: "x"}}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := &countingSnapshot{data: data}
			vs := NewVariableStore()
			vs.SetHostVarsSnapshot(snap, false)

			if vs.HostVarsPlanIsSubset(tc.inputs...) {
				t.Fatalf("case %q unexpectedly reported subset plan", tc.name)
			}
			raw, _ := vs.ActionVariablesForArgs(false, tc.inputs...)
			if len(raw["hostvars"].(map[string]any)) != 2 {
				t.Fatalf("case %q did not return full hostvars: %#v", tc.name, raw["hostvars"])
			}
			if snap.allCalls.Load() != 1 {
				t.Fatalf("case %q called All %d times, want 1", tc.name, snap.allCalls.Load())
			}
		})
	}
}

func TestActionVariablesForArgsOverrideAndEager(t *testing.T) {
	data := map[string]any{
		"worker": map[string]any{"role": "backend"},
		"db":     map[string]any{"role": "postgres", "password": "db-secret-value"},
	}

	// 显式覆盖优先于按需子集。
	snap := &countingSnapshot{data: data}
	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)
	restore := vs.Preserve("hostvars")
	vs.Set("hostvars", "explicit-override")
	if vs.HostVarsPlanIsSubset("{{ hostvars.worker.role }}") {
		t.Fatal("explicit override must not be reported as subset plan")
	}
	raw, masked := vs.ActionVariablesForArgs(true, "{{ hostvars.worker.role }}")
	if raw["hostvars"] != "explicit-override" || masked["hostvars"] != "explicit-override" {
		t.Fatalf("lost explicit override: raw=%#v masked=%#v", raw["hostvars"], masked["hostvars"])
	}
	if snap.allCalls.Load() != 0 || snap.lookupCalls.Load() != 0 {
		t.Fatalf("override touched snapshot: all=%d lookup=%d", snap.allCalls.Load(), snap.lookupCalls.Load())
	}
	restore()

	// eager=true 快照保留完整 hostvars 与敏感值扫描语义。
	eagerSnap := &countingSnapshot{data: data}
	eagerStore := NewVariableStore()
	eagerStore.SetHostVarsSnapshot(eagerSnap, true)
	if eagerStore.HostVarsPlanIsSubset("{{ hostvars.worker.role }}") {
		t.Fatal("eager snapshot must not be reported as subset plan")
	}
	raw, masked = eagerStore.ActionVariablesForArgs(true, "{{ hostvars.worker.role }}")
	hv := raw["hostvars"].(map[string]any)
	if len(hv) != 2 || hv["db"] == nil {
		t.Fatalf("eager snapshot lost full inventory: %#v", hv)
	}
	if masked.Lookup("hostvars.db.password") != "***MASKED***" {
		t.Fatalf("eager snapshot failed to mask secret: %v", masked.Lookup("hostvars.db.password"))
	}
	if eagerSnap.allCalls.Load() != 1 {
		t.Fatalf("expected eager snapshot to call All once, got %d", eagerSnap.allCalls.Load())
	}

	// legacy loader 不走子集，且返回完整 map。
	legacy := NewVariableStore()
	legacy.SetHostVarsLoader(func() map[string]any { return data })
	if legacy.HostVarsPlanIsSubset("{{ hostvars.worker.role }}") {
		t.Fatal("legacy loader must not be reported as subset plan")
	}
	raw, _ = legacy.ActionVariablesForArgs(false, "{{ hostvars.worker.role }}")
	if len(raw["hostvars"].(map[string]any)) != 2 {
		t.Fatalf("legacy loader did not return full hostvars: %#v", raw["hostvars"])
	}
}
