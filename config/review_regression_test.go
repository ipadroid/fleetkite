package config

import "testing"

func TestReviewConfigPreservesExecutionControls(t *testing.T) {
	cfg, err := LoadConfigFromYAML(`global:
  transfer_security:
    max_file_size: 9
    allowed_directories: [/srv/app]
  connection_pool:
    max_pool_size: 2
plays:
  - hosts: all
    serial: 2
    tasks:
      - name: secret
        type: shell
        no_log: true
        diff: false
        args: {command: hello}
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Global.TransferSecurity.MaxFileSize != 9 || cfg.Global.TransferSecurity.AllowedDirectories[0] != "/srv/app" || cfg.Global.ConnectionPool.MaxPoolSize != 2 {
		t.Fatal("security settings ignored")
	}
	task := cfg.Plays[0].Tasks[0]
	if !task.NoLog || task.Diff == nil || *task.Diff || cfg.Plays[0].Serial != 2 {
		t.Fatal("execution controls ignored")
	}
	array, err := LoadConfigFromYAML("- name: first\n  hosts: all\n  tasks: []\n- name: second\n  hosts: all\n  tasks: []")
	if err != nil || len(array.Plays) != 2 {
		t.Fatalf("array playbook rejected: %v", err)
	}
}
