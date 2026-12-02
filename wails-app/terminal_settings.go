package main

import (
	"errors"

	"github.com/ipadroid/fleetkite/sdk"
)

func (a *App) GetHostSSHProxy(hostID int64) (sdk.SSHProxySettings, error) {
	if a.sdk == nil {
		return sdk.SSHProxySettings{}, errors.New("workspace is unavailable")
	}
	return a.sdk.Inventory().GetSSHProxy(hostID)
}

func (a *App) SaveHostSSHProxy(hostID int64, input sdk.SSHProxyInput) error {
	if a.sdk == nil {
		return errors.New("workspace is unavailable")
	}
	return a.sdk.Inventory().SaveSSHProxy(hostID, input)
}

func (a *App) GetTerminalPresets() ([]sdk.TerminalPreset, error) {
	if a.sdk == nil {
		return nil, errors.New("workspace is unavailable")
	}
	return a.sdk.GetTerminalPresets()
}

func (a *App) SaveTerminalPresets(presets []sdk.TerminalPreset) error {
	if a.sdk == nil {
		return errors.New("workspace is unavailable")
	}
	return a.sdk.SaveTerminalPresets(presets)
}

func (a *App) GetQuickCommands() ([]sdk.QuickCommand, error) {
	if a.sdk == nil {
		return nil, errors.New("workspace is unavailable")
	}
	return a.sdk.GetQuickCommands()
}

func (a *App) SaveQuickCommands(items []sdk.QuickCommand) error {
	if a.sdk == nil {
		return errors.New("workspace is unavailable")
	}
	return a.sdk.SaveQuickCommands(items)
}

func (a *App) ExportQuickCommandsJSON() (string, error) {
	if a.sdk == nil {
		return "", errors.New("workspace is unavailable")
	}
	return a.sdk.ExportQuickCommandsJSON()
}

func (a *App) ImportQuickCommandsJSON(payload string) ([]sdk.QuickCommand, error) {
	if a.sdk == nil {
		return nil, errors.New("workspace is unavailable")
	}
	return a.sdk.ImportQuickCommandsJSON(payload)
}

func (a *App) GetAutoRespondRules() ([]sdk.AutoRespondRule, error) {
	if a.sdk == nil {
		return nil, errors.New("workspace is unavailable")
	}
	return a.sdk.GetAutoRespondRules()
}

func (a *App) SaveAutoRespondRules(items []sdk.AutoRespondRule) error {
	if a.sdk == nil {
		return errors.New("workspace is unavailable")
	}
	return a.sdk.SaveAutoRespondRules(items)
}

func (a *App) GetTerminalMacros() ([]sdk.TerminalMacro, error) {
	if a.sdk == nil {
		return nil, errors.New("workspace is unavailable")
	}
	return a.sdk.GetTerminalMacros()
}

func (a *App) SaveTerminalMacros(items []sdk.TerminalMacro) error {
	if a.sdk == nil {
		return errors.New("workspace is unavailable")
	}
	return a.sdk.SaveTerminalMacros(items)
}
