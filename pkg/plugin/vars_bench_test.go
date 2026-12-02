package plugin

import (
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func BenchmarkVariableStoreVaultReads(b *testing.B) {
	const password = "benchmark-password"
	b.Setenv(util.VaultPassEnv, password)
	value, err := util.Encrypt("benchmark-value", password)
	if err != nil {
		b.Fatal(err)
	}
	vars := NewVariableStore()
	vars.Set("setting", value)
	vars.GetAll()
	b.ReportAllocs()
	for b.Loop() {
		if got := vars.GetAll()["setting"]; got != "benchmark-value" {
			b.Fatalf("unexpected Vault result: %v", got)
		}
	}
}

func TestVariableStoreVaultCacheFollowsPassword(t *testing.T) {
	const password = "test-password"
	t.Setenv(util.VaultPassEnv, password)
	value, err := util.Encrypt("test-value", password)
	if err != nil {
		t.Fatal(err)
	}
	vars := NewVariableStore()
	vars.Set("setting", value)
	if got := vars.Get("setting"); got != "test-value" {
		t.Fatalf("initial decrypt returned %v", got)
	}
	t.Setenv(util.VaultPassEnv, "wrong-password")
	if got := vars.GetAll()["setting"]; got != value {
		t.Fatal("password change returned the cached plaintext")
	}
	t.Setenv(util.VaultPassEnv, password)
	if got := vars.GetAll()["setting"]; got != "test-value" {
		t.Fatal("read failed after restoring the correct password")
	}
}
