package plugin

import (
	"reflect"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func newCELTestSnapshot() *countingSnapshot {
	return &countingSnapshot{
		data: map[string]any{
			"web": map[string]any{
				"role":     "frontend",
				"port":     int64(8080),
				"enabled":  true,
				"tags":     []any{"prod", "http"},
				"password": "web-secret-password",
			},
			"db": map[string]any{
				"role": "postgres",
				"port": int64(5432),
				"meta": map[string]any{"tier": "primary"},
			},
			"10.0.0.1": map[string]any{
				"role":   "gateway",
				"region": "us-east",
			},
			"unused": map[string]any{
				"role": "cache",
			},
		},
	}
}

func TestVariablesForCELStaticAndDeduplication(t *testing.T) {
	cases := []struct {
		name        string
		expr        string
		wantHosts   []string
		wantLookups int64
	}{
		{
			name:        "single dot field",
			expr:        `hostvars.web.role == "frontend"`,
			wantHosts:   []string{"web"},
			wantLookups: 2,
		},
		{
			name:        "single bracket IP key",
			expr:        `hostvars["10.0.0.1"].role == "gateway"`,
			wantHosts:   []string{"10.0.0.1"},
			wantLookups: 1,
		},
		{
			name:        "single-quoted bracket key",
			expr:        `hostvars['db']['role'] == 'postgres'`,
			wantHosts:   []string{"db"},
			wantLookups: 1,
		},
		{
			name:        "deduplicate dot and bracket for same host",
			expr:        `hostvars.web.role == "frontend" && hostvars["web"].port == 8080 && hostvars['web'].enabled`,
			wantHosts:   []string{"web"},
			wantLookups: 2,
		},
		{
			name:        "multi-host deduplicated",
			expr:        `hostvars.web.role == "frontend" && hostvars.db.port == 5432 && hostvars["10.0.0.1"].region == "us-east" && hostvars.web.port == 8080`,
			wantHosts:   []string{"web", "db", "10.0.0.1"},
			wantLookups: 6,
		},
		{
			name:        "missing host deduplicated",
			expr:        `has(hostvars.missing) || has(hostvars["missing"].role)`,
			wantHosts:   nil,
			wantLookups: 1,
		},
		{
			name:        "has on static host field",
			expr:        `has(hostvars.db.meta.tier) && !has(hostvars.unused_missing.role)`,
			wantHosts:   []string{"db"},
			wantLookups: 5,
		},
		{
			name:        "dynamic nested field under static host",
			expr:        `hostvars["10.0.0.1"][field_name] == "gateway"`,
			wantHosts:   []string{"10.0.0.1"},
			wantLookups: 1,
		},
		{
			name:        "macro reading static host",
			expr:        `roles.exists(r, hostvars.web.role == r)`,
			wantHosts:   []string{"web"},
			wantLookups: 2,
		},
		{
			name:        "hostvars mentioned only in string and comment",
			expr:        `hostvars.web.role == "hostvars.db.role" // hostvars.unused.role`,
			wantHosts:   []string{"web"},
			wantLookups: 2,
		},
		{
			name:        "static host inside map and list literals",
			expr:        `{"a": hostvars.web.role, "b": [hostvars.db.role]}.a == "frontend"`,
			wantHosts:   []string{"web", "db"},
			wantLookups: 4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := newCELTestSnapshot()
			vs := NewVariableStore()
			vs.SetHostVarsSnapshot(snap, false)
			vs.Set("field_name", "role")
			vs.Set("roles", []any{"frontend", "backend"})

			vars := vs.VariablesForCEL(tc.expr)
			if snap.allCalls.Load() != 0 {
				t.Fatalf("unexpected All calls: got %d, want 0", snap.allCalls.Load())
			}
			if got := snap.lookupCalls.Load(); got != tc.wantLookups {
				t.Fatalf("unexpected Lookup calls: got %d, want %d", got, tc.wantLookups)
			}
			hv, ok := vars["hostvars"].(map[string]any)
			if !ok {
				t.Fatalf("expected hostvars map, got %#v", vars["hostvars"])
			}
			if len(hv) != len(tc.wantHosts) {
				t.Fatalf("unexpected subset size: got %#v, want keys %v", hv, tc.wantHosts)
			}
			for _, host := range tc.wantHosts {
				if _, exists := hv[host]; !exists {
					t.Fatalf("missing host %q in subset %#v", host, hv)
				}
			}
			if _, leaked := hv["unused"]; leaked {
				t.Fatalf("unrelated host leaked into subset: %#v", hv)
			}
		})
	}
}

