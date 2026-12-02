package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk/store"
)

// InventoryManager manages hosts and groups
type InventoryManager struct {
	store *store.Store
}

// NewInventoryManager creates a new InventoryManager
func NewInventoryManager(s *store.Store) *InventoryManager {
	return &InventoryManager{store: s}
}

// CreateHost creates a new host
func (m *InventoryManager) CreateHost(ctx context.Context, host *Host) (int64, error) {
	if err := validateHostAuthentication(host, true); err != nil {
		return 0, err
	}
	gids := host.Groups
	varsStr := host.Vars
	if len(gids) > 0 && (varsStr == "" || varsStr == "{}") {
		vb, _ := json.Marshal(map[string]interface{}{"groups": gids})
		varsStr = string(vb)
	}
	storeHost := &store.Host{
		Name:         host.Name,
		Notes:        host.Notes,
		IP:           host.IP,
		Port:         host.Port,
		User:         host.User,
		Password:     host.Password,
		KeepPassword: host.KeepPassword,
		AuthMode:     host.AuthMode,
		CredentialID: host.CredentialID,
		KeyPath:      host.KeyPath,
		GroupIDs:     gids,
		Vars:         varsStr,
	}
	if len(storeHost.GroupIDs) == 0 && storeHost.Vars != "" {
		storeHost.GroupIDs = storeHost.Groups()
	}
	id, err := m.store.CreateHost(storeHost)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// GetHost retrieves a host by ID
func (m *InventoryManager) GetHost(ctx context.Context, id int64) (*Host, error) {
	h, err := m.store.GetHost(id)
	if err != nil {
		return nil, err
	}
	gids := h.GroupIDs
	if len(gids) == 0 {
		gids = h.Groups()
	}
	varsStr := h.Vars
	if len(gids) > 0 {
		vb, _ := json.Marshal(map[string]interface{}{"groups": gids})
		varsStr = string(vb)
	}
	return &Host{
		ID:           h.ID,
		Name:         h.Name,
		Notes:        h.Notes,
		ProfileOS:    h.ProfileOS,
		IP:           h.IP,
		Port:         h.Port,
		User:         h.User,
		Password:     h.Password,
		AuthMode:     h.AuthMode,
		CredentialID: h.CredentialID,
		KeyPath:      h.KeyPath,
		Groups:       gids,
		Vars:         varsStr,
	}, nil
}

// ListHosts retrieves all hosts
func (m *InventoryManager) ListHosts(ctx context.Context) ([]Host, error) {
	hosts, err := m.store.ListHosts()
	if err != nil {
		return nil, err
	}
	result := make([]Host, len(hosts))
	for i, h := range hosts {
		gids := h.GroupIDs
		if len(gids) == 0 {
			gids = h.Groups()
		}
		varsStr := h.Vars
		if len(gids) > 0 {
			vb, _ := json.Marshal(map[string]interface{}{"groups": gids})
			varsStr = string(vb)
		}
		result[i] = Host{
			ID:           h.ID,
			Name:         h.Name,
			Notes:        h.Notes,
			ProfileOS:    h.ProfileOS,
			IP:           h.IP,
			Port:         h.Port,
			User:         h.User,
			Password:     h.Password,
			AuthMode:     h.AuthMode,
			CredentialID: h.CredentialID,
			KeyPath:      h.KeyPath,
			Groups:       gids,
			Vars:         varsStr,
		}
	}
	return result, nil
}

// UpdateHost updates an existing host
func (m *InventoryManager) UpdateHost(ctx context.Context, id int64, host *Host) error {
	if err := validateHostAuthentication(host, false); err != nil {
		return err
	}
	gids := host.Groups
	varsStr := host.Vars
	if len(gids) > 0 && (varsStr == "" || varsStr == "{}") {
		vb, _ := json.Marshal(map[string]interface{}{"groups": gids})
		varsStr = string(vb)
	}
	storeHost := &store.Host{
		Name:         host.Name,
		Notes:        host.Notes,
		IP:           host.IP,
		Port:         host.Port,
		User:         host.User,
		Password:     host.Password,
		KeepPassword: host.KeepPassword,
		AuthMode:     host.AuthMode,
		CredentialID: host.CredentialID,
		KeyPath:      host.KeyPath,
		GroupIDs:     gids,
		Vars:         varsStr,
	}
	if len(storeHost.GroupIDs) == 0 && storeHost.Vars != "" {
		storeHost.GroupIDs = storeHost.Groups()
	}
	return m.store.UpdateHost(id, storeHost)
}

// DeleteHost deletes a host
func (m *InventoryManager) DeleteHost(ctx context.Context, id int64) error {
	return m.store.DeleteHost(id)
}

// CreateGroup creates a new group
func (m *InventoryManager) CreateGroup(ctx context.Context, group *Group) (int64, error) {
	storeGroup := &store.Group{
		Name: group.Name,
		Vars: group.Vars,
	}
	return m.store.CreateGroup(storeGroup)
}

// GetGroup retrieves a group by ID
func (m *InventoryManager) GetGroup(ctx context.Context, id int64) (*Group, error) {
	g, err := m.store.GetGroup(id)
	if err != nil {
		return nil, err
	}
	return &Group{
		ID:   g.ID,
		Name: g.Name,
		Vars: g.Vars,
	}, nil
}

// ListGroups retrieves all groups
func (m *InventoryManager) ListGroups(ctx context.Context) ([]Group, error) {
	groups, err := m.store.ListGroups()
	if err != nil {
		return nil, err
	}
	result := make([]Group, len(groups))
	for i, g := range groups {
		result[i] = Group{
			ID:   g.ID,
			Name: g.Name,
			Vars: g.Vars,
		}
	}
	return result, nil
}

// UpdateGroup updates an existing group
func (m *InventoryManager) UpdateGroup(ctx context.Context, id int64, group *Group) error {
	storeGroup := &store.Group{
		Name: group.Name,
		Vars: group.Vars,
	}
	return m.store.UpdateGroup(id, storeGroup)
}

// DeleteGroup deletes a group
func (m *InventoryManager) DeleteGroup(ctx context.Context, id int64) error {
	return m.store.DeleteGroup(id)
}

// TestConnection tests SSH authentication with strict host identity verification
func (m *InventoryManager) TestConnection(ctx context.Context, id int64) error {
	return m.testConnection(ctx, id, false)
}

// TestConnectionWithTrustOnFirstUse allows desktop probes to remember a new SSH key.
func (m *InventoryManager) TestConnectionWithTrustOnFirstUse(ctx context.Context, id int64) error {
	return m.testConnection(ctx, id, true)
}

func (m *InventoryManager) testConnection(ctx context.Context, id int64, trustOnFirstUse bool) error {
	config, _, err := m.hostSSHConfig(id)
	if err != nil {
		return err
	}
	config.TrustOnFirstUse = trustOnFirstUse
	client, err := util.NewSSHClientWithContext(ctx, config)
	if err != nil {
		return err
	}
	return client.Close()
}

// OpenHostTerminal connects to a saved asset with strict host key verification.
func (m *InventoryManager) OpenHostTerminal(ctx context.Context, id int64) (*util.SSHClient, string, error) {
	config, name, err := m.hostSSHConfig(id)
	if err != nil {
		return nil, "", err
	}
	config.Timeout = 10 * time.Second
	endpoint := config.User + "@" + net.JoinHostPort(config.Host, strconv.Itoa(config.Port))
	if name != "" {
		endpoint = name + " · " + endpoint
	}
	client, err := util.NewSSHClientWithContext(ctx, config)
	var unknown *util.UnknownHostKeyError
	if errors.As(err, &unknown) {
		err = fmt.Errorf("unverified SSH host key (%s %s); verify it before connecting: %w", unknown.KeyType, unknown.Fingerprint, err)
	}
	return client, endpoint, err
}

func (m *InventoryManager) hostSSHConfig(id int64) (util.SSHConfig, string, error) {
	host, err := m.store.GetHost(id)
	if err != nil {
		return util.SSHConfig{}, "", err
	}
	config, err := m.sshConfigForHost(host)
	return config, host.Name, err
}

func (m *InventoryManager) sshConfigForHost(host *store.Host) (util.SSHConfig, error) {
	defaults, err := m.store.GetGlobalConfig()
	if err != nil {
		return util.SSHConfig{}, err
	}
	server, err := m.resolveAssetSSH(*host, nil)
	if err != nil {
		return util.SSHConfig{}, err
	}
	global := config.GlobalConfig{DefaultPort: defaults.DefaultPort, DefaultUser: defaults.DefaultUser,
		DefaultPassword: defaults.DefaultPassword, DefaultKeyPath: defaults.DefaultKeyPath}
	server = global.EffectiveServer(server)
	options := global.SSHConfig(server)
	options.KeyPath, err = expandAssetKeyPath(options.KeyPath)
	if err != nil {
		return util.SSHConfig{}, err
	}
	options.Timeout = 4 * time.Second
	return options, nil
}

// TrustHostKey stores a verified host key without sending SSH credentials.
func (m *InventoryManager) TrustHostKey(ctx context.Context, id int64, fingerprint string) error {
	host, err := m.store.GetHost(id)
	if err != nil {
		return err
	}
	options, err := m.sshConfigForHost(host)
	if err != nil {
		return err
	}
	return options.TrustHostKey(ctx, fingerprint)
}
