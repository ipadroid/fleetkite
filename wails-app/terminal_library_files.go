package main

import (
	"fmt"
	"io"
	"os"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/ipadroid/fleetkite/sdk"
)

func (a *App) ImportQuickCommandFile() ([]sdk.QuickCommand, error) {
	filename, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "FleetKite · Import quick commands", Filters: []wailsRuntime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}},
	})
	if err != nil || filename == "" {
		return nil, err
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const max = 5 * 1024 * 1024
	payload, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > max {
		return nil, fmt.Errorf("quick command file exceeds 5 MiB")
	}
	return a.ImportQuickCommandsJSON(string(payload))
}

func (a *App) ExportQuickCommandFile() error {
	payload, err := a.ExportQuickCommandsJSON()
	if err != nil {
		return err
	}
	filename, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title: "FleetKite · Export quick commands", DefaultFilename: "fleetkite-quick-commands.json",
		Filters: []wailsRuntime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}},
	})
	if err != nil || filename == "" {
		return err
	}
	return os.WriteFile(filename, []byte(payload), 0600)
}
