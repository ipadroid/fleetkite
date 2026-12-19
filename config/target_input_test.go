package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetInputErrors(t *testing.T) {
	for _, tc := range []struct{ doc, path string }{
		{"global: bad", "global"},
		{"global: {default_port: '2201'}", "global.default_port"},
		{"global: {default_port: 22.0}", "global.default_port"},
		{"global: {default_port: 0}", "global.default_port"},
		{"global: {default_port: 65536}", "global.default_port"},
		{"global: {become: 'true'}", "global.become"},
		{"global: {strict_host_key_check: null}", "global.strict_host_key_check"},
		{"global: {connection_pool: {max_pool_size: '5'}}", "global.connection_pool.max_pool_size"},
		{"global: {connection_pool: {cleanup_interval: invalid}}", "global.connection_pool.cleanup_interval"},
		{"global: {transfer_security: {allowed_directories: [/srv, false]}}", "global.transfer_security.allowed_directories[1]"},
		{"global: {sensitive: {keywords: [null]}}", "global.sensitive.keywords[0]"},
		{"global: {inventory_script: {timeout: 9223372037}}", "global.inventory_script.timeout"},
		{"global: {default_password: [do-not-print]}", "global.default_password"},
		{"concurrency: '10'", "concurrency"},
		{"servers: host", "servers"},
		{"servers: [{ip: host}, 123]", "servers[1]"},
		{"servers: [{ip: '  '}]", "servers[0].ip"},
		{"servers: [{ip: host, port: -1}]", "servers[0].port"},
		{"servers: [{ip: host, port: '22'}]", "servers[0].port"},
		{"servers: [{ip: host, groups: [prod, 123]}]", "servers[0].groups[1]"},
		{"servers: [{ip: host, use_ssh_agent: 'false'}]", "servers[0].use_ssh_agent"},
		{"servers: [{ip: host, explicit_ssh_auth: 1}]", "servers[0].explicit_ssh_auth"},
		{"servers: [{ip: host, password: 123}]", "servers[0].password"},
		{"plays: [{hosts: [prod]}]", "plays[0].hosts"},
		{"inventory: {web: {vars: [bad]}}", "inventory.web.vars"},
		{"inventory: {web: {hosts: host}}", "inventory.web.hosts"},
		{"inventory: {web: {hosts: [host, 123]}}", "inventory.web.hosts[1]"},
		{"inventory: {web: {hosts: [{host: false}]}}", "inventory.web.hosts[0].host"},
		{"inventory: {web: {hosts: [{host: {port: 65536}}]}}", "inventory.web.hosts[0].host.port"},
		{"inventory: {web: {vars: {default_port: '2201'}}}", "inventory.web.vars.default_port"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			cfg, err := ParseInlineDocument(tc.doc)
			if cfg != nil || err == nil || !strings.Contains(err.Error(), tc.path) || strings.Contains(err.Error(), "do-not-print") {
				t.Fatalf("want error at %s, got %v", tc.path, err)
			}
		})
	}
}

func TestTargetInputCompatibility(t *testing.T) {
	cfg, err := LoadConfigFromYAML(`global:
  default_port: 65535
  use_ssh_agent: true
  strict_host_key_check: false
  proxy_jump: ["ops@bastion:2222"]
  connection_pool: {max_idle_time: 250ms}
  custom_setting: extension
servers:
  - {ip: primary, groups: [prod], vars: {port: "app"}, proxy_jump: null, use_ssh_agent: false}
  - {ip: secondary, port: 1}
  - {ip: other, proxy_jump: []}
`)
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := cfg.GetEffectiveServer(cfg.Servers[0]), cfg.GetEffectiveServer(cfg.Servers[1]), cfg.GetEffectiveServer(cfg.Servers[2])
	if a.Port != 65535 || *a.UseSSHAgent || len(*a.ProxyJump) != 0 || *cfg.Global.StrictHostKeyCheck || a.Vars["port"] != "app" || b.Port != 1 || !*b.UseSSHAgent || (*b.ProxyJump)[0].Port != 2222 || len(*c.ProxyJump) != 0 {
		t.Fatal("explicit SSH settings or inheritance lost")
	}
	if _, err := LoadConfigFromJSON(`{"global":{"default_port":"22"}}`); err == nil {
		t.Fatal("quoted JSON port accepted")
	}
	for _, input := range []string{`{"servers":[{"ip":"host","port":22.0}]}`, `{} {}`, `{} invalid`} {
		if _, err := LoadConfigFromJSON(input); err == nil {
			t.Fatal("invalid JSON configuration accepted")
		}
	}
	cfg, err = LoadConfigFromJSON(`{"vars":{"id":9007199254740993},"global":{"default_port":2201},"servers":[{"ip":"node"}]}`)
	if err != nil || cfg.GetEffectiveServer(cfg.Servers[0]).Port != 2201 || cfg.GlobalVars["id"] != int(9007199254740993) {
		t.Fatalf("valid JSON rejected %v", err)
	}
}

func TestTargetScopedVars(t *testing.T) {
	base := t.TempDir()
	for _, scope := range []string{"group_vars/web.yml", "host_vars/node.yml"} {
		path := filepath.Join(base, scope)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("port: '2222'"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfigWithBase("inventory: {web: {hosts: [node]}}", base); err == nil || !strings.Contains(err.Error(), "port") || !strings.Contains(err.Error(), strings.Split(scope, "/")[0]) {
			t.Fatalf("%s: %v", scope, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInventoryConcreteFieldsWinWithinGroup(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "group_vars")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web.yml"), []byte("default_port: 22\ndefault_user: root\nlabel: custom\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigWithBase("inventory: {web: {vars: {port: 2201, user: deploy}, hosts: [a, b]}}", base)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range cfg.Servers {
		if s.Port != 2201 || s.User != "deploy" || s.Vars["label"] != "custom" {
			t.Fatalf("changed precedence for %s", s.IP)
		}
	}
}
