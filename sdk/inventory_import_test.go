package sdk

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInventoryImport_AnsibleYAML_ChildrenInheritanceAndSafety(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()

	ctx := context.Background()
	dir := t.TempDir()
	invPath := filepath.Join(dir, "hosts.yml")
	content := `
all:
  vars:
    ansible_user: global_ops
    ansible_port: 2202
    ansible_become_pass: should_never_import
  children:
    prod:
      vars:
        env: production
        ansible_user: prod_ops
      children:
        web:
          vars:
            role: web
          hosts:
            web-01:
              ansible_host: 192.0.2.11
              ansible_ssh_private_key_file: /nonexistent/private/key
              ansible_password: host_password_ignored
            web-local:
              ansible_host: 192.0.2.12
              ansible_connection: local
            web-proxy:
              ansible_host: 192.0.2.13
              ansible_ssh_common_args: "-o ProxyCommand=ssh -W %h:%p bastion"
            web-tmpl:
              ansible_host: "{{ dynamic_ip }}"
        db:
          hosts:
            db-01:
              ansible_host: 192.0.2.21
              ansible_port: 2222
              ansible_user: postgres
`
	if err := os.WriteFile(invPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	preview, err := client.Inventory().PreviewInventoryImportFile(ctx, invPath, InventoryFormatAuto)
	if err != nil {
		t.Fatalf("PreviewInventoryImportFile failed: %v", err)
	}
	if preview.Format != InventoryFormatAnsibleYAML {
		t.Fatalf("expected ansible_yaml format, got %s", preview.Format)
	}
	if preview.Summary.Importable != 2 || preview.Summary.Blocked != 3 {
		t.Fatalf("unexpected summary: %+v", preview.Summary)
	}

	// 预览阶段绝不能写入数据库。
	if hosts, err := client.ListHosts(); err != nil || len(hosts) != 0 {
		t.Fatalf("preview modified hosts: %+v, %v", hosts, err)
	}
	if groups, err := client.ListGroups(); err != nil || len(groups) != 0 {
		t.Fatalf("preview modified groups: %+v, %v", groups, err)
	}

	// 检查 children 继承展开在组预览中的体现。
	groupMap := make(map[string]InventoryImportGroupPreview)
	for _, g := range preview.Groups {
		groupMap[g.Name] = g
	}
	prodGroup := groupMap["prod"]
	if !slices.Equal(prodGroup.Children, []string{"db", "web"}) || prodGroup.HostCount != 5 {
		t.Fatalf("unexpected prod group preview: %+v", prodGroup)
	}
	if strings.Contains(prodGroup.Vars, "should_never_import") {
		t.Fatalf("password leaked into group vars preview: %s", prodGroup.Vars)
	}

	// 确认持久化。
	res, err := client.Inventory().ConfirmInventoryImport(ctx, InventoryImportConfirmRequest{
		SourcePath: preview.SourcePath,
		SourceHash: preview.SourceHash,
		Format:     preview.Format,
	})
	if err != nil {
		t.Fatalf("ConfirmInventoryImport failed: %v", err)
	}
	if res.AddedHosts != 2 || res.BlockedEntries != 3 || res.CreatedGroups != 3 {
		t.Fatalf("unexpected confirm result: %+v", res)
	}

	hosts, err := client.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("expected 2 persisted hosts, got %d, err=%v", len(hosts), err)
	}
	groups, err := client.ListGroups()
	if err != nil {
		t.Fatal(err)
	}
	groupNameByID := make(map[int64]string, len(groups))
	for _, g := range groups {
		groupNameByID[g.ID] = g.Name
		if strings.Contains(g.Vars, "should_never_import") {
			t.Fatalf("password leaked into persisted group %s: %s", g.Name, g.Vars)
		}
	}

	byName := make(map[string]Host)
	for _, h := range hosts {
		byName[h.Name] = h
	}
	web01 := byName["web-01"]
	if web01.IP != "192.0.2.11" || web01.Port != 2202 || web01.User != "prod_ops" ||
		web01.KeyPath != "/nonexistent/private/key" || web01.Password != "" || web01.AuthMode != "host" {
		t.Fatalf("unexpected web-01 persisted host: %+v", web01)
	}
	var web01Groups []string
	for _, gid := range web01.Groups {
		web01Groups = append(web01Groups, groupNameByID[gid])
	}
	slices.Sort(web01Groups)
	if !slices.Equal(web01Groups, []string{"prod", "web"}) {
		t.Fatalf("expected web-01 to inherit prod and web groups, got %v", web01Groups)
	}

	db01 := byName["db-01"]
	if db01.IP != "192.0.2.21" || db01.Port != 2222 || db01.User != "postgres" || db01.Password != "" {
		t.Fatalf("unexpected db-01 persisted host: %+v", db01)
	}
}

