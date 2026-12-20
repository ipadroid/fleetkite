package sdk

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/sdk/store"
)

// ProjectRoleFiles contains the editable entry files of a project role.
type ProjectRoleFiles struct {
	TasksContent     string `json:"tasks_content"`
	VarsContent      string `json:"vars_content"`
	HandlersContent  string `json:"handlers_content"`
	TemplatesContent string `json:"templates_content"`
}

// privateRoleWorkspace is only needed when the project already uses the shared workspace for playbook files.
func (a *FleetKite) privateRoleWorkspace(project *store.Project) string {
	if project.BundleDirectory != "" {
		return ""
	}
	return a.store.ProjectRolesDir(project.ID)
}

func (a *FleetKite) openProjectRoleWorkspace(projectID int64, create bool) (*os.Root, error) {
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return nil, err
	}
	if project.BundleDirectory != "" {
		root, err := os.OpenRoot(a.store.ProjectBundlesDir())
		if err != nil {
			return nil, err
		}
		defer root.Close()
		bundle, err := openRoleSubdir(root, filepath.Base(project.BundleDirectory))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("project assets directory is missing: %s: %w", project.BundleDirectory, err)
		}
		return bundle, err
	}

	root, err := os.OpenRoot(a.store.DataDir())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	directory := filepath.Join("project-roles", filepath.Base(a.store.ProjectRolesDir(projectID)))
	if create {
		if err := root.MkdirAll(directory, 0700); err != nil {
			return nil, err
		}
	}
	return openRoleSubdir(root, directory)
}

func openRoleSubdir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a directory", name)
	}
	return root.OpenRoot(name)
}

// ListProjectRoles scans a project's files, including roles in previously imported ZIPs.
func (a *FleetKite) ListProjectRoles(projectID int64) (map[string]string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	root, err := a.openProjectRoleWorkspace(projectID, false)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return scanProjectRoles(root)
}

func scanProjectRoles(root *os.Root) (map[string]string, error) {
	roles := make(map[string]string)
	entries, err := fs.ReadDir(root.FS(), "roles")
	if errors.Is(err, fs.ErrNotExist) {
		return roles, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !config.ValidRoleName(entry.Name()) {
			continue
		}
		role, err := root.OpenRoot(filepath.Join("roles", entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("scan role %q: %w", entry.Name(), err)
		}
		file, err := roleTaskEntry(role)
		role.Close()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		roles[entry.Name()] = filepath.ToSlash(filepath.Join("roles", entry.Name(), file))
	}
	return roles, nil
}

func roleTaskEntry(root *os.Root) (string, error) {
	for _, file := range []string{"tasks/main.yml", "tasks/main.yaml"} {
		info, err := root.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s must be a regular file", file)
		}
		return file, nil
	}
	return "", fs.ErrNotExist
}

// GetProjectRole reads the editable files from the selected project only.
func (a *FleetKite) GetProjectRole(projectID int64, name string) (*ProjectRoleFiles, error) {
	if !config.ValidRoleName(name) {
		return nil, fmt.Errorf("invalid role name %q", name)
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.getProjectRoleLocked(projectID, name)
}

// getProjectRoleLocked reads all four editable role fields. Caller holds a.mu.
func (a *FleetKite) getProjectRoleLocked(projectID int64, name string) (*ProjectRoleFiles, error) {
	workspace, err := a.openProjectRoleWorkspace(projectID, false)
	if err != nil {
		return nil, err
	}
	defer workspace.Close()
	role, err := openRoleSubdir(workspace, filepath.Join("roles", name))
	if err != nil {
		return nil, err
	}
	defer role.Close()
	tasks, err := roleTaskEntry(role)
	if err != nil {
		return nil, err
	}
	var files ProjectRoleFiles
	for _, field := range roleFields(tasks, &files) {
		data, err := readRoleFile(role, field.path)
		if err != nil && (field.path == tasks || !errors.Is(err, fs.ErrNotExist)) {
			return nil, err
		}
		*field.content = string(data)
	}
	return &files, nil
}

type roleField struct {
	path    string
	content *string
}

func roleFields(tasks string, files *ProjectRoleFiles) []roleField {
	return []roleField{
		{tasks, &files.TasksContent},
		{"vars/main.yml", &files.VarsContent},
		{"handlers/main.yml", &files.HandlersContent},
		{"templates/main.j2", &files.TemplatesContent},
	}
}

func readRoleFile(role *os.Root, path string) ([]byte, error) {
	info, err := role.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", path)
	}
	return role.ReadFile(path)
}

