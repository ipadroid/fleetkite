package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App struct
type App struct {
	ctx        context.Context
	sdk        *sdk.FleetKite
	dataDir    string
	roleMu     sync.Mutex
	terminalMu sync.Mutex
	terminal   *terminalServer
	transfers  *terminalTransferManager
	automation *projectAutomationService
	vaultMu    sync.Mutex
	vaultSaved bool
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{}
}

// startup is called when the app starts
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	// Initialize SDK
	dataDir := workspaceEnvironment()
	if dataDir == "" {
		dataDir = workspacePreference()
	}
	if dataDir == "" {
		dataDir = a.GetDefaultWorkspaceDir()
	}
	a.dataDir = dataDir

	var err error
	a.sdk, err = sdk.New(dataDir)
	if err != nil {
		log.Printf("Failed to initialize SDK: %v", err)
		return
	}
	if err := a.loadVaultPassphrase(); err != nil {
		log.Printf("Failed to load Vault passphrase: %v", err)
	}
	a.startAutomation(ctx)
}

// GetSDK returns the SDK instance (for internal use)
func (a *App) GetSDK() *sdk.FleetKite {
	return a.sdk
}

// GetGlobalConfig returns the global configuration
func (a *App) GetGlobalConfig() (*sdk.GlobalConfig, error) {
	return a.sdk.GetGlobalConfig()
}

// UpdateGlobalConfig updates the global configuration
func (a *App) UpdateGlobalConfig(cfg *sdk.GlobalConfig) error {
	return a.sdk.UpdateGlobalConfig(cfg)
}

// ListGroups returns all groups
func (a *App) ListGroups() ([]sdk.Group, error) {
	return a.sdk.ListGroups()
}

// CreateGroup creates a new group
func (a *App) CreateGroup(group *sdk.Group) (int64, error) {
	return a.sdk.CreateGroup(group)
}

// GetGroup retrieves a group by ID
func (a *App) GetGroup(id int64) (*sdk.Group, error) {
	return a.sdk.GetGroup(id)
}

// UpdateGroup updates an existing group
func (a *App) UpdateGroup(id int64, group *sdk.Group) error {
	return a.sdk.UpdateGroup(id, group)
}

// DeleteGroup deletes a group
func (a *App) DeleteGroup(id int64) error {
	return a.sdk.DeleteGroup(id)
}

// ListHosts returns all hosts
func (a *App) ListHosts() ([]sdk.Host, error) {
	hosts, err := a.sdk.ListHosts()
	if err != nil {
		return nil, err
	}
	if err := a.prepareHostsForUI(hosts); err != nil {
		return nil, err
	}
	return hosts, nil
}

// CreateHost creates a new host
func (a *App) CreateHost(host *sdk.Host) (int64, error) {
	return a.sdk.CreateHost(host)
}

// GetHost retrieves a host by ID
func (a *App) GetHost(id int64) (*sdk.Host, error) {
	host, err := a.sdk.GetHost(id)
	if err != nil {
		return nil, err
	}
	result := []sdk.Host{*host}
	if err := a.prepareHostsForUI(result); err != nil {
		return nil, err
	}
	return &result[0], nil
}

// UpdateHost updates an existing host
func (a *App) UpdateHost(id int64, host *sdk.Host) error {
	return a.sdk.UpdateHost(id, host)
}

// DeleteHost deletes a host
func (a *App) DeleteHost(id int64) error {
	return a.sdk.DeleteHost(id)
}

// RemoveHostFromGroup removes a single host-to-group association.
func (a *App) RemoveHostFromGroup(hostID, groupID int64) error {
	return a.sdk.RemoveHostFromGroup(hostID, groupID)
}

// ListProjects returns all projects
func (a *App) ListProjects() ([]sdk.Project, error) {
	return a.sdk.ListProjects()
}

// CreateProject creates a new project and persists its YAML to disk
func (a *App) CreateProject(project *sdk.Project) (int64, error) {
	id, err := a.sdk.CreateProject(project)
	if err == nil && project != nil {
		a.saveProjectYamlFile(project.Name, project.Config)
	}
	return id, err
}