func TestInventoryImport_AnsibleINI_AndGroupCycleAndDynamicReject(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	ctx := context.Background()
	dir := t.TempDir()

	// 1. 正常 INI + children + vars + 范围/未知节拦截
	iniPath := filepath.Join(dir, "hosts.ini")
	iniContent := `
# comment line
standalone ansible_host=192.0.2.50 ansible_user=solo

[web]
web1 ansible_host=192.0.2.60
web[01:03] ansible_host=192.0.2.61

[web:vars]
ansible_port=2220
ansible_user=www
ansible_ssh_pass=never_keep

[edge:children]
web

[bad:unknown]
ghost ansible_host=192.0.2.70
`
	if err := os.WriteFile(iniPath, []byte(iniContent), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := client.Inventory().PreviewInventoryImportFile(ctx, iniPath, InventoryFormatAuto)
	if err != nil {
		t.Fatalf("Preview INI failed: %v", err)
	}
	if preview.Format != InventoryFormatAnsibleINI {
		t.Fatalf("expected ansible_ini, got %s", preview.Format)
	}
	if preview.Summary.Importable != 2 || preview.Summary.Blocked != 2 {
		t.Fatalf("unexpected INI summary: %+v, issues=%+v", preview.Summary, preview.Issues)
	}

	res, err := client.Inventory().ConfirmInventoryImport(ctx, InventoryImportConfirmRequest{
		SourcePath: preview.SourcePath,
		SourceHash: preview.SourceHash,
		Format:     preview.Format,
	})
	if err != nil {
		t.Fatalf("Confirm INI failed: %v", err)
	}
	if res.AddedHosts != 2 || res.BlockedEntries != 2 {
		t.Fatalf("unexpected INI confirm result: %+v", res)
	}

	hosts, _ := client.ListHosts()
	groups, _ := client.ListGroups()
	gName := map[int64]string{}
	for _, g := range groups {
		gName[g.ID] = g.Name
	}
	var web1 Host
	for _, h := range hosts {
		if h.Name == "web1" {
			web1 = h
		}
	}
	if web1.Port != 2220 || web1.User != "www" || web1.Password != "" {
		t.Fatalf("unexpected web1 from INI: %+v", web1)
	}
	var web1Groups []string
	for _, gid := range web1.Groups {
		web1Groups = append(web1Groups, gName[gid])
	}
	slices.Sort(web1Groups)
	if !slices.Equal(web1Groups, []string{"edge", "web"}) {
		t.Fatalf("expected web1 in [edge web], got %v", web1Groups)
	}

	// 2. 循环 children 组检测（不得死循环且受影响条目 blocked）
	cyclePath := filepath.Join(dir, "cycle.yml")
	cycleYAML := `
a:
  children:
    b:
      hosts:
        h1: { ansible_host: 192.0.2.80 }
b:
  children:
    a: {}
`
	if err := os.WriteFile(cyclePath, []byte(cycleYAML), 0600); err != nil {
		t.Fatal(err)
	}
	cyclePreview, err := client.Inventory().PreviewInventoryImportFile(ctx, cyclePath, InventoryFormatAuto)
	if err != nil {
		t.Fatalf("cycle preview returned error instead of blocking items: %v", err)
	}
	if cyclePreview.Summary.Importable != 0 || cyclePreview.Summary.Blocked != 1 {
		t.Fatalf("expected cyclic host to be blocked: %+v", cyclePreview.Summary)
	}

	// 3. 动态清单脚本 / plugin / JSON _meta 拒绝
	scriptPath := filepath.Join(dir, "dyn.py")
	if err := os.WriteFile(scriptPath, []byte("#!/usr/bin/env python3\nprint('{}')\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Inventory().PreviewInventoryImportFile(ctx, scriptPath, InventoryFormatAuto); err == nil {
		t.Fatal("expected executable shebang script to be rejected")
	}

	pluginYAML := filepath.Join(dir, "aws_ec2.yml")
	if err := os.WriteFile(pluginYAML, []byte("plugin: amazon.aws.aws_ec2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Inventory().PreviewInventoryImportFile(ctx, pluginYAML, InventoryFormatAuto); err == nil {
		t.Fatal("expected dynamic plugin YAML to be rejected")
	}
}

func TestInventoryImport_OpenSSHConfig_SubsetAndBlockedSemantics(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	ctx := context.Background()

	dir := t.TempDir()
	sshPath := filepath.Join(dir, "config")
	sshContent := `
Host *
  ServerAliveInterval 60
  Port 2222

Host app-prod
  HostName 192.0.2.100
  Port 2299
  User deploy
  IdentityFile "/tmp/does-not-exist-key"

Host app-jump
  HostName 192.0.2.101
  User ops
  ProxyCommand ssh -W %h:%p bastion

Host app-include
  HostName 192.0.2.102
  Include extra.conf

Host app-token
  HostName %h.internal.example.com
`
	if err := os.WriteFile(sshPath, []byte(sshContent), 0600); err != nil {
		t.Fatal(err)
	}

	preview, err := client.Inventory().PreviewInventoryImportFile(ctx, sshPath, InventoryFormatAuto)
	if err != nil {
		t.Fatalf("Preview SSH config failed: %v", err)
	}
	if preview.Format != InventoryFormatSSHConfig {
		t.Fatalf("expected ssh_config format, got %s", preview.Format)
	}
	if preview.Summary.Importable != 1 {
		t.Fatalf("expected exactly 1 importable SSH host (app-prod), got %+v, hosts=%+v", preview.Summary, preview.Hosts)
	}
	if preview.Summary.Blocked != 4 {
		t.Fatalf("expected 4 blocked entries (*, app-jump, app-include, app-token), got %+v", preview.Summary)
	}

	res, err := client.Inventory().ConfirmInventoryImport(ctx, InventoryImportConfirmRequest{
		SourcePath: preview.SourcePath,
		SourceHash: preview.SourceHash,
		Format:     preview.Format,
	})
	if err != nil {
		t.Fatalf("Confirm SSH config failed: %v", err)
	}
	if res.AddedHosts != 1 || res.BlockedEntries != 4 {
		t.Fatalf("unexpected SSH confirm result: %+v", res)
	}

	hosts, err := client.ListHosts()
	if err != nil || len(hosts) != 1 {
		t.Fatalf("unexpected hosts: %+v, %v", hosts, err)
	}
	if hosts[0].Name != "app-prod" || hosts[0].IP != "192.0.2.100" || hosts[0].Port != 2222 ||
		hosts[0].User != "deploy" || hosts[0].KeyPath != "/tmp/does-not-exist-key" || hosts[0].AuthMode != "host" {
		t.Fatalf("unexpected SSH imported host: %+v", hosts[0])
	}

	// 测试全局或 Host * 含 ProxyCommand 时，会阻断所有受匹配的显式 Host
	unsafeWildcard := filepath.Join(dir, "proxy_wildcard_config")
	if err := os.WriteFile(unsafeWildcard, []byte(`
Host app-affected
  HostName 192.0.2.120
  User ops

Host *
  ProxyCommand nc -X connect -x 127.0.0.1:8080 %h %p
`), 0600); err != nil {
		t.Fatal(err)
	}
	unsafePreview, err := client.Inventory().PreviewInventoryImportFile(ctx, unsafeWildcard, InventoryFormatSSHConfig)
	if err != nil {
		t.Fatal(err)
	}
	if unsafePreview.Summary.Importable != 0 || unsafePreview.Summary.Blocked != 2 {
		t.Fatalf("expected Host * ProxyCommand to block affected host: %+v", unsafePreview.Summary)
	}
}

func TestInventoryImport_OpenSSHUnresolvedSettingsBlockAliases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
		code   string
	}{
		{"global include", "Include local.conf\nHost app\n HostName 192.0.2.2\n", "unsupported_include"},
		{"conditional user", "Host app\n HostName 192.0.2.2\nMatch host app\n User another\n", "unsupported_match"},
		{"repeated alias proxy", "Host app\n HostName 192.0.2.2\nHost APP\n ProxyJump bastion\n", "unsupported_directive"},
		{"host key alias", "Host app\n HostName 192.0.2.2\n HostKeyAlias another\n", "unsupported_directive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hosts, _, err := parseSSHConfigInventory([]byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			for _, host := range hosts {
				if host.Alias == "app" && host.BlockedCode == tc.code {
					return
				}
			}
			t.Fatalf("expected explicit alias to be blocked with %q, got %+v", tc.code, hosts)
		})
	}
}

