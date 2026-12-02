package config

import (
	"testing"
)

func TestParseInventory_NewFormat(t *testing.T) {
	// Test new Ansible-style inventory format
	raw := map[string]interface{}{
		"all": map[string]interface{}{
			"vars": map[string]interface{}{
				"default_user":   "root",
				"default_password": "global_pass",
			},
			"hosts": []interface{}{"192.168.1.10", "192.168.1.11"},
		},
		"web": map[string]interface{}{
			"vars": map[string]interface{}{
				"http_port": 80,
				"password":  "web_pass",
			},
			"hosts": []interface{}{"192.168.1.20", "192.168.1.21"},
		},
		"db": map[string]interface{}{
			"vars": map[string]interface{}{
				"db_port": 5432,
			},
			"hosts": []interface{}{"192.168.1.30"},
		},
	}

	inv, err := ParseInventory(raw)
	if err != nil {
		t.Fatalf("ParseInventory failed: %v", err)
	}

	// Check all group
	all, ok := inv["all"]
	if !ok {
		t.Fatal("all group not found")
	}
	if all.Vars["default_user"] != "root" {
		t.Errorf("all.default_user = %v, want root", all.Vars["default_user"])
	}
	if all.Vars["default_password"] != "global_pass" {
		t.Errorf("all.default_password = %v, want global_pass", all.Vars["default_password"])
	}
	if len(all.Hosts) != 2 {
		t.Errorf("all.Hosts len = %d, want 2", len(all.Hosts))
	}

	// Check web group
	web, ok := inv["web"]
	if !ok {
		t.Fatal("web group not found")
	}
	if web.Vars["http_port"] != 80 {
		t.Errorf("web.http_port = %v, want 80", web.Vars["http_port"])
	}
	if web.Vars["password"] != "web_pass" {
		t.Errorf("web.password = %v, want web_pass", web.Vars["password"])
	}
	if len(web.Hosts) != 2 {
		t.Errorf("web.Hosts len = %d, want 2", len(web.Hosts))
	}

	// Check db group
	db, ok := inv["db"]
	if !ok {
		t.Fatal("db group not found")
	}
	if db.Vars["db_port"] != 5432 {
		t.Errorf("db.db_port = %v, want 5432", db.Vars["db_port"])
	}
}

func TestExpandInventoryHosts_SingleIP(t *testing.T) {
	hosts := []string{"192.168.1.10"}
	result := ExpandInventoryHosts(hosts)
	if len(result) != 1 {
		t.Errorf("ExpandInventoryHosts(%v) len = %d, want 1", hosts, len(result))
	}
	if result[0] != "192.168.1.10" {
		t.Errorf("result[0] = %s, want 192.168.1.10", result[0])
	}
}

func TestExpandInventoryHosts_IPRange(t *testing.T) {
	hosts := []string{"192.168.1.10-12"}
	result := ExpandInventoryHosts(hosts)
	if len(result) != 3 {
		t.Errorf("ExpandInventoryHosts(%v) len = %d, want 3", hosts, len(result))
	}
	expected := []string{"192.168.1.10", "192.168.1.11", "192.168.1.12"}
	for i, exp := range expected {
		if result[i] != exp {
			t.Errorf("result[%d] = %s, want %s", i, result[i], exp)
		}
	}
}

func TestExpandInventoryHosts_Mixed(t *testing.T) {
	hosts := []string{"192.168.1.10", "192.168.1.20-22"}
	result := ExpandInventoryHosts(hosts)
	if len(result) != 4 {
		t.Errorf("ExpandInventoryHosts(%v) len = %d, want 4", hosts, len(result))
	}
}

func TestExpandInventoryHosts_Deduplication(t *testing.T) {
	hosts := []string{"192.168.1.10", "192.168.1.10", "192.168.1.11"}
	result := ExpandInventoryHosts(hosts)
	if len(result) != 2 {
		t.Errorf("ExpandInventoryHosts(%v) len = %d, want 2 (deduped)", hosts, len(result))
	}
}

