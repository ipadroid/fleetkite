package main

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
)

func TestDesktopVaultPassphraseLifecycle(t *testing.T) {
	const environmentPassphrase = "environment fixture"
	const savedPassphrase = " 工作区 fixture "
	const plaintext = " 你好\npassword\n"
	t.Setenv(util.VaultPassEnv, environmentPassphrase)
	t.Cleanup(func() { util.SetVaultPasswordOverride("") })

	app, cleanup := setupTestApp(t)
	defer cleanup()
	checkEncryption := func(app *App, passphrase string) {
		t.Helper()
		ciphertext, err := app.EncryptVaultValue(plaintext)
		if err != nil || !util.IsVaultValue(ciphertext) {
			t.Fatalf("expected CLI-compatible Vault ciphertext, got error %v", err)
		}
		decoded, err := util.Decrypt(ciphertext, passphrase)
		if err != nil || decoded != plaintext {
			t.Fatalf("Vault round trip changed input or used the wrong passphrase: %v", err)
		}
	}

	if app.GetVaultPassSource() != "environment" {
		t.Fatal("expected environment fallback")
	}
	checkEncryption(app, environmentPassphrase)

	if source, err := app.SetVaultPassphrase(savedPassphrase); err != nil || source != "workspace" {
		t.Fatalf("could not activate saved passphrase: %q, %v", source, err)
	}
	if util.VaultPassword() != savedPassphrase {
		t.Fatal("engine did not pick up saved passphrase")
	}
	checkEncryption(app, savedPassphrase)
	var stored string
	if err := app.sdk.Store().DB().QueryRow("SELECT passphrase FROM vault_settings").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "$MINISTORE$v1$") || strings.Contains(stored, savedPassphrase) {
		t.Fatal("expected an encrypted passphrase in SQLite")
	}

	util.SetVaultPasswordOverride("")
	reopened, err := sdk.New(app.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Store().Close()
	restarted := NewApp()
	restarted.sdk = reopened
	if err := restarted.loadVaultPassphrase(); err != nil {
		t.Fatal(err)
	}
	if restarted.GetVaultPassSource() != "workspace" {
		t.Fatal("expected saved passphrase after reopening the workspace")
	}
	checkEncryption(restarted, savedPassphrase)
	if source, err := restarted.SetVaultPassphrase(""); err != nil || source != "environment" {
		t.Fatalf("clearing did not restore the environment fallback: %q, %v", source, err)
	}
	if saved, err := reopened.Store().GetVaultPassphrase(); err != nil || saved != "" {
		t.Fatalf("clearing did not remove the saved passphrase: %v", err)
	}
	checkEncryption(restarted, environmentPassphrase)

	t.Setenv(util.VaultPassEnv, "")
	if restarted.GetVaultPassSource() != "unset" {
		t.Fatal("expected no passphrase after clearing without an environment fallback")
	}
	if _, err := restarted.EncryptVaultValue(plaintext); err == nil {
		t.Fatal("encryption should require a passphrase")
	}
}
