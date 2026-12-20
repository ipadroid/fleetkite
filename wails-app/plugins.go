package main

import (
	"fmt"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) GetPluginManagement() (sdk.PluginManagement, error) {
	return a.sdk.PluginManagement()
}

func (a *App) InstallLocalPlugin(directory bool) (*sdk.ManagedPlugin, error) {
	if a.ctx == nil || a.sdk == nil {
		return nil, fmt.Errorf("desktop application not initialized")
	}
	var filename string
	var err error
	if directory {
		filename, err = wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "FleetKite · Plugin directory"})
	} else {
		filename, err = wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
			Title:   "FleetKite · Install plugin ZIP",
			Filters: []wailsRuntime.FileFilter{{DisplayName: "ZIP", Pattern: "*.zip"}},
		})
	}
	if err != nil || filename == "" {
		return nil, err
	}
	plugin, err := a.sdk.InstallPlugin(filename)
	if err != nil {
		return nil, err
	}
	return &plugin, nil
}

func (a *App) GetPluginSuggestedScopes(id, digest string) (extension.ApprovalScopes, error) {
	return a.sdk.PluginSuggestedScopes(id, digest)
}

func (a *App) ApproveLocalPlugin(id, digest string, scopes extension.ApprovalScopes) error {
	return a.sdk.ApprovePluginWithScopes(id, digest, scopes)
}

func (a *App) RevokeLocalPlugin(id, digest string) error {
	return a.sdk.RevokePlugin(id, digest)
}

func (a *App) ChangeProjectPlugin(projectID int64, id, previous, digest string) error {
	// Recheck saved sources after the user confirms. The lock update also
	// compares the exact previous digest to prevent overwriting a concurrent pin.
	if previous != "" && digest != "" && previous != digest {
		return a.sdk.SwitchReviewedPlugin(projectID, id, previous, digest, false)
	}
	return a.sdk.ChangeProjectPlugin(projectID, id, previous, digest)
}

func (a *App) UpgradeProjectPlugin(projectID int64, id, previous, digest string) error {
	return a.sdk.SwitchReviewedPlugin(projectID, id, previous, digest, true)
}

func (a *App) UninstallLocalPlugin(id, digest string) error {
	return a.sdk.UninstallPlugin(id, digest)
}

func (a *App) ValidatePluginTask(id, digest string, args map[string]any) ([]extension.PluginDraftIssue, error) {
	return a.sdk.ValidatePluginTask(id, digest, args)
}

func (a *App) GetPluginApprovalTargets() (sdk.PluginApprovalInventory, error) {
	return a.sdk.PluginApprovalTargets()
}
