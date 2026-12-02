package sdk

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestSSHCredentialsAcrossAssetOperations(t *testing.T) {
	const oldPassword = "fixture-older-credential"
	const newPassword = "fixture-rotated-credential"
	var rotated atomic.Bool
	host, port, key, attempts := sdkReviewSSHWithOptions(t, func(user, supplied string) bool {
		if rotated.Load() {
			return user == "shared-user" && supplied == newPassword
		}
		return user == "shared-user" && supplied == oldPassword
	}, func(newChannel ssh.NewChannel) {
		channel, requests, err := newChannel.Accept()
		if err != nil {
			return
		}
		defer channel.Close()
		for request := range requests {
			var payload struct{ Command string }
			if request.Type != "exec" || ssh.Unmarshal(request.Payload, &payload) != nil {
				_ = request.Reply(false, nil)
				continue
			}
			_ = request.Reply(true, nil)
			switch payload.Command {
			case "cat /etc/os-release":
				_, _ = io.WriteString(channel, "PRETTY_NAME=Credential Test Linux\n")
			case "hostname":
				_, _ = io.WriteString(channel, "credential-fixture\n")
			}
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			return
		}
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))}, key)
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	client, finish := setupTestSDK(t)
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defaults := GlobalConfig{DefaultUser: "wrong-global-user", DefaultPassword: "fixture-global-secret",
		DefaultKeyPath: filepath.Join(home, "unusable-key")}
	if err := client.UpdateGlobalConfig(&defaults); err != nil {
		t.Fatal(err)
	}
	m := client.Inventory()
	first, err := client.CreateHost(&Host{IP: host, Port: port, User: "original-user", Password: "original-secret", Name: "one"})
	if err != nil {
		t.Fatal(err)
	}
	passwordInput := SSHCredentialInput{Name: "Shared", User: "shared-user", Method: "password", Password: oldPassword}
	id, err := m.CreateSSHCredential(passwordInput)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.BindSSHCredential([]int64{first, first + 1000}, id); !errors.Is(err, store.ErrHostNotFound) {
		t.Fatalf("expected whole binding to fail: %v", err)
	}
	if saved, err := client.GetHost(first); err != nil || saved.CredentialID != 0 {
		t.Fatal("failed batch left a binding", err)
	}
	if err := m.TestSSHCredential(ctx, id, first, passwordInput); err == nil || attempts.Load() != 0 {
		t.Fatal("trial unexpectedly reached an unbound host", err)
	}
	if err := m.BindSSHCredential([]int64{first, first}, id); err != nil {
		t.Fatal(err)
	}
	second, err := client.CreateHost(&Host{IP: host, Port: port, AuthMode: "credential", CredentialID: id, Name: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteSSHCredential(id); !errors.Is(err, store.ErrCredentialInUse) {
		t.Fatal("active credential deletion was not rejected", err)
	}
	list, err := m.ListSSHCredentials()
	if err != nil || len(list) != 1 || list[0].LinkedHosts != 2 {
		t.Fatal("incorrect usage count", list, err)
	}
	var ciphertext string
	if err := client.Store().DB().QueryRow("SELECT password FROM ssh_credentials WHERE id=?", id).Scan(&ciphertext); err != nil || ciphertext == oldPassword || ciphertext == "" {
		t.Fatal("incorrect password storage", err)
	}
	if err := m.TestConnection(ctx, first); err != nil {
		t.Fatal("SSH probe:", err)
	}
	conn, _, err := m.OpenHostTerminal(ctx, second)
	if err != nil {
		t.Fatal("terminal:", err)
	}
	_ = conn.Close()
	profile, err := m.CollectHostProfile(ctx, second)
	if err != nil || profile.Facts.Hostname != "credential-fixture" {
		t.Fatal("host profile:", err)
	}

	passwordInput.Password = newPassword
	if err := m.TestSSHCredential(ctx, id, first, passwordInput); err == nil {
		t.Fatal("trial accepted an incorrect draft password")
	}
	rotated.Store(true)
	if err := m.TestSSHCredential(ctx, id, first, passwordInput); err != nil {
		t.Fatal("trial with rotated password:", err)
	}
	if saved, err := client.Store().GetSSHCredential(id); err != nil || saved.Password != oldPassword {
		t.Fatal("trial modified the saved password", err)
	}
	if err := m.UpdateSSHCredential(id, passwordInput); err != nil {
		t.Fatal(err)
	}
	passwordInput.Password = ""
	passwordInput.Name = "Renamed shared"
	if err := m.UpdateSSHCredential(id, passwordInput); err != nil {
		t.Fatal(err)
	}
	project, err := client.CreateProject(&Project{Name: "shared credentials run", Config: "plays: [{hosts: all, tasks: [{type: debug, args: {msg: fixture}}]}]"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Runner().Execute(ctx, project, nil); err != nil {
		t.Fatal("playbook:", err)
	}
	finished := make(chan Progress, 1)
	if _, err := client.Runner().StartAdHoc(ctx, []int64{first, second}, "true", func(progress Progress) {
		if strings.HasPrefix(progress.Type, "execution_") {
			finished <- progress
		}
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case final := <-finished:
		if final.Status != "success" {
			t.Fatal("ad hoc:", final.Err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if attempts.Load() != 9 {
		t.Fatalf("want 9 connection attempts, got %d", attempts.Load())
	}

	for _, include := range []bool{false, true} {
		var bundle bytes.Buffer
		if err := client.WriteProjectBundle(&bundle, project, include); err != nil {
			t.Fatal(err)
		}
		archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
		if err != nil {
			t.Fatal(err)
		}
		configFile, err := archive.Open("playbook.yml")
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(configFile)
		_ = configFile.Close()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(text, []byte(newPassword)) != include || bytes.Contains(text, []byte("original-secret")) {
			t.Fatal("export did not honor password inclusion setting")
		}
		cfg, err := config.LoadConfigFromYAML(string(text))
		if err != nil {
			t.Fatal(err)
		}
		for _, server := range cfg.Servers {
			effective := cfg.GetEffectiveServer(server)
			if effective.User != "shared-user" || !effective.ExplicitSSHAuth || effective.KeyPath != "" || (effective.Password == newPassword) != include {
				t.Fatal("portable configuration changed explicit authentication")
			}
		}
	}

	for _, hostID := range []int64{first, second} {
		item, err := client.GetHost(hostID)
		if err != nil {
			t.Fatal(err)
		}
		item.AuthMode, item.CredentialID = "global", 0
		if err := client.UpdateHost(hostID, item); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.DeleteSSHCredential(id); err != nil {
		t.Fatal(err)
	}
	item, err := client.GetHost(first)
	if err != nil || item.Password != "original-secret" {
		t.Fatal("binding overwrote individual host settings", err)
	}
}

func TestSaveHostSSHCredentialAndAuthenticateFromOlderRecord(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	m := client.Inventory()
	host, err := client.CreateHost(&Host{IP: "192.0.2.10", User: "ops", Password: "legacy-fixture", KeyPath: "~/.ssh/fixture"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := m.SaveHostAsSSHCredential(host, "Imported")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveHostAsSSHCredential(host, "Second"); !errors.Is(err, store.ErrHostCredentialUnavailable) {
		t.Fatal(err)
	}
	cred, err := client.Store().GetSSHCredential(id)
	if err != nil || cred.Method != "both" || cred.Password != "legacy-fixture" {
		t.Fatal("could not migrate individual password and key", err)
	}
	c, _, err := m.hostSSHConfig(host)
	if err != nil || c.User != "ops" || c.Password != "legacy-fixture" || !filepath.IsAbs(c.KeyPath) {
		t.Fatal("incorrect migrated credential", err)
	}
}

func TestSSHKeyPassphraseAndSavedJumpRoute(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	m := client.Inventory()
	input := SSHCredentialInput{Name: "Encrypted key", User: "ops", Method: "key", KeyPath: "~/.ssh/test-key",
		KeyPassphrase: "fixture-passphrase", UseSSHAgent: true}
	credential, err := m.CreateSSHCredential(input)
	if err != nil {
		t.Fatal(err)
	}
	var sealed string
	err = client.Store().DB().QueryRow("SELECT key_passphrase FROM ssh_credentials WHERE id=?", credential).Scan(&sealed)
	if err != nil || sealed == input.KeyPassphrase || sealed == "" {
		t.Fatal("private key passphrase must be encrypted at rest", err)
	}
	items, err := m.ListSSHCredentials()
	if err != nil || len(items) != 1 || !items[0].HasKeyPassphrase || !items[0].UseSSHAgent {
		t.Fatal("credential metadata lost", err)
	}
	jump, err := client.CreateHost(&Host{IP: "192.0.2.50", Port: 2200, AuthMode: "credential", CredentialID: credential})
	if err != nil {
		t.Fatal(err)
	}
	target, err := client.CreateHost(&Host{IP: "192.0.2.51", User: "ops", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSSHProxy(target, SSHProxyInput{Protocol: "ssh_jump", JumpHostID: jump}); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSSHProxy(jump, SSHProxyInput{Protocol: "ssh_jump", JumpHostID: target}); err == nil {
		t.Fatal("cycle was accepted")
	}
	c, _, err := m.hostSSHConfig(target)
	if err != nil || len(c.ProxyJump) != 1 || c.ProxyJump[0].Host != "192.0.2.50" || c.ProxyJump[0].Port != 2200 ||
		c.ProxyJump[0].KeyPassphrase != input.KeyPassphrase || !c.ProxyJump[0].UseSSHAgent || !c.ProxyJump[0].StrictHostKeyCheck {
		t.Fatal("resolved jump missing required settings", err)
	}
	input.KeyPassphrase = ""
	if err := m.UpdateSSHCredential(credential, input); err != nil {
		t.Fatal(err)
	}
	saved, err := client.Store().GetSSHCredential(credential)
	if err != nil || !saved.HasKeyPassphrase {
		t.Fatal("saving unrelated fields removed the key passphrase", err)
	}
	input.ClearKeyPassphrase = true
	if err := m.UpdateSSHCredential(credential, input); err != nil {
		t.Fatal(err)
	}
	saved, err = client.Store().GetSSHCredential(credential)
	if err != nil || saved.HasKeyPassphrase {
		t.Fatal("could not clear the key passphrase", err)
	}
}
