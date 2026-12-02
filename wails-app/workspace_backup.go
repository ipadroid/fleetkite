package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ipadroid/fleetkite/sdk"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

var backupFileFilter = []wailsRuntime.FileFilter{{DisplayName: "FleetKite backup", Pattern: "*.fkbackup"}}

func (a *App) ExportWorkspaceBackup(password string) (string, error) {
	if a.sdk == nil {
		return "", errors.New("workspace is unavailable")
	}
	file, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title: "FleetKite workspace backup", DefaultFilename: "fleetkite-workspace.fkbackup", Filters: backupFileFilter,
	})
	if err != nil || file == "" {
		return "", err
	}
	if err := a.sdk.WriteWorkspaceBackup(a.ctx, file, password); err != nil {
		return "", err
	}
	return file, nil
}

func (a *App) RestoreWorkspaceBackup(password string) (string, error) {
	file, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Open a FleetKite workspace backup", Filters: backupFileFilter,
	})
	if err != nil || file == "" {
		return "", err
	}
	parent, err := wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Choose a parent directory for the restored workspace",
	})
	if err != nil || parent == "" {
		return "", err
	}
	return sdk.RestoreWorkspaceBackup(a.ctx, file, parent, password)
}

func (a *App) UseWorkspaceOnNextStart(directory string) error {
	if workspaceEnvironment() != "" {
		return errors.New("the workspace is set by an environment variable; launch FleetKite with the restored directory instead")
	}
	if !filepath.IsAbs(directory) {
		return errors.New("choose an absolute path to a restored workspace")
	}
	if err := validateRestoredWorkspace(directory); err != nil {
		return err
	}
	preference, err := workspacePreferencePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(preference), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(preference), ".workspace-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.WriteString(directory); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), preference)
}

func workspaceEnvironment() string {
	return os.Getenv("FLEETKITE_DATA_DIR")
}

func workspacePreferencePath() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "FleetKite", "active-workspace"), nil
}

func workspacePreference() string {
	file, err := workspacePreferencePath()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil || !filepath.IsAbs(string(data)) {
		return ""
	}
	directory := string(data)
	if validateRestoredWorkspace(directory) != nil {
		return ""
	}
	return directory
}

func validateRestoredWorkspace(directory string) error {
	for _, name := range []string{"fleetkite.db", "credentials.key"} {
		info, err := os.Lstat(filepath.Join(directory, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("restored workspace is missing %s", name)
		}
	}
	return nil
}
