package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ipadroid/fleetkite/sdk"
)

func TestApp_InventoryImportPreviewAndConfirm(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()

	// 预设一个已有主机和凭据，确认导入不会覆盖，也不会暴露密码。
	credID, err := app.CreateSSHCredential(sdk.SSHCredentialInput{
		Name: "existing-cred", User: "admin", Method: "password", Password: "secret-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.CreateHost(&sdk.Host{
		Name: "keep-host", IP: "192.0.2.10", Port: 22, AuthMode: "credential", CredentialID: credID,
	}); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(t.TempDir(), "inventory.yml")
	if err := os.WriteFile(file, []byte(`
prod:
  children:
    web:
      hosts:
        keep-dup:
          ansible_host: 192.0.2.10
        app-1:
          ansible_host: 192.0.2.11
          ansible_user: deploy
          ansible_port: 2222
          ansible_ssh_private_key_file: ~/.ssh/id_ed25519
          ansible_password: ignored-password
        app-2:
          ansible_host: 192.0.2.12
          ansible_user: ops
`), 0600); err != nil {
		t.Fatal(err)
	}

	preview, err := app.PreviewInventoryImportFile(file, "")
	if err != nil {
		t.Fatalf("PreviewInventoryImportFile failed: %v", err)
	}
	if preview.Summary.Importable != 2 || preview.Summary.Duplicates != 1 || len(preview.Groups) != 2 {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	// 仅选择 app-1 提交确认。
	var selected []string
	for _, h := range preview.Hosts {
		if h.Alias == "app-1" {
			selected = append(selected, h.EntryKey)
		}
	}
	res, err := app.ConfirmInventoryImport(sdk.InventoryImportConfirmRequest{
		SourcePath:   preview.SourcePath,
		SourceHash:   preview.SourceHash,
		Format:       preview.Format,
		SelectedKeys: selected,
		HasSelection: true,
	})
	if err != nil {
		t.Fatalf("ConfirmInventoryImport failed: %v", err)
	}
	if res.AddedHosts != 1 || res.SkippedDuplicates != 1 || res.CreatedGroups != 2 {
		t.Fatalf("unexpected import result: %+v", res)
	}

	hosts, err := app.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("expected 2 hosts after selective import, got %+v, %v", hosts, err)
	}
	for _, h := range hosts {
		if h.Password != "" || h.HasPassword {
			t.Fatalf("imported or existing host leaked password: %+v", h)
		}
		if h.IP == "192.0.2.10" && (h.Name != "keep-host" || h.CredentialID != credID) {
			t.Fatalf("existing host overwritten: %+v", h)
		}
	}
}
