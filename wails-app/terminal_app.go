package main

import (
	"context"
	"fmt"
	"io/fs"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// StartHostTerminal issues a temporary URL for a saved asset.
func (a *App) StartHostTerminal(hostID int64, language string) (string, error) {
	return a.startTerminal(hostID, language, false)
}

func (a *App) StartTerminalTab(hostID int64, language string) (string, error) {
	return a.startTerminal(hostID, language, true)
}

// GetLocalTerminalCapability 返回当前桌面运行平台对本机交互式 Shell 的支持能力。
func (a *App) GetLocalTerminalCapability() LocalTerminalCapability {
	return localTerminalCapability()
}

// StartLocalTerminalTab 为桌面终端工作区签发一个本机交互式 Shell 会话票据。
func (a *App) StartLocalTerminalTab(language string) (string, error) {
	capability := localTerminalCapability()
	if !capability.Supported {
		return "", fmt.Errorf("local interactive shell is unsupported on %s: %s", capability.Platform, capability.Reason)
	}
	server, err := a.ensureTerminalServer()
	if err != nil {
		return "", err
	}
	return server.issueLocal(language)
}

func (a *App) ensureTerminalServer() (*terminalServer, error) {
	a.terminalMu.Lock()
	defer a.terminalMu.Unlock()
	if a.terminal == nil {
		files, err := fs.Sub(assets, "frontend/dist")
		if err != nil {
			return nil, err
		}
		var openHost terminalHostDialer
		var settings []*sdk.FleetKite
		if a.sdk != nil {
			openHost = a.sdk.Inventory().OpenHostTerminal
			settings = append(settings, a.sdk)
		}
		a.terminal, err = newTerminalServer(files, openHost, settings...)
		if err != nil {
			return nil, err
		}
		if a.transfers == nil {
			a.transfers = newTerminalTransferManager(func(snapshot TerminalTransfer) {
				a.emitEvent("terminal:transfer", snapshot)
			})
		}
		a.terminal.zmodem = zmodemCallbacks{
			pickDownloadDir: func() (string, error) {
				return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
					Title: "ZMODEM (sz) · Select download directory",
				})
			},
			pickUploadFiles: func() ([]string, error) {
				return wailsRuntime.OpenMultipleFilesDialog(a.ctx, wailsRuntime.OpenDialogOptions{
					Title: "ZMODEM (rz) · Select files to upload",
				})
			},
			transfers: a.transfers,
		}
	}
	return a.terminal, nil
}

func (a *App) startTerminal(hostID int64, language string, workspace bool) (string, error) {
	if a.sdk == nil {
		return "", fmt.Errorf("SDK not initialized")
	}
	if _, err := a.sdk.GetHost(hostID); err != nil {
		return "", err
	}
	var forwards *util.SSHForwards
	if workspace {
		var err error
		forwards, err = a.sdk.Store().HostSSHForwards(hostID)
		if err != nil {
			return "", err
		}
	}
	server, err := a.ensureTerminalServer()
	if err != nil {
		return "", err
	}
	return server.issue(hostID, language, forwards)
}

// CloseHostTerminal revokes the ticket and disconnects any active session using it.
func (a *App) CloseHostTerminal(token string) {
	a.terminalMu.Lock()
	defer a.terminalMu.Unlock()
	if a.terminal != nil {
		a.terminal.revoke(token)
	}
}

func (a *App) shutdownTerminal(_ context.Context) {
	if a.automation != nil {
		a.automation.close()
	}
	a.terminalMu.Lock()
	defer a.terminalMu.Unlock()
	if a.terminal != nil {
		a.terminal.close()
	}
}