// GetProject retrieves a project by ID
func (a *App) GetProject(id int64) (*sdk.Project, error) {
	return a.sdk.GetProject(id)
}

func (a *App) PreviewProjectTargets(id int64, playIndex int, draft string) (sdk.TargetPreview, error) {
	return a.sdk.PreviewProjectTargets(id, playIndex, draft)
}

func (a *App) ListProjectExecutionTags(id int64) ([]string, error) {
	return a.sdk.ListProjectExecutionTags(id)
}

func (a *App) ListProjectPlugins(id int64) (sdk.ProjectPluginCatalogue, error) {
	return a.sdk.ProjectPlugins(id)
}

// ImportProject opens a file picker and imports a playbook or project ZIP.
func (a *App) ImportProject() (*sdk.Project, error) {
	if a.sdk == nil || a.ctx == nil {
		return nil, fmt.Errorf("desktop application not initialized")
	}
	filename, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title:   "Import FleetKite Project",
		Filters: []wailsRuntime.FileFilter{{DisplayName: "Playbook or ZIP", Pattern: "*.yml;*.yaml;*.zip"}},
	})
	if err != nil || filename == "" {
		return nil, err
	}
	return a.sdk.ImportProject(filename)
}

// ListProjectRoles scans the selected project's own role files.
func (a *App) ListProjectRoles(id int64) (map[string]string, error) {
	return a.sdk.ListProjectRoles(id)
}

func (a *App) GetProjectRole(id int64, name string) (*sdk.ProjectRoleFiles, error) {
	return a.sdk.GetProjectRole(id, name)
}

func (a *App) SaveProjectRole(id int64, name string, create bool, files *sdk.ProjectRoleFiles) error {
	return a.sdk.SaveProjectRole(id, name, create, files)
}

// ListProjectRoleFiles 列出指定项目角色目录下的可管理文件。
func (a *App) ListProjectRoleFiles(projectID int64, roleName string) ([]sdk.RoleFileEntry, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}
	return a.sdk.ListProjectRoleFiles(projectID, roleName)
}

// ReadProjectRoleFile 读取指定项目角色目录下的单个文件。
func (a *App) ReadProjectRoleFile(projectID int64, roleName, section, relPath string) (string, error) {
	if a.sdk == nil {
		return "", fmt.Errorf("SDK not initialized")
	}
	return a.sdk.ReadProjectRoleFile(projectID, roleName, section, relPath)
}

// SaveProjectRoleFile 保存指定项目角色目录下的单个文件。
func (a *App) SaveProjectRoleFile(projectID int64, roleName, section, relPath, content string, createOnly bool) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.SaveProjectRoleFile(projectID, roleName, section, relPath, content, createOnly)
}

// RenameProjectRoleFile 重命名指定项目角色目录下的单个文件。
func (a *App) RenameProjectRoleFile(projectID int64, roleName, section, oldPath, newPath string) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.RenameProjectRoleFile(projectID, roleName, section, oldPath, newPath)
}

// DeleteProjectRoleFile 删除指定项目角色目录下的单个文件。
func (a *App) DeleteProjectRoleFile(projectID int64, roleName, section, relPath string) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.DeleteProjectRoleFile(projectID, roleName, section, relPath)
}

// ListProjectTaskFiles 列出项目级任务文件（含 tasks/ 目录与静态 include_tasks 引用）。
func (a *App) ListProjectTaskFiles(projectID int64) ([]sdk.ProjectTaskFileEntry, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}
	return a.sdk.ListProjectTaskFiles(projectID)
}

// ReadProjectTaskFile 读取项目级任务文件。
func (a *App) ReadProjectTaskFile(projectID int64, relPath string) (string, error) {
	if a.sdk == nil {
		return "", fmt.Errorf("SDK not initialized")
	}
	return a.sdk.ReadProjectTaskFile(projectID, relPath)
}

// SaveProjectTaskFile 保存项目级任务文件。
func (a *App) SaveProjectTaskFile(projectID int64, relPath, content string, createOnly bool) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.SaveProjectTaskFile(projectID, relPath, content, createOnly)
}

