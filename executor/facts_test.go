package executor

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestPlayHostvarsIsolation(t *testing.T) {
	first := config.Server{IP: "2001:db8::1", User: "ops", Port: 22, Connection: "local"}
	second := config.Server{IP: "192.0.2.10", User: "ops", Port: 22, Connection: "local"}
	third := config.Server{IP: second.IP, User: "ops", Port: 2222, Connection: "local"}
	value := map[string]any{"samples": []any{map[string]any{"label": "cached"}}}
	tr := &TaskRunner{
		config:   &config.Config{Servers: []config.Server{first, second, third}},
		logger:   logger.NewDiscardLogger(),
		runState: runState{facts: &hostFacts{values: map[string]map[string]any{serverKey(first): {"details": value}}}},
	}
	ctx := context.WithValue(t.Context(), playFactsKey{}, tr.snapshotFacts())
	start := func(server config.Server) map[string]any {
		t.Helper()
		run, err := tr.startHostPlay(ctx, server, config.Play{}, false)
		if err != nil {
			t.Fatal(err)
		}
		return run.vars.GetAll()
	}
	label := func(details any) map[string]any {
		return details.(map[string]any)["samples"].([]any)[0].(map[string]any)
	}
	firstVars := start(first)
	label(firstVars["details"])["label"] = "local change"
	firstHosts := firstVars["hostvars"].(map[string]any)
	firstHost := firstHosts[first.IP].(map[string]any)
	label(firstHost["facts"].(map[string]any)["details"])["label"] = "hostvars change"
	delete(firstHosts, serverKey(second))

	secondHosts := start(second)["hostvars"].(map[string]any)
	for _, name := range []string{first.IP, "ops@[2001:db8::1]:22"} {
		host := secondHosts[name].(map[string]any)
		if got := label(host["facts"].(map[string]any)["details"])["label"]; got != "cached" {
			t.Errorf("%s saw another host's change: %q", name, got)
		}
	}
	if _, ok := secondHosts[second.IP]; ok {
		t.Errorf("shared IP %s should use distinct server keys", second.IP)
	}
	for _, server := range []config.Server{second, third} {
		if host, ok := secondHosts[serverKey(server)].(map[string]any); !ok || host["port"] != server.Port {
			t.Errorf("expected endpoint %s to retain port %d, got %v", serverKey(server), server.Port, host)
		}
	}
	if got := label(value)["label"]; got != "cached" {
		t.Errorf("a host mutated the cached fact: %q", got)
	}
}

func TestPlayHostvarsRedactsSecretsRegisteredAfterSnapshot(t *testing.T) {
	server := config.Server{IP: "192.0.2.10", User: "ops", Port: 22, Connection: "local", Vars: map[string]any{
		"details": map[string]any{
			"published": "visible",
			"token":     "private",
			"vaulted":   util.VaultPrefix + "fixture",
			"from_log":  "prefix late-log-fixture",
			"items":     []any{"visible", "late-log-fixture", util.VaultPrefix + "fixture"},
			"names":     []string{"visible", "late-play-fixture"},
		},
	}}
	tr := &TaskRunner{
		config:   &config.Config{Servers: []config.Server{server}},
		logger:   logger.NewDiscardLogger(),
		runState: runState{facts: &hostFacts{}},
	}
	ctx := context.WithValue(t.Context(), playFactsKey{}, tr.snapshotFacts())
	tr.logger.AddSecrets("late-log-fixture")
	play := config.Play{Vars: map[string]any{"api_key": "late-play-fixture"}}
	run, err := tr.startHostPlay(ctx, server, play, false)
	if err != nil {
		t.Fatal(err)
	}
	hosts := run.vars.Get("hostvars").(map[string]any)
	want := map[string]any{"published": "visible", "items": []any{"visible", nil, nil}, "names": []string{"visible", ""}}
	for _, name := range []string{server.IP, "ops@192.0.2.10:22"} {
		if got := hosts[name].(map[string]any)["details"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s hostvars details = %#v, want %#v", name, got, want)
		}
	}
}

