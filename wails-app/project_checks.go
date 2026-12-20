package main

import (
	"path/filepath"

	"github.com/ipadroid/fleetkite/sdk"
)

func (a *App) PreflightProject(id int64) (sdk.ProjectCheckReport, error) {
	return a.sdk.PreflightProject(id)
}

func (a *App) PreviewPluginChange(projectID int64, id, digest string) (sdk.ProjectCheckReport, error) {
	return a.sdk.PreviewPluginChange(projectID, id, digest)
}

func (a *App) UpdateProjectIfCurrent(id int64, project *sdk.Project, choices map[string]string, baseConfig string) error {
	if err := a.sdk.UpdateProjectIfCurrent(id, project, choices, baseConfig); err != nil {
		return err
	}
	a.syncProjectYAML(id, project)
	return nil
}

func (a *App) SaveProjectTaskFileIfCurrent(projectID int64, path, content string, choices map[string]string, baseContent string) error {
	return a.sdk.SaveProjectTaskFileIfCurrent(projectID, path, content, choices, baseContent)
}

func (a *App) SaveProjectRoleIfCurrent(projectID int64, name string, files, base *sdk.ProjectRoleFiles) error {
	return a.sdk.SaveProjectRoleIfCurrent(projectID, name, files, base)
}

func (a *App) SaveProjectRoleChanges(projectID int64, name string, changes []sdk.RoleFileChange) error {
	return a.sdk.SaveProjectRoleChanges(projectID, name, changes)
}

func (a *App) SavePublicRoleChanges(roleID int64, changes []sdk.RoleFileChange) error {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	role, dir, err := a.lookupPublicRoleDir(roleID)
	if err != nil {
		return err
	}
	if err := sdk.SaveRoleDirChanges(dir, changes); err != nil {
		return err
	}
	updated := false
	for _, change := range changes {
		if change.Path != "main.yml" && change.Path != "main.yaml" {
			continue
		}
		if change.Section == "tasks" && role.TasksPath == "" {
			role.TasksPath = filepath.Join(dir, change.Section, change.Path)
			updated = true
		}
		if change.Section == "vars" && role.VarsPath == "" {
			role.VarsPath = filepath.Join(dir, change.Section, change.Path)
			updated = true
		}
	}
	if updated {
		return a.sdk.UpdateRole(roleID, role)
	}
	return nil
}