func TestVariablesForCELNoHostVarsSkipped(t *testing.T) {
	cases := []struct {
		name string
		expr string
	}{
		{name: "empty", expr: ""},
		{name: "plain expression", expr: `status == "ok" && count > 0`},
		{name: "string literal mentions hostvars", expr: `msg == "hostvars.web.role"`},
		{name: "comment mentions hostvars", expr: `status == "ok" // hostvars.web.role`},
		{name: "field named hostvars on other var", expr: `result.hostvars == "ok"`},
		{name: "identifier containing hostvars substring", expr: `hostvars_extra == "ok"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := newCELTestSnapshot()
			vs := NewVariableStore()
			vs.SetHostVarsSnapshot(snap, false)
			vs.Set("status", "ok")

			vars := vs.VariablesForCEL(tc.expr)
			if snap.allCalls.Load() != 0 || snap.lookupCalls.Load() != 0 {
				t.Fatalf("expected no snapshot access, got all=%d lookup=%d", snap.allCalls.Load(), snap.lookupCalls.Load())
			}
			if _, exists := vars["hostvars"]; exists {
				t.Fatalf("expected hostvars to be omitted, got %#v", vars["hostvars"])
			}
		})
	}
}

func TestVariablesForCELFallbackCases(t *testing.T) {
	cases := []struct {
		name string
		expr string
	}{
		{name: "absolute whole map", expr: `size(.hostvars) > 0`},
		{name: "mixed absolute and static", expr: `hostvars.web.role == "frontend" && .hostvars.db.port == 5432`},
		{name: "whole map", expr: `size(hostvars) > 0`},
		{name: "whole map membership", expr: `"web" in hostvars`},
		{name: "whole map equality", expr: `hostvars == other`},
		{name: "dynamic index identifier", expr: `hostvars[target].role == "frontend"`},
		{name: "dynamic index expression", expr: `hostvars["w" + "eb"].role == "frontend"`},
		{name: "non-string constant index int", expr: `hostvars[0] == "x"`},
		{name: "non-string constant index bool", expr: `hostvars[true] == "x"`},
		{name: "empty string constant index", expr: `hostvars[""] == "x"`},
		{name: "mixed static and whole map", expr: `hostvars.web.role == "frontend" && size(hostvars) > 1`},
		{name: "mixed static and dynamic", expr: `hostvars.web.role == "frontend" && hostvars[target].role == "postgres"`},
		{name: "macro over hostvars", expr: `hostvars.exists(k, k == "web")`},
		{name: "macro shadowing hostvars iterVar", expr: `items.all(hostvars, hostvars == "a")`},
		{name: "macro dynamic index using iterVar", expr: `items.exists(k, hostvars[k].role == "frontend")`},
		{name: "parse failure", expr: `hostvars.web.role == (`},
		{name: "shorthand contains syntax", expr: `hostvars.web.role contains "front"`},
		{name: "optional syntax disabled", expr: `hostvars.?web.orValue("none")`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := newCELTestSnapshot()
			vs := NewVariableStore()
			vs.SetHostVarsSnapshot(snap, false)

			vars := vs.VariablesForCEL(tc.expr)
			if snap.allCalls.Load() != 1 {
				t.Fatalf("expected fallback to All once, got all=%d lookup=%d", snap.allCalls.Load(), snap.lookupCalls.Load())
			}
			if snap.lookupCalls.Load() != 0 {
				t.Fatalf("expected 0 Lookup calls on fallback, got %d", snap.lookupCalls.Load())
			}
			hv, ok := vars["hostvars"].(map[string]any)
			if !ok || len(hv) != len(snap.data) {
				t.Fatalf("expected full hostvars map, got %#v", vars["hostvars"])
			}
		})
	}
}

func TestVariablesForCELEquivalence(t *testing.T) {
	snap := newCELTestSnapshot()
	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)
	snap.data["db.local"] = map[string]any{"role": "other"}
	vs.Set("target", "db")
	vs.Set("field_name", "role")
	vs.Set("items", []any{"web", "db"})
	vs.Set("roles", []any{"frontend", "cache"})

	expressions := []string{
		`hostvars.db.local.role == "other"`,
		`size(.hostvars) == 5`,
		`.hostvars.db.port == 5432`,
		`hostvars.web.role == "frontend"`,
		`hostvars.web.role == "backend"`,
		`hostvars["10.0.0.1"].role == "gateway" && hostvars["10.0.0.1"].region == "us-east"`,
		`hostvars.db.port == 5432 && hostvars.web.port == 8080`,
		`hostvars["10.0.0.1"][field_name] == "gateway"`,
		`has(hostvars.db.meta.tier)`,
		`has(hostvars.missing.role)`,
		`"front" in hostvars.web.role`,
		`roles.exists(r, hostvars.web.role == r)`,
		`size(hostvars) == 5`,
		`hostvars[target].role == "postgres"`,
		`items.exists(k, hostvars[k].role == "postgres")`,
	}

	fullEnv := vs.GetAll()
	for _, expr := range expressions {
		want, wantErr := util.EvaluateCondition(expr, fullEnv)
		got, gotErr := util.EvaluateCondition(expr, vs.VariablesForCEL(expr))
		if (wantErr != nil) != (gotErr != nil) || want != got {
			t.Fatalf("expr %q mismatch: subset=(%v, %v), full=(%v, %v)", expr, got, gotErr, want, wantErr)
		}
	}
}

func TestVariablesForCELOverrideIsolationAndSensitivity(t *testing.T) {
	snap := newCELTestSnapshot()
	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)

	// 显式覆盖不受裁剪或跳过影响。
	restore := vs.Preserve("hostvars")
	vs.Set("hostvars", map[string]any{"custom": map[string]any{"role": "override"}})
	for _, expr := range []string{`status == "ok"`, `hostvars.web.role == "frontend"`} {
		vars := vs.VariablesForCEL(expr)
		hv, ok := vars["hostvars"].(map[string]any)
		if !ok || hv["custom"] == nil {
			t.Fatalf("expr %q lost explicit override: %#v", expr, vars["hostvars"])
		}
	}
	restore()

	// 篡改子集返回值不得污染快照。
	subset := vs.VariablesForCEL(`hostvars.web.role == "frontend"`)
	subset["hostvars"].(map[string]any)["web"].(map[string]any)["role"] = "mutated"
	if got := vs.Get("hostvars.web.role"); got != "frontend" {
		t.Fatalf("snapshot polluted: got %v, want frontend", got)
	}

	// 非 eager 快照在子集读取后不应被标记为已激活。
	if raw, _ := vs.ActionVariables(false, false); raw["hostvars"] != nil {
		t.Fatal("VariablesForCEL unexpectedly activated non-eager snapshot")
	}

	// eager=true 快照在子集读取后仍参与完整脱敏扫描。
	eagerSnap := newCELTestSnapshot()
	eagerStore := NewVariableStore()
	eagerStore.SetHostVarsSnapshot(eagerSnap, true)
	vars := eagerStore.VariablesForCEL(`hostvars.web.role == "frontend"`)
	if eagerSnap.allCalls.Load() != 0 || eagerSnap.lookupCalls.Load() != 2 {
		t.Fatalf("eager static read unexpected calls: all=%d lookup=%d", eagerSnap.allCalls.Load(), eagerSnap.lookupCalls.Load())
	}
	if _, ok := vars["hostvars"].(map[string]any)["web"]; !ok {
		t.Fatal("missing web in eager subset")
	}
	raw, masked := eagerStore.ActionVariables(false, true)
	if raw["hostvars"] == nil || masked.Lookup("hostvars.web.password") != "***MASKED***" {
		t.Fatal("eager snapshot missing or unmasked after VariablesForCEL")
	}
	if eagerSnap.allCalls.Load() != 1 {
		t.Fatalf("expected ActionVariables(false, true) to call All once, got %d", eagerSnap.allCalls.Load())
	}
}

func TestVariablesForCELConcurrent(t *testing.T) {
	snap := newCELTestSnapshot()
	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)
	vs.Set("status", "ok")

	exprs := []string{
		`status == "ok"`,
		`status == "ok" // hostvars.web.role`,
		`hostvars.web.role == "frontend"`,
		`hostvars["10.0.0.1"].role == "gateway" && hostvars.db.port == 5432`,
		`size(hostvars) > 0`,
	}

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				expr := exprs[i%len(exprs)]
				vars := vs.VariablesForCEL(expr)
				if vars["status"] != "ok" {
					t.Errorf("unexpected status for %q: %v", expr, vars["status"])
				}
			}
		}()
	}
	wg.Wait()
}