// SaveProjectTaskFileWithPluginPins 在持有项目插件锁的情况下原子保存独立任务文件及插件版本钉选。
func (a *App) SaveProjectTaskFileWithPluginPins(projectID int64, relPath, content string, createOnly bool, choices map[string]string) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.SaveProjectTaskFileWithPluginPins(projectID, relPath, content, createOnly, choices)
}

// RenameProjectTaskFile 重命名项目级任务文件。
func (a *App) RenameProjectTaskFile(projectID int64, oldPath, newPath string) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.RenameProjectTaskFile(projectID, oldPath, newPath)
}

// DeleteProjectTaskFile 删除项目级任务文件。
func (a *App) DeleteProjectTaskFile(projectID int64, relPath string) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	return a.sdk.DeleteProjectTaskFile(projectID, relPath)
}

func (a *App) CopyPublicRoleToProject(id, roleID int64) (string, error) {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	return a.sdk.CopyPublicRoleToProject(id, roleID)
}

// ExportProject prompts for a destination and writes a portable CLI ZIP archive.
func (a *App) ExportProject(id int64, includePasswords bool) (string, error) {
	return a.ExportProjectWithOptions(id, includePasswords, false)
}

// ExportProjectWithOptions can also include external files explicitly referenced by upload tasks.
func (a *App) ExportProjectWithOptions(id int64, includePasswords, includeExternalTransfers bool) (string, error) {
	if a.sdk == nil {
		return "", fmt.Errorf("SDK not initialized")
	}
	project, err := a.sdk.GetProject(id)
	if err != nil {
		return "", err
	}
	destination, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title: "FleetKite CLI ZIP", DefaultFilename: sanitizeProjectFilename(project.Name) + ".zip",
		Filters: []wailsRuntime.FileFilter{{DisplayName: "FleetKite CLI ZIP", Pattern: "*.zip"}},
	})
	if err != nil || destination == "" {
		return "", err
	}
	options := sdk.ProjectExportOptions{IncludePasswords: includePasswords, IncludeExternalTransfers: includeExternalTransfers}
	if err := a.writeProjectBundle(destination, id, options); err != nil {
		return "", err
	}
	return destination, nil
}

func (a *App) writeProjectBundle(destination string, id int64, options sdk.ProjectExportOptions) error {
	file, err := os.CreateTemp(filepath.Dir(destination), ".fleetkite-export-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := a.sdk.WriteProjectBundleWithOptions(file, id, options)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), destination)
}

// UpdateProject updates an existing project and syncs its YAML to disk
func (a *App) UpdateProject(id int64, project *sdk.Project) error {
	if err := a.sdk.UpdateProject(id, project); err != nil {
		return err
	}
	a.syncProjectYAML(id, project)
	return nil
}

func (a *App) UpdateProjectWithPluginPins(id int64, project *sdk.Project, choices map[string]string) error {
	if err := a.sdk.UpdateProjectWithPluginPins(id, project, choices); err != nil {
		return err
	}
	a.syncProjectYAML(id, project)
	return nil
}

func (a *App) syncProjectYAML(id int64, project *sdk.Project) {
	if project != nil {
		// Keep imported ZIP configuration in the encrypted project record.
		if directory, err := a.sdk.Store().ProjectBundleDirectory(id); err == nil && directory == "" {
			a.saveProjectYamlFile(project.Name, project.Config)
		}
	}
}

// DeleteProject deletes a project
func (a *App) DeleteProject(id int64) error {
	return a.sdk.DeleteProject(id)
}

// ListPlays returns all plays for a playbook
func (a *App) ListPlays(playbookID int64) ([]sdk.Play, error) {
	return a.sdk.ListPlays(playbookID)
}

// CreatePlay creates a new play
func (a *App) CreatePlay(play *sdk.Play) (int64, error) {
	return a.sdk.CreatePlay(play)
}

// UpdatePlay updates an existing play
func (a *App) UpdatePlay(id int64, play *sdk.Play) error {
	return a.sdk.UpdatePlay(id, play)
}

// DeletePlay deletes a play
func (a *App) DeletePlay(id int64) error {
	return a.sdk.DeletePlay(id)
}

// ListTasks returns all tasks for a playbook
func (a *App) ListTasks(playbookID int64) ([]sdk.Task, error) {
	return a.sdk.ListTasks(playbookID)
}

// CreateTask creates a new task
func (a *App) CreateTask(task *sdk.Task) (int64, error) {
	return a.sdk.CreateTask(task)
}

// UpdateTask updates an existing task
func (a *App) UpdateTask(id int64, task *sdk.Task) error {
	return a.sdk.UpdateTask(id, task)
}

// DeleteTask deletes a task
func (a *App) DeleteTask(id int64) error {
	return a.sdk.DeleteTask(id)
}

// RoleDetail represents an FleetKite role definition with its 4 YAML/template file contents
type RoleDetail struct {
	sdk.Role
	TasksContent     string `json:"tasks_content"`
	VarsContent      string `json:"vars_content"`
	HandlersContent  string `json:"handlers_content"`
	TemplatesContent string `json:"templates_content"`
}

// GetDefaultWorkspaceDir returns the cross-platform default workspace directory
func (a *App) GetDefaultWorkspaceDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, ".fleetkite")
}

