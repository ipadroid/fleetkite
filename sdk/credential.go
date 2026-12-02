package sdk

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk/store"
)

// SSHCredential is safe to expose to the desktop UI. Passwords are write-only.
type SSHCredential struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	User             string `json:"user"`
	Method           string `json:"method"`
	KeyPath          string `json:"key_path"`
	LinkedHosts      int    `json:"linked_hosts"`
	UseSSHAgent      bool   `json:"use_ssh_agent"`
	HasKeyPassphrase bool   `json:"has_key_passphrase"`
}

type SSHCredentialInput struct {
	Name               string `json:"name"`
	User               string `json:"user"`
	Method             string `json:"method"`
	Password           string `json:"password"`
	KeyPath            string `json:"key_path"`
	KeyPassphrase      string `json:"key_passphrase"`
	ClearKeyPassphrase bool   `json:"clear_key_passphrase"`
	UseSSHAgent        bool   `json:"use_ssh_agent"`
}

func (m *InventoryManager) ListSSHCredentials() ([]SSHCredential, error) {
	items, err := m.store.ListSSHCredentials()
	if err != nil {
		return nil, err
	}
	result := make([]SSHCredential, 0, len(items))
	for _, c := range items {
		result = append(result, SSHCredential{ID: c.ID, Name: c.Name, User: c.User, Method: c.Method, KeyPath: c.KeyPath, LinkedHosts: c.LinkedHosts, UseSSHAgent: c.UseSSHAgent, HasKeyPassphrase: c.HasKeyPassphrase})
	}
	return result, nil
}

func (m *InventoryManager) CreateSSHCredential(input SSHCredentialInput) (int64, error) {
	credential, err := validateSSHCredential(input, true)
	if err != nil {
		return 0, err
	}
	return m.store.CreateSSHCredential(credential)
}

func (m *InventoryManager) UpdateSSHCredential(id int64, input SSHCredentialInput) error {
	credential, err := validateSSHCredential(input, false)
	if err != nil {
		return err
	}
	credential.ID = id
	return m.store.UpdateSSHCredential(credential)
}

// TestSSHCredential verifies a draft against a linked host using its known host key.
func (m *InventoryManager) TestSSHCredential(ctx context.Context, id, hostID int64, input SSHCredentialInput) error {
	draft, err := validateSSHCredential(input, false)
	if err != nil {
		return err
	}
	host, err := m.store.GetHost(hostID)
	if err != nil {
		return err
	}
	if host.AuthMode != "credential" || host.CredentialID != id {
		return fmt.Errorf("select a host currently linked to this credential")
	}
	saved, err := m.store.GetSSHCredential(id)
	if err != nil {
		return err
	}
	if draft.Method != "key" && draft.Password == "" {
		draft.Password = saved.Password
		if draft.Password == "" {
			return store.ErrCredentialPasswordRequired
		}
	}
	// Test the new password directly even if the saved private key would also work.
	if !draft.ClearKeyPassphrase && draft.KeyPath != "" && draft.KeyPath == saved.KeyPath && draft.KeyPassphrase == "" {
		draft.KeyPassphrase = saved.KeyPassphrase
	}
	if draft.Method == "both" && input.Password != "" {
		draft.KeyPath, draft.KeyPassphrase, draft.UseSSHAgent = "", "", false
	} else if draft.Method == "both" && draft.KeyPath != "" &&
		(draft.KeyPath != saved.KeyPath || input.KeyPassphrase != "" || draft.ClearKeyPassphrase) {
		draft.Password, draft.UseSSHAgent = "", false
	}
	keyPath, err := expandAssetKeyPath(draft.KeyPath)
	if err != nil {
		return err
	}
	defaults, err := m.store.GetGlobalConfig()
	if err != nil {
		return err
	}
	global := config.GlobalConfig{DefaultPort: defaults.DefaultPort}
	jumps, err := m.resolveAssetJump(host.ID, nil)
	if err != nil {
		return err
	}
	server := global.EffectiveServer(config.Server{IP: host.IP, Port: host.Port, User: draft.User,
		Password: draft.Password, KeyPath: keyPath, KeyPassphrase: draft.KeyPassphrase,
		UseSSHAgent: &draft.UseSSHAgent, ProxyJump: jumps, ExplicitSSHAuth: true})
	options := global.SSHConfig(server)
	options.DialContext, err = m.sshProxyDialer(hostID)
	if err != nil {
		return err
	}
	options.Timeout = 6 * time.Second
	client, err := util.NewSSHClientWithContext(ctx, options)
	if err != nil {
		return err
	}
	return client.Close()
}

func (m *InventoryManager) DeleteSSHCredential(id int64) error {
	return m.store.DeleteSSHCredential(id)
}