func TestResolveServersFromInventory(t *testing.T) {
	cfg := &Config{
		Inventory: Inventory{
			"all": {
				Vars: map[string]interface{}{
					"default_user":   "root",
					"default_password": "global_pass",
				},
				Hosts: []string{},
			},
			"web": {
				Vars: map[string]interface{}{
					"password": "web_pass",
				},
				Hosts: []string{"192.168.1.10", "192.168.1.11"},
			},
			"db": {
				Vars: map[string]interface{}{
					"password": "db_pass",
				},
				Hosts: []string{"192.168.1.20"},
			},
		},
	}

	err := cfg.ResolveServersFromInventory()
	if err != nil {
		t.Fatalf("ResolveServersFromInventory failed: %v", err)
	}

	if len(cfg.Servers) != 3 {
		t.Fatalf("cfg.Servers len = %d, want 3", len(cfg.Servers))
	}

	// Check that passwords are correctly inherited
	serverMap := make(map[string]Server)
	for _, s := range cfg.Servers {
		serverMap[s.IP] = s
	}

	web1 := serverMap["192.168.1.10"]
	if web1.Password != "web_pass" {
		t.Errorf("web1.Password = %s, want web_pass", web1.Password)
	}
	if web1.User != "root" {
		t.Errorf("web1.User = %s, want root", web1.User)
	}

	db1 := serverMap["192.168.1.20"]
	if db1.Password != "db_pass" {
		t.Errorf("db1.Password = %s, want db_pass", db1.Password)
	}
}

func TestGetGroupVars(t *testing.T) {
	cfg := &Config{
		Inventory: Inventory{
			"all": {
				Vars: map[string]interface{}{
					"default_user":   "root",
					"default_password": "global_pass",
					"all_var":        "all_value",
				},
				Hosts: []string{},
			},
			"web": {
				Vars: map[string]interface{}{
					"password":  "web_pass",
					"web_var":   "web_value",
					"all_var":   "web_overrides_all", // Override all_var
				},
				Hosts: []string{"192.168.1.10"},
			},
		},
	}

	vars := cfg.GetGroupVars("web")
	if vars["default_user"] != "root" {
		t.Errorf("vars[default_user] = %v, want root", vars["default_user"])
	}
	if vars["web_var"] != "web_value" {
		t.Errorf("vars[web_var] = %v, want web_value", vars["web_var"])
	}
	if vars["all_var"] != "web_overrides_all" {
		t.Errorf("vars[all_var] = %v, want web_overrides_all", vars["all_var"])
	}
	if vars["password"] != "web_pass" {
		t.Errorf("vars[password] = %v, want web_pass", vars["password"])
	}
}

func TestGetHostGroups(t *testing.T) {
	cfg := &Config{
		Inventory: Inventory{
			"all": {
				Vars:  map[string]interface{}{},
				Hosts: []string{"192.168.1.10"},
			},
			"web": {
				Vars:  map[string]interface{}{},
				Hosts: []string{"192.168.1.10", "192.168.1.11"},
			},
			"db": {
				Vars:  map[string]interface{}{},
				Hosts: []string{"192.168.1.20"},
			},
		},
	}

	// 192.168.1.10 is in both "all" and "web" groups
	groups := cfg.GetHostGroups("192.168.1.10")
	if len(groups) != 1 {
		t.Errorf("GetHostGroups(192.168.1.10) len = %d, want 1 (web only, all group skipped)", len(groups))
	}

	// 192.168.1.20 is only in "db" group
	groups = cfg.GetHostGroups("192.168.1.20")
	if len(groups) != 1 {
		t.Errorf("GetHostGroups(192.168.1.20) len = %d, want 1", len(groups))
	}

	// 192.168.1.11 is only in "web" group
	groups = cfg.GetHostGroups("192.168.1.11")
	if len(groups) != 1 {
		t.Errorf("GetHostGroups(192.168.1.11) len = %d, want 1", len(groups))
	}

	// 192.168.1.99 is not in any group
	groups = cfg.GetHostGroups("192.168.1.99")
	if len(groups) != 0 {
		t.Errorf("GetHostGroups(192.168.1.99) len = %d, want 0", len(groups))
	}
}