// GetActiveWorkspaceDir reports the directory currently used for project and role files.
func (a *App) GetActiveWorkspaceDir() string { return a.getWorkspaceDir() }

// getWorkspaceDir returns the configured workspace directory or fallback
func (a *App) getWorkspaceDir() string {
	if a.sdk != nil {
		if cfg, err := a.sdk.GetGlobalConfig(); err == nil && cfg != nil && strings.TrimSpace(cfg.WorkspaceDir) != "" {
			return strings.TrimSpace(cfg.WorkspaceDir)
		}
	}
	if a.dataDir != "" {
		return a.dataDir
	}
	return a.GetDefaultWorkspaceDir()
}

// getRolesDir returns the directory where roles are stored
func (a *App) getRolesDir() string {
	ws := a.getWorkspaceDir()
	rolesDir := filepath.Join(ws, "roles")
	_ = os.MkdirAll(rolesDir, 0755)
	return rolesDir
}

// getProjectsDir returns the directory where project YAML files are stored
func (a *App) getProjectsDir() string {
	ws := a.getWorkspaceDir()
	projDir := filepath.Join(ws, "projects")
	_ = os.MkdirAll(projDir, 0755)
	return projDir
}

// saveProjectYamlFile persists project playbook yaml content to workspace projects directory
func (a *App) saveProjectYamlFile(name string, configContent string) {
	if strings.TrimSpace(configContent) == "" {
		return
	}
	dir := a.getProjectsDir()
	filename := sanitizeProjectFilename(name) + ".yml"
	_ = os.WriteFile(filepath.Join(dir, filename), []byte(configContent), 0600)
	_ = os.Chmod(filepath.Join(dir, filename), 0600)
}

func sanitizeProjectFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "project"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r > 127 {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

// ensureRolesSeeded automatically scans existing roles and inserts into DB if DB is empty
func (a *App) ensureRolesSeeded() {
	if a.sdk == nil {
		return
	}
	roles, err := a.sdk.ListRoles()
	if err == nil && len(roles) > 0 {
		return
	}

	// Try scanning roles from app dataDir/roles, workspace/roles, ./roles or ./bin/roles
	scanDirs := []string{a.getRolesDir(), "roles", filepath.Join("bin", "roles")}
	seen := make(map[string]bool)

	for _, sDir := range scanDirs {
		entries, err := os.ReadDir(sDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !seen[e.Name()] {
				name := e.Name()
				tasksPath := filepath.Join(sDir, name, "tasks", "main.yml")
				varsPath := filepath.Join(sDir, name, "vars", "main.yml")
				if _, err := os.Stat(tasksPath); err == nil {
					seen[name] = true
					// Make paths absolute if possible
					if absTasks, err := filepath.Abs(tasksPath); err == nil {
						tasksPath = absTasks
					}
					if absVars, err := filepath.Abs(varsPath); err == nil {
						varsPath = absVars
					}
					_, _ = a.sdk.CreateRole(&sdk.Role{
						Name:      name,
						TasksPath: tasksPath,
						VarsPath:  varsPath,
					})
				}
			}
		}
	}
}

// ListRoles returns all roles
func (a *App) ListRoles() ([]sdk.Role, error) {
	a.ensureRolesSeeded()
	return a.sdk.ListRoles()
}

// GetRoleDetail returns a role by ID along with its 4 YAML/template file contents
func (a *App) GetRoleDetail(id int64) (*RoleDetail, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}
	role, err := a.sdk.GetRole(id)
	if err != nil {
		return nil, err
	}

	detail := &RoleDetail{
		Role: *role,
	}

	// 收集角色的候选基准目录
	candidateDirs := a.publicRoleCandidateDirs(role)

	// 1. Read tasks YAML
	for _, cd := range candidateDirs {
		p := filepath.Join(cd, "tasks", "main.yml")
		if data, err := os.ReadFile(p); err == nil {
			detail.TasksContent = string(data)
			break
		}
	}
	if detail.TasksContent == "" && role.TasksPath != "" {
		if data, err := os.ReadFile(role.TasksPath); err == nil {
			detail.TasksContent = string(data)
		}
	}

	// 2. Read vars YAML
	for _, cd := range candidateDirs {
		p := filepath.Join(cd, "vars", "main.yml")
		if data, err := os.ReadFile(p); err == nil {
			detail.VarsContent = string(data)
			break
		}
	}
	if detail.VarsContent == "" && role.VarsPath != "" {
		if data, err := os.ReadFile(role.VarsPath); err == nil {
			detail.VarsContent = string(data)
		}
	}

	// 3. Read handlers YAML
	for _, cd := range candidateDirs {
		p := filepath.Join(cd, "handlers", "main.yml")
		if data, err := os.ReadFile(p); err == nil {
			detail.HandlersContent = string(data)
			break
		}
	}

	// 4. Read templates
	for _, cd := range candidateDirs {
		p := filepath.Join(cd, "templates", "main.j2")
		if data, err := os.ReadFile(p); err == nil {
			detail.TemplatesContent = string(data)
			break
		}
	}
	if detail.TemplatesContent == "" {
		// Try scan templates folder for any .j2 or template file
		for _, cd := range candidateDirs {
			td := filepath.Join(cd, "templates")
			if entries, err := os.ReadDir(td); err == nil {
				for _, e := range entries {
					if !e.IsDir() && strings.HasSuffix(e.Name(), ".j2") {
						if data, err := os.ReadFile(filepath.Join(td, e.Name())); err == nil {
							detail.TemplatesContent = string(data)
							break
						}
					}
				}
				if detail.TemplatesContent != "" {
					break
				}
			}
		}
	}

	return detail, nil
}