// SaveProjectRole creates a role or edits its existing entry files.
func (a *FleetKite) SaveProjectRole(projectID int64, name string, create bool, files *ProjectRoleFiles) error {
	if !config.ValidRoleName(name) || files == nil {
		return fmt.Errorf("invalid role %q", name)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if create {
		return a.createProjectRole(projectID, name, func(role *os.Root) error {
			for _, field := range roleFields("tasks/main.yml", files) {
				if err := role.MkdirAll(filepath.Dir(field.path), 0700); err != nil {
					return err
				}
				if err := role.WriteFile(field.path, []byte(*field.content), 0600); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return a.saveProjectRoleLocked(projectID, name, files)
}

// SaveProjectRoleIfCurrent edits an existing role only when all four current
// fields match base exactly. Comparison, validation, and save share one lock.
func (a *FleetKite) SaveProjectRoleIfCurrent(projectID int64, name string, files, base *ProjectRoleFiles) error {
	if !config.ValidRoleName(name) || files == nil || base == nil {
		return fmt.Errorf("invalid role %q", name)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current, err := a.getProjectRoleLocked(projectID, name)
	if err != nil {
		if isProjectEditTargetMissing(err) {
			return ErrProjectEditConflict
		}
		return err
	}
	if current.TasksContent != base.TasksContent ||
		current.VarsContent != base.VarsContent ||
		current.HandlersContent != base.HandlersContent ||
		current.TemplatesContent != base.TemplatesContent {
		return ErrProjectEditConflict
	}
	return a.saveProjectRoleLocked(projectID, name, files)
}

// saveProjectRoleLocked updates an existing role's entry files. Caller holds a.mu.
func (a *FleetKite) saveProjectRoleLocked(projectID int64, name string, files *ProjectRoleFiles) error {
	workspace, err := a.openProjectRoleWorkspace(projectID, false)
	if err != nil {
		return err
	}
	defer workspace.Close()
	role, err := openRoleSubdir(workspace, filepath.Join("roles", name))
	if err != nil {
		return err
	}
	defer role.Close()
	tasks, err := roleTaskEntry(role)
	if err != nil {
		return err
	}
	return updateRoleFiles(role, roleFields(tasks, files))
}

func updateRoleFiles(role *os.Root, fields []roleField) error {
	type change struct {
		path, temp string
		previous   []byte
	}
	var changes []change
	defer func() {
		for _, item := range changes {
			_ = role.Remove(item.temp)
		}
	}()
	for _, field := range fields {
		previous, err := readRoleFile(role, field.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if string(previous) == *field.content {
			continue
		}
		dir := filepath.Dir(field.path)
		if err := role.MkdirAll(dir, 0700); err != nil {
			return err
		}
		temp := filepath.Join(dir, ".fleetkite-"+rand.Text())
		changes = append(changes, change{field.path, temp, previous})
		if err := role.WriteFile(temp, []byte(*field.content), 0600); err != nil {
			return err
		}
	}
	for index, item := range changes {
		if err := role.Rename(item.temp, item.path); err != nil {
			for _, applied := range changes[:index] {
				if applied.previous == nil {
					err = errors.Join(err, role.Remove(applied.path))
				} else {
					err = errors.Join(err, role.WriteFile(applied.path, applied.previous, 0600))
				}
			}
			return err
		}
	}
	return nil
}

func (a *FleetKite) createProjectRole(projectID int64, name string, write func(*os.Root) error) error {
	workspace, err := a.openProjectRoleWorkspace(projectID, true)
	if err != nil {
		return err
	}
	defer workspace.Close()
	if err := workspace.MkdirAll("roles", 0700); err != nil {
		return err
	}
	dir := filepath.Join("roles", name)
	if err := workspace.Mkdir(dir, 0700); err != nil {
		return err
	}
	role, err := workspace.OpenRoot(dir)
	if err == nil {
		err = write(role)
		role.Close()
	}
	if err != nil {
		return errors.Join(err, workspace.RemoveAll(dir))
	}
	return nil
}

// CopyPublicRoleToProject snapshots an existing public role and its assets into a project.
func (a *FleetKite) CopyPublicRoleToProject(projectID, roleID int64) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	role, err := a.GetRole(roleID)
	if err != nil {
		return "", err
	}
	if !config.ValidRoleName(role.Name) || role.TasksPath == "" {
		return "", fmt.Errorf("public role has no valid task entry")
	}
	if base := filepath.Base(role.TasksPath); base != "main.yml" && base != "main.yaml" {
		return "", fmt.Errorf("public role tasks must use tasks/main.yml or tasks/main.yaml")
	}
	taskDir := filepath.Dir(role.TasksPath)
	if filepath.Base(taskDir) != "tasks" {
		return "", fmt.Errorf("public role tasks must be in its tasks directory")
	}
	source, err := os.OpenRoot(filepath.Dir(taskDir))
	if err != nil {
		return "", err
	}
	defer source.Close()
	if _, err := roleTaskEntry(source); err != nil {
		return "", err
	}
	err = a.createProjectRole(projectID, role.Name, func(target *os.Root) error {
		return fs.WalkDir(source.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return target.MkdirAll(path, 0700)
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("role asset %q must be a regular file", path)
			}
			input, err := source.Open(path)
			if err != nil {
				return err
			}
			defer input.Close()
			output, err := target.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, err = io.Copy(output, input)
			return errors.Join(err, output.Close())
		})
	})
	return role.Name, err
}
