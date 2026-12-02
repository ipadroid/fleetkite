package executor

import (
	"context"
	"reflect"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestPlayHostvarsIsolation(t *testing.T) {
	first := config.Server{IP: "2001:db8::1", User: "ops", Port: 22, Connection: "local"}
	second := config.Server{IP: "192.0.2.10", User: "ops", Port: 22, Connection: "local"}
	third := config.Server{IP: second.IP, User: "ops", Port: 2222, Connection: "local"}
	value := map[string]any{"samples": []any{map[string]any{"label": "cached"}}}
	tr := &TaskRunner{
		config: &config.Config{Servers: []config.Server{first, second, third}},
		logger: logger.NewDiscardLogger(),
		facts:  &hostFacts{values: map[string]map[string]any{serverKey(first): {"details": value}}},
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
		config: &config.Config{Servers: []config.Server{server}},
		logger: logger.NewDiscardLogger(),
		facts:  &hostFacts{},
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