// SaveRoleWithFiles creates or updates a role and writes its tasks, vars, handlers, and templates files
func (a *App) SaveRoleWithFiles(role *sdk.Role, tasksYaml string, varsYaml string, handlersYaml string, templatesContent string) (int64, error) {
	if a.sdk == nil {
		return 0, fmt.Errorf("SDK not initialized")
	}
	if role == nil || !config.ValidRoleName(role.Name) {
		return 0, fmt.Errorf("role name must be a single directory name")
	}
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	roles, err := a.ListRoles()
	if err != nil {
		return 0, err
	}
	for _, existing := range roles {
		if existing.ID != role.ID && strings.EqualFold(existing.Name, role.Name) {
			return 0, fmt.Errorf("public role %q already exists", role.Name)
		}
	}

	var roleDir string
	if role.ID > 0 {
		if existing, err := a.sdk.GetRole(role.ID); err == nil && existing != nil && existing.TasksPath != "" {
			roleDir = filepath.Dir(filepath.Dir(existing.TasksPath))
		}
	}
	if roleDir == "" {
		if role.TasksPath != "" {
			roleDir = filepath.Dir(filepath.Dir(role.TasksPath))
		} else {
			roleDir = filepath.Join(a.getRolesDir(), role.Name)
		}
	}

	tasksDir := filepath.Join(roleDir, "tasks")
	varsDir := filepath.Join(roleDir, "vars")
	handlersDir := filepath.Join(roleDir, "handlers")
	templatesDir := filepath.Join(roleDir, "templates")

	if err := os.MkdirAll(tasksDir, 0755); err != nil {
		return 0, fmt.Errorf("failed to create tasks directory %s: %w", tasksDir, err)
	}
	if err := os.MkdirAll(varsDir, 0755); err != nil {
		return 0, fmt.Errorf("failed to create vars directory %s: %w", varsDir, err)
	}
	if err := os.MkdirAll(handlersDir, 0755); err != nil {
		return 0, fmt.Errorf("failed to create handlers directory %s: %w", handlersDir, err)
	}
	if err := os.MkdirAll(templatesDir, 0755); err != nil {
		return 0, fmt.Errorf("failed to create templates directory %s: %w", templatesDir, err)
	}

	tasksFile := filepath.Join(tasksDir, "main.yml")
	varsFile := filepath.Join(varsDir, "main.yml")
	handlersFile := filepath.Join(handlersDir, "main.yml")
	templatesFile := filepath.Join(templatesDir, "main.j2")

	// 无条件落盘写入4个配置文件，确保支持覆写与清空
	if err := os.WriteFile(tasksFile, []byte(tasksYaml), 0644); err != nil {
		return 0, fmt.Errorf("failed to write tasks file %s: %w", tasksFile, err)
	}
	if err := os.WriteFile(varsFile, []byte(varsYaml), 0644); err != nil {
		return 0, fmt.Errorf("failed to write vars file %s: %w", varsFile, err)
	}
	if err := os.WriteFile(handlersFile, []byte(handlersYaml), 0644); err != nil {
		return 0, fmt.Errorf("failed to write handlers file %s: %w", handlersFile, err)
	}
	if err := os.WriteFile(templatesFile, []byte(templatesContent), 0644); err != nil {
		return 0, fmt.Errorf("failed to write templates file %s: %w", templatesFile, err)
	}

	role.TasksPath = tasksFile
	role.VarsPath = varsFile

	if role.ID > 0 {
		err := a.sdk.UpdateRole(role.ID, role)
		return role.ID, err
	}

	return a.sdk.CreateRole(role)
}

// CreateRole creates a new role
func (a *App) CreateRole(role *sdk.Role) (int64, error) {
	return a.sdk.CreateRole(role)
}

// UpdateRole updates an existing role
func (a *App) UpdateRole(id int64, role *sdk.Role) error {
	return a.sdk.UpdateRole(id, role)
}

// DeleteRole deletes a role
func (a *App) DeleteRole(id int64) error {
	return a.sdk.DeleteRole(id)
}

// publicRoleCandidateDirs 返回公共角色根目录的候选路径列表，保持与 GetRoleDetail 一致的优先级。
func (a *App) publicRoleCandidateDirs(role *sdk.Role) []string {
	var candidateDirs []string
	if role.TasksPath != "" {
		candidateDirs = append(candidateDirs, filepath.Dir(filepath.Dir(role.TasksPath)))
	}
	if role.VarsPath != "" {
		candidateDirs = append(candidateDirs, filepath.Dir(filepath.Dir(role.VarsPath)))
	}
	return append(candidateDirs, filepath.Join(a.getRolesDir(), role.Name))
}

// resolvePublicRoleDir 定位公共角色的根目录；若尚未落地，则返回应创建的默认目录。
func (a *App) resolvePublicRoleDir(role *sdk.Role) string {
	if role == nil {
		return ""
	}
	for _, cd := range a.publicRoleCandidateDirs(role) {
		if info, err := os.Stat(cd); err == nil && info.IsDir() {
			return cd
		}
	}
	if role.TasksPath != "" {
		return filepath.Dir(filepath.Dir(role.TasksPath))
	}
	if role.VarsPath != "" {
		return filepath.Dir(filepath.Dir(role.VarsPath))
	}
	return filepath.Join(a.getRolesDir(), role.Name)
}

