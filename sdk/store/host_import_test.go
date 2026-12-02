package store

import (
	"context"
	"slices"
	"testing"
)

func TestImportInventoryAssetsDeduplicatesAndPreservesExisting(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx := context.Background()
	// 预先创建同名分组与已有资产+凭据，验证导入时不覆盖任何既有记录。
	existingGroupID, err := s.CreateGroup(&Group{Name: "web", Vars: `{"keep_var":"original"}`})
	if err != nil {
		t.Fatal(err)
	}
	credID, err := s.CreateSSHCredential(SSHCredential{Name: "ops-cred", User: "ops", Method: "password", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	existingHostID, err := s.CreateHost(&Host{
		Name:         "existing-web",
		IP:           "192.0.2.10",
		Port:         0, // 生效端口应按 global default_port=22 判重
		User:         "keep-user",
		AuthMode:     "credential",
		CredentialID: credID,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := s.ImportInventoryAssets(ctx,
		[]InventoryImportGroupSpec{
			{Name: "web", Vars: `{"keep_var":"should_not_overwrite"}`},
			{Name: "db", Vars: `{"role":"primary"}`},
			{Name: "unused_dup_only", Vars: `{}`},
		},
		[]InventoryImportHostSpec{
			// 与现有主机端口 0 -> 22 重复，应跳过
			{Name: "dup-web", IP: "192.0.2.10", Port: 22, User: "other", GroupNames: []string{"web", "unused_dup_only"}},
			// 新主机，使用同一 IP 但不同端口 2222
			{Name: "web-2222", IP: "192.0.2.10", Port: 2222, User: "deploy", KeyPath: "~/.ssh/id_ed25519", AuthMode: "host", GroupNames: []string{"web", "db"}},
			// 同批重复，应跳过
			{Name: "web-2222-dup", IP: "192.0.2.10", Port: 2222, User: "deploy", GroupNames: []string{"db"}},
		},
	)
	if err != nil {
		t.Fatalf("ImportInventoryAssets failed: %v", err)
	}
	if res.AddedHosts != 1 || res.SkippedDuplicates != 2 || res.CreatedGroups != 1 || res.ReusedGroups != 1 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if !slices.Equal(res.CreatedGroupNames, []string{"db"}) {
		t.Fatalf("unexpected created group names: %v", res.CreatedGroupNames)
	}

	// 验证已有主机和凭据、已有分组变量完全未被修改。
	keptHost, err := s.GetHost(existingHostID)
	if err != nil {
		t.Fatal(err)
	}
	if keptHost.Name != "existing-web" || keptHost.CredentialID != credID || keptHost.AuthMode != "credential" || len(keptHost.Groups()) != 0 {
		t.Fatalf("existing host was modified: %+v", keptHost)
	}
	keptGroup, err := s.GetGroup(existingGroupID)
	if err != nil {
		t.Fatal(err)
	}
	if keptGroup.Vars != `{"keep_var":"original"}` {
		t.Fatalf("existing group vars overwritten: %q", keptGroup.Vars)
	}

	// 验证新增主机已正确关联两个分组且无密码。
	hosts, err := s.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("unexpected hosts count: %v, %v", len(hosts), err)
	}
	var added Host
	for _, h := range hosts {
		if h.ID != existingHostID {
			added = h
		}
	}
	if added.Name != "web-2222" || added.Port != 2222 || added.Password != "" || added.KeyPath != "~/.ssh/id_ed25519" || len(added.Groups()) != 2 {
		t.Fatalf("unexpected added host: %+v", added)
	}
}

func TestImportInventoryAssetsRollsBackOnFailure(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	_, err = s.ImportInventoryAssets(context.Background(),
		[]InventoryImportGroupSpec{{Name: "prod", Vars: `{}`}},
		[]InventoryImportHostSpec{
			{Name: "valid-first", IP: "192.0.2.1", Port: 22, User: "ops", GroupNames: []string{"prod"}},
			{Name: "invalid-second", IP: "not valid host!", Port: 22, User: "ops", GroupNames: []string{"prod"}},
		},
	)
	if err == nil {
		t.Fatal("expected invalid host batch to fail")
	}
	hosts, err := s.ListHosts()
	if err != nil || len(hosts) != 0 {
		t.Fatalf("rollback failed, hosts remain: %+v, %v", hosts, err)
	}
	groups, err := s.ListGroups()
	if err != nil || len(groups) != 0 {
		t.Fatalf("rollback failed, groups remain: %+v, %v", groups, err)
	}
}
