package executor

import (
	"context"
	"reflect"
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