func (a *App) lookupPublicRoleDir(roleID int64) (*sdk.Role, string, error) {
	if a.sdk == nil {
		return nil, "", fmt.Errorf("SDK not initialized")
	}
	role, err := a.sdk.GetRole(roleID)
	if err != nil {
		return nil, "", err
	}
	if !config.ValidRoleName(role.Name) {
		return nil, "", fmt.Errorf("invalid role name %q", role.Name)
	}
	return role, a.resolvePublicRoleDir(role), nil
}

// ListPublicRoleFiles 列出公共角色目录下的可管理文件。
func (a *App) ListPublicRoleFiles(roleID int64) ([]sdk.RoleFileEntry, error) {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	_, roleDir, err := a.lookupPublicRoleDir(roleID)
	if err != nil {
		return nil, err
	}
	return sdk.ListRoleDirFiles(roleDir)
}

// ReadPublicRoleFile 读取公共角色目录下的单个文件。
func (a *App) ReadPublicRoleFile(roleID int64, section, relPath string) (string, error) {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	_, roleDir, err := a.lookupPublicRoleDir(roleID)
	if err != nil {
		return "", err
	}
	return sdk.ReadRoleDirFile(roleDir, section, relPath)
}

// SavePublicRoleFile 保存公共角色目录下的单个文件；首次写入主入口时同步补全数据库路径元数据。
func (a *App) SavePublicRoleFile(roleID int64, section, relPath, content string, createOnly bool) error {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	role, roleDir, err := a.lookupPublicRoleDir(roleID)
	if err != nil {
		return err
	}
	if err := sdk.SaveRoleDirFile(roleDir, section, relPath, content, createOnly); err != nil {
		return err
	}
	cleanRel := path.Clean(relPath)
	updated := false
	if section == "tasks" && (cleanRel == "main.yml" || cleanRel == "main.yaml") && strings.TrimSpace(role.TasksPath) == "" {
		role.TasksPath = filepath.Join(roleDir, "tasks", cleanRel)
		updated = true
	}
	if section == "vars" && (cleanRel == "main.yml" || cleanRel == "main.yaml") && strings.TrimSpace(role.VarsPath) == "" {
		role.VarsPath = filepath.Join(roleDir, "vars", cleanRel)
		updated = true
	}
	if updated {
		return a.sdk.UpdateRole(role.ID, role)
	}
	return nil
}

// RenamePublicRoleFile 重命名公共角色目录下的单个文件。
func (a *App) RenamePublicRoleFile(roleID int64, section, oldPath, newPath string) error {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	_, roleDir, err := a.lookupPublicRoleDir(roleID)
	if err != nil {
		return err
	}
	return sdk.RenameRoleDirFile(roleDir, section, oldPath, newPath)
}

// DeletePublicRoleFile 删除公共角色目录下的单个文件。
func (a *App) DeletePublicRoleFile(roleID int64, section, relPath string) error {
	a.roleMu.Lock()
	defer a.roleMu.Unlock()
	_, roleDir, err := a.lookupPublicRoleDir(roleID)
	if err != nil {
		return err
	}
	return sdk.DeleteRoleDirFile(roleDir, section, relPath)
}

// emitEvent safely emits an event to the frontend if running within Wails runtime
func (a *App) emitEvent(eventName string, optionalData ...interface{}) {
	if a.ctx == nil || a.ctx.Value("events") == nil {
		return
	}
	wailsRuntime.EventsEmit(a.ctx, eventName, optionalData...)
}

// ExecuteProject starts executing a project and emits progress events to frontend
func (a *App) ExecuteProject(projectID int64) (int64, error) {
	return a.ExecuteProjectWithOptions(projectID, ExecutionOptions{})
}

// StopExecution stops a running execution
func (a *App) StopExecution(executionID int64) error {
	return a.sdk.Runner().Stop(a.ctx, executionID)
}