func TestVariablesForCELNoHostVarsAllocs(t *testing.T) {
	snap := newCELTestSnapshot()
	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)
	vs.Set("status", "ok")

	noHV := testing.AllocsPerRun(200, func() {
		_ = vs.VariablesForCEL(`status == "ok" && count > 0`)
	})
	base := testing.AllocsPerRun(200, func() {
		_, _ = vs.actionVariables(false, false, nil)
	})
	if noHV > base {
		t.Fatalf("no-hostvars fast path allocated more than actionVariables: got %.1f, base %.1f", noHV, base)
	}
}

func TestCELHostsOrderAndDedup(t *testing.T) {
	include, hosts := celHosts(`hostvars.web.a == 1 && hostvars["db"].b == 2 && hostvars.web.c == 3 && hostvars["10.0.0.1"].d == 4 && hostvars['db'].e == 5`)
	if !include {
		t.Fatal("expected includeHostVars=true")
	}
	want := []string{"web", "web.a", "db", "web.c", "10.0.0.1"}
	if !reflect.DeepEqual(hosts, want) {
		t.Fatalf("got %v, want %v", hosts, want)
	}
}

func BenchmarkVariablesForCEL(b *testing.B) {
	snap := newCELTestSnapshot()
	vs := NewVariableStore()
	vs.SetHostVarsSnapshot(snap, false)
	vs.Set("status", "ok")

	b.Run("no_hostvars", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = vs.VariablesForCEL(`status == "ok"`)
		}
	})
	b.Run("static_single_host", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = vs.VariablesForCEL(`hostvars.web.role == "frontend"`)
		}
	})
	b.Run("static_multi_host", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = vs.VariablesForCEL(`hostvars.web.role == "frontend" && hostvars["10.0.0.1"].role == "gateway"`)
		}
	})
	b.Run("fallback_whole_map", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = vs.VariablesForCEL(`size(hostvars) > 0`)
		}
	})
}