func TestRunOnceSharesCommittedFactsAcrossPlays(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: h1, connection: local}, {ip: h2, connection: local}, {ip: h3, connection: local}, {ip: h4, connection: local}]
plays:
  - hosts: all
    serial: 2
    gather_facts: false
    tasks:
      - run_once: true
        block:
          - {type: set_fact, args: {saved: '{{ inventory_hostname }}', cacheable: true}}
          - {type: set_fact, args: {saved: transient}}
          - {type: set_fact, run_once: true, args: {nested: shared, cacheable: true}}
          - {type: set_fact, args: {nested: local}}
          - {type: set_fact, no_log: true, args: {hidden: quiet, cacheable: true}}
          - {type: set_fact, args: {ignored: transient, cacheable: true}, until: 'false', retries: 1, ignore_errors: true}
      - {type: assert, args: {that: ['saved == "transient"']}}
  - hosts: all
    gather_facts: false
    tasks:
      - type: assert
        args:
          that:
            - 'saved == (inventory_hostname in ["h1","h2"] ? "h1" : "h3")'
            - 'nested == "shared"'
            - 'hidden == "default"'
            - 'ignored == "default"'
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg.GlobalVars = map[string]any{"hidden": "default", "ignored": "default"}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(t.Context()); err != nil {
		t.Fatalf("%v: %+v", err, tr.Summary().Servers)
	}
}

func TestHostVarsLazyActionReads(t *testing.T) {
	tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	vs := plugin.NewVariableStore()
	calls := 0
	vs.SetHostVarsLoader(func() map[string]any {
		calls++
		return map[string]any{"other": map[string]any{"role": "worker", "token": "sensitive"}}
	})
	vs.Set("inventory_hostname", "example")
	run := func(kind string, args map[string]any) plugin.Result {
		t.Helper()
		task := config.Task{Type: kind, Connection: "local", Args: args}
		out := tr.executeBuiltinPlugin(t.Context(), nil, config.Server{}, task, vs)
		if out.engineError != nil || out.taskError != nil {
			t.Fatalf("%s: %+v", kind, out)
		}
		return out.result
	}
	run("debug", map[string]any{"msg": "{{ inventory_hostname }}"})
	run("set_fact", map[string]any{"label": "{{ inventory_hostname }}"})
	run("assert", map[string]any{"that": `label == "example"`})
	if ok, err := tr.evaluateWhenConditions("label != ''", vs); !ok || err != nil || calls != 0 {
		t.Fatalf("local variables: %v, %v, %d loads", ok, err, calls)
	}
	vs.Set("target", "hostvars.other.role")
	if got := run("debug", map[string]any{"var": "{{ target }}"}).Data["value"]; got != "worker" || calls != 1 {
		t.Fatalf("indirect lookup: %v, %d loads", got, calls)
	}
	if got := run("debug", nil).Data["variables"].(map[string]any)["hostvars"].(map[string]any)["other"].(map[string]any)["token"]; got != "***MASKED***" {
		t.Fatal("debug dump did not mask credentials")
	}
}

func TestHostVarsFirstReadRoutes(t *testing.T) {
	tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
	for _, mode := range []string{"debug-all", "double-render", "nested", "become", "when", "until", "loop", "assert"} {
		t.Run(mode, func(t *testing.T) {
			vs := plugin.NewVariableStore()
			calls := 0
			vs.SetHostVarsLoader(func() map[string]any { calls++; return map[string]any{"other": map[string]any{"role": "worker"}} })
			const expr = "hostvars.other.role == 'worker'"
			const tpl = "{{ hostvars.other.role }}"
			switch mode {
			case "debug-all", "double-render":
				vs.Set("msg", tpl)
				args := map[string]any{}
				if mode == "double-render" {
					args["msg"] = "{{ msg }}"
				}
				out := tr.executeBuiltinPlugin(t.Context(), nil, config.Server{}, config.Task{Type: "debug", Connection: "local", Args: args}, vs)
				if out.engineError != nil || out.taskError != nil || (mode == "double-render" && out.result.Msg != "worker") || (mode == "debug-all" && out.result.Data["variables"].(map[string]any)["hostvars"] == nil) {
					t.Fatalf("%+v", out)
				}
			case "nested":
				_, args := tr.prepareBuiltinArgs(t.Context(), config.Task{Type: "shell", Args: map[string]any{"items": []any{map[string]any{"name": tpl}}}}, vs)
				if args["items"].([]any)[0].(map[string]any)["name"] != "worker" {
					t.Fatal(args)
				}
			case "become":
				yes := true
				_, args := tr.prepareBuiltinArgs(t.Context(), config.Task{Type: "shell", Become: &yes, BecomeUser: tpl}, vs)
				if args["_become_user"] != "worker" {
					t.Fatal(args)
				}
			case "when":
				if ok, err := tr.evaluateWhenConditions(expr, vs); !ok || err != nil {
					t.Fatalf("%v: %v", ok, err)
				}
			case "until":
				if ok, err := evaluateUntil(config.Task{Until: expr}, vs, plugin.Result{}); !ok || err != nil {
					t.Fatalf("%v: %v", ok, err)
				}
			case "loop":
				if items, dict := tr.resolveLoopItems("{{ hostvars }}", vs); !dict || len(items) != 1 {
					t.Fatal(items)
				}
			case "assert":
				vs.Set("check", expr)
				out := tr.executeBuiltinPlugin(t.Context(), nil, config.Server{}, config.Task{Type: "assert", Connection: "local", Args: map[string]any{"that": "{{ check }}"}}, vs)
				if out.engineError != nil || out.taskError != nil {
					t.Fatalf("%+v", out)
				}
			}
			if calls != 1 {
				t.Fatalf("loaded %d times", calls)
			}
		})
	}
}