// GetExecution returns an execution by ID
func (a *App) GetExecution(executionID int64) (*sdk.Execution, error) {
	return a.sdk.Executions().GetExecution(a.ctx, executionID)
}

// GetExecutionDetails returns the saved per-host progress and diffs for one run.
func (a *App) GetExecutionDetails(executionID int64) (*sdk.ExecutionDetails, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}
	return a.sdk.Executions().ReadDetails(executionID)
}

// ReadExecutionLog returns the tail of a stored execution's own log.
func (a *App) ReadExecutionLog(executionID int64) (string, error) {
	if a.sdk == nil {
		return "", fmt.Errorf("SDK not initialized")
	}
	return a.sdk.Executions().ReadLog(a.ctx, executionID)
}

// ListExecutions returns execution history for a project
func (a *App) ListExecutions(projectID int64, limit int) ([]sdk.Execution, error) {
	return a.sdk.Executions().ListExecutions(a.ctx, projectID, limit)
}

// ListAllExecutions returns all execution history
func (a *App) ListAllExecutions(limit int) ([]sdk.Execution, error) {
	return a.sdk.Executions().ListAllExecutions(a.ctx, limit)
}

func (a *App) PageExecutionHistory(projectID int64, status string, page int) (sdk.ExecutionHistoryPage, error) {
	return a.sdk.Executions().PageExecutions(a.ctx, projectID, status, page)
}

// PingResult represents the connectivity test result of a host
type PingResult struct {
	Success   bool   `json:"success"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
	SSHStage  string `json:"ssh_stage,omitempty"`
}

// ExecutionOptions represents parameters passed when launching a playbook
type ExecutionOptions struct {
	ExtraVars   string `json:"extra_vars,omitempty"`
	CheckMode   bool   `json:"check_mode"`
	DiffMode    bool   `json:"diff_mode"`
	Concurrency int    `json:"concurrency"`
	Limit       string `json:"limit"`
	Tags        string `json:"tags"`
	SkipTags    string `json:"skip_tags,omitempty"`
	TaskTimeout string `json:"task_timeout,omitempty"`
}

// PingHost tests SSH connectivity to a host and returns latency
func (a *App) PingHost(hostID int64) (*PingResult, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}

	if _, err := a.sdk.GetHost(hostID); err != nil {
		return nil, fmt.Errorf("host not found: %w", err)
	}
	start := time.Now()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	err := a.sdk.Inventory().TestConnectionWithTrustOnFirstUse(ctx, hostID)
	latency := time.Since(start).Milliseconds()

	if err != nil {
		return &PingResult{
			Success:   false,
			LatencyMs: latency,
			Error:     err.Error(),
			SSHStage:  util.SSHErrorStage(err),
		}, nil
	}

	return &PingResult{
		Success:   true,
		LatencyMs: latency,
	}, nil
}

// ExecuteProjectWithOptions starts executing a project with specific runtime options
func (a *App) ExecuteProjectWithOptions(projectID int64, options ExecutionOptions) (int64, error) {
	if a.sdk == nil {
		return 0, fmt.Errorf("SDK not initialized")
	}

	extraVars, err := parseDesktopExtraVars(options.ExtraVars)
	if err != nil {
		return 0, err
	}
	var taskTimeout time.Duration
	if value := strings.TrimSpace(options.TaskTimeout); value != "" {
		taskTimeout, err = time.ParseDuration(value)
		if err != nil || taskTimeout <= 0 {
			return 0, fmt.Errorf("task timeout must be a positive duration, such as 30s or 2m")
		}
	}
	sdkOpts := sdk.ExecutionOptions{
		Queue:       true,
		ExtraVars:   extraVars,
		CheckMode:   options.CheckMode,
		DiffMode:    options.DiffMode,
		Concurrency: options.Concurrency,
		Limit:       options.Limit,
		Tags:        options.Tags,
		SkipTags:    options.SkipTags,
		TaskTimeout: taskTimeout,
	}

	return a.sdk.Runner().StartWithOptions(a.ctx, projectID, sdkOpts, func(p sdk.Progress) {
		a.emitEvent("execution:progress", p)
	})
}
