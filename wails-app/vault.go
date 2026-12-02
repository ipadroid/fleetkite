package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func (a *App) loadVaultPassphrase() error {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	passphrase, err := a.sdk.Store().GetVaultPassphrase()
	if err != nil {
		return err
	}
	util.SetVaultPasswordOverride(passphrase)
	a.vaultSaved = passphrase != ""
	return nil
}

// GetVaultPassSource returns only the origin of the active Vault passphrase.
func (a *App) GetVaultPassSource() string {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	return a.vaultPassSource()
}

func (a *App) vaultPassSource() string {
	if a.vaultSaved {
		return "workspace"
	}
	if os.Getenv(util.VaultPassEnv) != "" {
		return "environment"
	}
	return "unset"
}

// SetVaultPassphrase updates the workspace passphrase and returns its active source.
func (a *App) SetVaultPassphrase(passphrase string) (string, error) {
	if a.sdk == nil {
		return "", errors.New("workspace is unavailable")
	}
	if strings.ContainsRune(passphrase, 0) {
		return "", errors.New("Vault passphrase cannot contain NUL")
	}
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	if err := a.sdk.Store().SetVaultPassphrase(passphrase); err != nil {
		return "", err
	}
	util.SetVaultPasswordOverride(passphrase)
	a.vaultSaved = passphrase != ""
	return a.vaultPassSource(), nil
}

// EncryptVaultValue produces ciphertext in the same format as fleetkite vault encrypt.
func (a *App) EncryptVaultValue(plaintext string) (string, error) {
	password := util.VaultPassword()
	if password == "" {
		return "", fmt.Errorf("set a Vault passphrase or %s first", util.VaultPassEnv)
	}
	return util.Encrypt(plaintext, password)
}