func TestInventoryImport_DeduplicationRaceAndFailNoWrite(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	ctx := context.Background()

	// 全局默认端口设为 2200，验证 port=0 与 port=2200 的判重一致性
	if err := client.UpdateGlobalConfig(&GlobalConfig{DefaultPort: 2200, DefaultUser: "root"}); err != nil {
		t.Fatal(err)
	}
	existingID, err := client.CreateHost(&Host{Name: "keep-me", IP: "192.0.2.10", Port: 0, User: "keep"})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	invPath := filepath.Join(dir, "race.ini")
	if err := os.WriteFile(invPath, []byte(`
[apps]
dup_existing ansible_host=192.0.2.10 ansible_port=2200 ansible_user=override
first_new ansible_host=192.0.2.11 ansible_port=2200 ansible_user=u1
dup_in_file ansible_host=192.0.2.11 ansible_port=2200 ansible_user=u2
race_new ansible_host=192.0.2.12 ansible_port=2200 ansible_user=u3
`), 0600); err != nil {
		t.Fatal(err)
	}

	preview, err := client.Inventory().PreviewInventoryImportFile(ctx, invPath, InventoryFormatAuto)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Summary.Importable != 2 || preview.Summary.Duplicates != 2 {
		t.Fatalf("unexpected preview summary: %+v", preview.Summary)
	}

	// 模拟竞态：在预览后、确认前，另一并发操作向数据库插入了 race_new (192.0.2.12:2200) 和同名组 apps
	raceGroupID, err := client.CreateGroup(&Group{Name: "apps", Vars: `{"owner":"existing"}`})
	if err != nil {
		t.Fatal(err)
	}
	raceHostID, err := client.CreateHost(&Host{Name: "concurrent-host", IP: "192.0.2.12", Port: 2200, User: "conc"})
	if err != nil {
		t.Fatal(err)
	}

	// 若尝试强选 blocked/不存在，或文件已被外部修改，均应失败不写
	if err := os.WriteFile(invPath, []byte("[apps]\ntampered ansible_host=192.0.2.99\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Inventory().ConfirmInventoryImport(ctx, InventoryImportConfirmRequest{
		SourcePath: preview.SourcePath,
		SourceHash: preview.SourceHash,
	}); err == nil {
		t.Fatal("expected modified file after preview to fail hash check")
	}

	// 恢复原文件后重新预览并确认：事务内应再次判重，跳过并发插入的 192.0.2.12 并复用 apps 分组，只写入 first_new
	if err := os.WriteFile(invPath, []byte(`
[apps]
dup_existing ansible_host=192.0.2.10 ansible_port=2200 ansible_user=override
first_new ansible_host=192.0.2.11 ansible_port=2200 ansible_user=u1
dup_in_file ansible_host=192.0.2.11 ansible_port=2200 ansible_user=u2
race_new ansible_host=192.0.2.12 ansible_port=2200 ansible_user=u3
`), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := client.Inventory().ConfirmInventoryImport(ctx, InventoryImportConfirmRequest{
		SourcePath: preview.SourcePath,
		SourceHash: preview.SourceHash,
	})
	if err != nil {
		t.Fatalf("ConfirmInventoryImport failed: %v", err)
	}
	if res.AddedHosts != 1 || res.SkippedDuplicates != 3 || res.ReusedGroups != 1 || res.CreatedGroups != 0 {
		t.Fatalf("unexpected race confirm result: %+v", res)
	}

	// 校验既有资产和组变量完全未被覆盖
	kept, _ := client.GetHost(existingID)
	if kept.Name != "keep-me" || kept.User != "keep" {
		t.Fatalf("existing host overwritten: %+v", kept)
	}
	conc, _ := client.GetHost(raceHostID)
	if conc.Name != "concurrent-host" || conc.User != "conc" {
		t.Fatalf("concurrent host overwritten: %+v", conc)
	}
	keptGroup, _ := client.GetGroup(raceGroupID)
	if keptGroup.Vars != `{"owner":"existing"}` {
		t.Fatalf("existing group vars overwritten: %q", keptGroup.Vars)
	}
}