func (m *InventoryManager) BindSSHCredential(ids []int64, credentialID int64) error {
	if len(ids) == 0 || credentialID <= 0 {
		return fmt.Errorf("select hosts and an SSH credential")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	return m.store.BindSSHCredential(slices.Compact(ids), credentialID)
}

func (m *InventoryManager) SaveHostAsSSHCredential(hostID int64, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 255 {
		return 0, fmt.Errorf("enter a credential name of up to 255 bytes")
	}
	return m.store.SaveHostAsSSHCredential(hostID, name)
}

func validateSSHCredential(input SSHCredentialInput, creating bool) (store.SSHCredential, error) {
	item := store.SSHCredential{Name: strings.TrimSpace(input.Name), User: strings.TrimSpace(input.User),
		Method: input.Method, UseSSHAgent: input.UseSSHAgent}
	if item.Name == "" || len(item.Name) > 255 || item.User == "" || len(item.User) > 255 {
		return item, fmt.Errorf("enter a name and SSH username of up to 255 bytes")
	}
	switch item.Method {
	case "password", "key", "both":
	default:
		return item, fmt.Errorf("select a supported SSH authentication method")
	}
	if item.Method != "key" {
		item.Password = input.Password
		if creating && item.Password == "" {
			return item, store.ErrCredentialPasswordRequired
		}
	}
	if item.Method != "password" {
		item.KeyPath = strings.TrimSpace(input.KeyPath)
		if item.KeyPath == "" && !item.UseSSHAgent {
			return item, fmt.Errorf("enter a local SSH private key path or enable SSH Agent")
		}
		if item.KeyPath != "" {
			item.KeyPassphrase = input.KeyPassphrase
			item.ClearKeyPassphrase = input.ClearKeyPassphrase && input.KeyPassphrase == ""
		}
	}
	return item, nil
}

func validateHostAuthentication(host *Host, creating bool) error {
	switch host.AuthMode {
	case "", "host", "global":
		if host.CredentialID != 0 {
			return fmt.Errorf("remove the saved credential when switching authentication mode")
		}
		if host.AuthMode == "host" && (strings.TrimSpace(host.User) == "" ||
			(host.Password == "" && host.KeyPath == "" && (creating || !host.KeepPassword))) {
			return fmt.Errorf("enter a username and a password or private key for this host")
		}
	case "credential":
		if host.CredentialID <= 0 {
			return fmt.Errorf("select a saved SSH credential")
		}
	default:
		return fmt.Errorf("invalid SSH authentication mode")
	}
	return nil
}

// resolveAssetSSH supplies exactly one source of SSH authentication for an asset.
func (m *InventoryManager) resolveAssetSSH(host store.Host, cache map[int64]store.SSHCredential) (config.Server, error) {
	server, err := m.resolveAssetAuth(host, cache)
	if err != nil {
		return server, err
	}
	server.ProxyJump, err = m.resolveAssetJump(host.ID, cache)
	if err != nil {
		return server, err
	}
	server.SSHDialContext, err = m.sshProxyDialer(host.ID)
	return server, err
}

func (m *InventoryManager) resolveAssetAuth(host store.Host, cache map[int64]store.SSHCredential) (config.Server, error) {
	server := config.Server{AssetID: host.ID, AssetName: host.Name, IP: host.IP, Port: host.Port}
	switch host.AuthMode {
	case "credential":
		credential, ok := cache[host.CredentialID]
		if !ok {
			var err error
			credential, err = m.store.GetSSHCredential(host.CredentialID)
			if err != nil {
				return server, fmt.Errorf("asset %d: %w", host.ID, err)
			}
			if cache != nil {
				cache[host.CredentialID] = credential
			}
		}
		server.User, server.Password, server.KeyPath = credential.User, credential.Password, credential.KeyPath
		server.KeyPassphrase, server.UseSSHAgent = credential.KeyPassphrase, &credential.UseSSHAgent
		server.ExplicitSSHAuth = true
	case "host", "":
		server.User, server.Password, server.KeyPath = host.User, host.Password, host.KeyPath
		server.ExplicitSSHAuth = host.AuthMode == "host"
	case "global":
		// The caller applies its current workspace or project defaults.
	default:
		return server, fmt.Errorf("asset %d: invalid SSH authentication mode", host.ID)
	}
	keyPath, err := expandAssetKeyPath(server.KeyPath)
	if err != nil {
		return server, fmt.Errorf("asset %d: resolve SSH key path: %w", host.ID, err)
	}
	server.KeyPath = keyPath
	return server, nil
}

func expandAssetKeyPath(path string) (string, error) {
	return util.ResolveLocalPath(path, "")
}