func TestHostVarsRedactionTiming(t *testing.T) {
	for _, name := range []string{"worker", "token-server"} {
		t.Run(name, func(t *testing.T) {
			server := config.Server{IP: name, User: "ops", Port: 22, Connection: "local", Vars: map[string]any{"value": "late-private"}}
			tr := NewTaskRunner(&config.Config{Servers: []config.Server{server}}, time.Second, logger.NewDiscardLogger(), 1, nil)
			tr.facts = &hostFacts{}
			snapshot := tr.snapshotFacts()
			ctx := context.WithValue(t.Context(), playFactsKey{}, snapshot)
			run, err := tr.startHostPlay(ctx, server, config.Play{}, false)
			if err != nil {
				t.Fatal(err)
			}
			if name == "worker" {
				tr.logger.AddSecrets("late-private")
				if got := run.vars.Get("hostvars.worker.value"); got != "" {
					t.Fatalf("first read exposed a late secret: %v", got)
				}
				return
			}
			tr.prepareBuiltinArgs(ctx, config.Task{Type: "debug", Args: map[string]any{"msg": "literal"}}, run.vars)
			if tr.logger.Redact("late-private") == "late-private" {
				t.Fatal("missing sensitive host name scan")
			}
		})
	}
}

func TestPlayHostvarsImmutableSameStoreCrossStoreExternalAndConcurrent(t *testing.T) {
	sourceDetails := map[string]any{
		"label": "initial",
		"items": []any{"item-0", map[string]any{"nested": "n0"}},
		"tags":  []string{"tag-0", "tag-1"},
	}
	factDetails := map[string]any{
		"state": "fact-initial",
		"nums":  []any{1, 2},
	}
	first := config.Server{
		IP: "web1", User: "ops", Port: 22, Connection: "local",
		Vars: map[string]any{"details": sourceDetails},
	}
	second := config.Server{
		IP: "web2", User: "ops", Port: 22, Connection: "local",
		Vars: map[string]any{"role": "standby"},
	}
	tr := &TaskRunner{
		config:   &config.Config{Servers: []config.Server{first, second}},
		logger:   logger.NewDiscardLogger(),
		runState: runState{facts: &hostFacts{values: map[string]map[string]any{serverKey(first): {"fact_details": factDetails}}}},
	}
	snapshot := tr.snapshotFacts()
	ctx := context.WithValue(t.Context(), playFactsKey{}, snapshot)

	// 外部来源在快照之后被篡改，不得影响快照读取。
	sourceDetails["label"] = "external-var"
	sourceDetails["items"].([]any)[0] = "external-item"
	sourceDetails["items"].([]any)[1].(map[string]any)["nested"] = "external-nested"
	sourceDetails["tags"].([]string)[0] = "external-tag"
	factDetails["state"] = "external-fact"
	factDetails["nums"].([]any)[0] = 999

	run1, err := tr.startHostPlay(ctx, first, config.Play{}, false)
	if err != nil {
		t.Fatal(err)
	}
	run2, err := tr.startHostPlay(ctx, second, config.Play{}, false)
	if err != nil {
		t.Fatal(err)
	}
	// 同一主机再次使用同一快照启动，本地 own facts 也必须隔离。
	run1Again, err := tr.startHostPlay(ctx, first, config.Play{}, false)
	if err != nil {
		t.Fatal(err)
	}
	run1.vars.Get("fact_details").(map[string]any)["state"] = "own-mutated"
	if got := run1Again.vars.Get("fact_details.state"); got != "fact-initial" {
		t.Fatalf("own facts leaked across starts: %v", got)
	}

	// 同 store：篡改 Get / GetAll / ActionVariables 返回值不得污染后续读取。
	hvGet := run1.vars.Get("hostvars").(map[string]any)
	hvGet["web1"].(map[string]any)["details"].(map[string]any)["label"] = "mutated-get"
	hvGet["web1"].(map[string]any)["details"].(map[string]any)["items"].([]any)[1].(map[string]any)["nested"] = "mutated-get"
	hvGet["web1"].(map[string]any)["details"].(map[string]any)["tags"].([]string)[0] = "mutated-get"
	delete(hvGet, "web2")

	hvAll := run1.vars.GetAll()["hostvars"].(map[string]any)
	hvAll["web1"].(map[string]any)["details"].(map[string]any)["label"] = "mutated-getall"
	delete(hvAll, "web2")

	raw, _ := run1.vars.ActionVariables(true, false)
	raw["hostvars"].(map[string]any)["web1"].(map[string]any)["details"].(map[string]any)["label"] = "mutated-action"
	delete(raw["hostvars"].(map[string]any), "web2")

	// 验证同 store 与跨 store 均保持初始不可变值。
	for name, vs := range map[string]*plugin.VariableStore{"same-store": run1.vars, "cross-store": run2.vars} {
		if got := vs.Get("hostvars.web1.details.label"); got != "initial" {
			t.Fatalf("%s label polluted: %v", name, got)
		}
		if got := vs.Get("hostvars.web1.details.items[0]"); got != "item-0" {
			t.Fatalf("%s items[0] polluted: %v", name, got)
		}
		if got := vs.Get("hostvars.web1.details.items[1].nested"); got != "n0" {
			t.Fatalf("%s nested item polluted: %v", name, got)
		}
		if got := vs.Get("hostvars.web1.details.tags").([]string); !reflect.DeepEqual(got, []string{"tag-0", "tag-1"}) {
			t.Fatalf("%s tags polluted: %#v", name, got)
		}
		if got := vs.Get("hostvars.web1.facts.fact_details.state"); got != "fact-initial" {
			t.Fatalf("%s facts polluted: %v", name, got)
		}
		if got := vs.Get("hostvars.web2.role"); got != "standby" {
			t.Fatalf("%s web2 missing or polluted: %v", name, got)
		}
		// 单主机字面量模板渲染。
		vars := vs.VariablesFor("{{ hostvars.web1.details.label }}")
		if rendered := plugin.RenderString("{{ hostvars.web1.details.label }}", vars); rendered != "initial" {
			t.Fatalf("%s template rendered %q, want initial", name, rendered)
		}
	}

	// 并发读取并篡改各自返回的可变拷贝。
	var wg sync.WaitGroup
	for i := range 16 {
		target := run1.vars
		if i%2 == 1 {
			target = run2.vars
		}
		wg.Go(func() {
			for range 20 {
				m := target.Get("hostvars").(map[string]any)
				m["web1"].(map[string]any)["details"].(map[string]any)["label"] = "race-write"
				delete(m, "web2")
				if v := target.Get("hostvars.web1.details.label"); v != "initial" {
					t.Errorf("concurrent read polluted: %v", v)
				}
				if v := target.Get("hostvars.web2.role"); v != "standby" {
					t.Errorf("concurrent read web2 polluted: %v", v)
				}
			}
		})
	}
	wg.Wait()

	// 延迟脱敏：在快照之后注册 secret，单字段、嵌套 map、slice 与全量读取均须脱敏。
	tr.logger.AddSecrets("initial", "item-0", "tag-0")
	if got := run1.vars.Get("hostvars.web1.details.label"); got != "" {
		t.Fatalf("late secret not redacted on single field: %v", got)
	}
	if got := run1.vars.Get("hostvars.web1.details.items[0]"); got != "" {
		t.Fatalf("late secret not redacted on slice element: %v", got)
	}
	if got := run1.vars.Get("hostvars.web1.details.tags").([]string); !reflect.DeepEqual(got, []string{"", "tag-1"}) {
		t.Fatalf("late secret not redacted on []string: %#v", got)
	}
	if _, exists := run1.vars.Get("hostvars.web1.details").(map[string]any)["label"]; exists {
		t.Fatal("late secret key remained in nested map")
	}
	if got := run1.vars.Get("hostvars").(map[string]any)["web1"].(map[string]any)["details"].(map[string]any); got["label"] != nil {
		t.Fatalf("late secret remained in full map: %#v", got)
	}
}
