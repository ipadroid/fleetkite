package main

import "github.com/ipadroid/fleetkite/sdk"

func (a *App) ListSSHCredentials() ([]sdk.SSHCredential, error) {
	return a.sdk.Inventory().ListSSHCredentials()
}

func (a *App) CreateSSHCredential(input sdk.SSHCredentialInput) (int64, error) {
	return a.sdk.Inventory().CreateSSHCredential(input)
}

func (a *App) UpdateSSHCredential(id int64, input sdk.SSHCredentialInput) error {
	return a.sdk.Inventory().UpdateSSHCredential(id, input)
}

func (a *App) TestSSHCredential(id, hostID int64, input sdk.SSHCredentialInput) error {
	return a.sdk.Inventory().TestSSHCredential(a.ctx, id, hostID, input)
}

func (a *App) DeleteSSHCredential(id int64) error {
	return a.sdk.Inventory().DeleteSSHCredential(id)
}

func (a *App) BindSSHCredential(hostIDs []int64, id int64) error {
	return a.sdk.Inventory().BindSSHCredential(hostIDs, id)
}

func (a *App) SaveHostAsSSHCredential(hostID int64, name string) (int64, error) {
	return a.sdk.Inventory().SaveHostAsSSHCredential(hostID, name)
}

func (a *App) prepareHostsForUI(hosts []sdk.Host) error {
	credentials, err := a.sdk.Inventory().ListSSHCredentials()
	if err != nil {
		return err
	}
	defaults, err := a.sdk.Store().GetGlobalConfig()
	if err != nil {
		return err
	}
	users := make(map[int64]string, len(credentials))
	for _, credential := range credentials {
		users[credential.ID] = credential.User
	}
	for i := range hosts {
		host := &hosts[i]
		host.HasPassword = host.Password != ""
		host.Password = ""
		switch {
		case host.AuthMode == "credential":
			host.SSHUser = users[host.CredentialID]
		case host.AuthMode == "global" || host.User == "":
			host.SSHUser = defaults.DefaultUser
		default:
			host.SSHUser = host.User
		}
	}
	return nil
}
