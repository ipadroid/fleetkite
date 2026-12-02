package sdk

import (
	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/store"
)

type PluginApprovalAsset struct {
	ID     int64            `json:"id"`
	Name   string           `json:"name"`
	Groups []int64          `json:"groups"`
	Target extension.Target `json:"target"`
	Issue  string           `json:"issue,omitempty"`
}

type PluginApprovalGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type PluginApprovalInventory struct {
	Hosts  []PluginApprovalAsset `json:"hosts"`
	Groups []PluginApprovalGroup `json:"groups"`
}

// PluginApprovalTargets supplies connection identities for local approval.
// The resulting grant is always stored as explicit targets and paths.
func (a *FleetKite) PluginApprovalTargets() (PluginApprovalInventory, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	hosts, err := a.store.ListHosts()
	if err != nil {
		return PluginApprovalInventory{}, err
	}
	groups, err := a.store.ListGroups()
	if err != nil {
		return PluginApprovalInventory{}, err
	}
	defaults, err := a.store.GetGlobalConfig()
	if err != nil {
		return PluginApprovalInventory{}, err
	}

	result := PluginApprovalInventory{
		Hosts:  make([]PluginApprovalAsset, 0, len(hosts)),
		Groups: make([]PluginApprovalGroup, 0, len(groups)),
	}
	global := config.GlobalConfig{DefaultPort: defaults.DefaultPort, DefaultUser: defaults.DefaultUser}
	credentials := make(map[int64]store.SSHCredential)
	for _, host := range hosts {
		asset := PluginApprovalAsset{ID: host.ID, Name: host.Name, Groups: host.Groups()}
		server, err := a.Inventory().resolveAssetSSH(host, credentials)
		server = global.EffectiveServer(server)
		asset.Target = extension.Target{Address: server.IP, Port: server.Port, User: server.User}
		if err != nil || server.IP == "" || server.Port < 1 || server.Port > 65535 || server.User == "" {
			asset.Issue = "unresolved_ssh"
		}
		result.Hosts = append(result.Hosts, asset)
	}
	for _, group := range groups {
		result.Groups = append(result.Groups, PluginApprovalGroup{ID: group.ID, Name: group.Name})
	}
	return result, nil
}
