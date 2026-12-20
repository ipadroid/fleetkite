package sdk

import (
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/sdk/store"
)

// FleetKite is the main SDK entry point
type FleetKite struct {
	store             *store.Store
	inventory         *InventoryManager
	projects          *ProjectManager
	executions        *ExecutionManager
	stats             *StatsManager
	runner            *ExecutionRunner
	mu                sync.RWMutex
	terminalLibraryMu sync.Mutex
}

// New creates a new SDK instance
func New(dataDir string) (*FleetKite, error) {
	s, err := store.New(dataDir)
	if err != nil {
		return nil, err
	}

	sdk := &FleetKite{
		store:      s,
		inventory:  NewInventoryManager(s),
		projects:   NewProjectManager(s),
		executions: NewExecutionManager(s),
		stats:      NewStatsManager(s),
	}

	sdk.runner = NewExecutionRunner(sdk)

	return sdk, nil
}

// Inventory returns the InventoryManager
func (a *FleetKite) Inventory() *InventoryManager { return a.inventory }

// Projects returns the ProjectManager
func (a *FleetKite) Projects() *ProjectManager { return a.projects }

// Executions returns the ExecutionManager
func (a *FleetKite) Executions() *ExecutionManager { return a.executions }

// Stats returns the StatsManager
func (a *FleetKite) Stats() *StatsManager { return a.stats }

// Runner returns the ExecutionRunner
func (a *FleetKite) Runner() *ExecutionRunner { return a.runner }

// Store returns the underlying Store (for advanced use)
func (a *FleetKite) Store() *store.Store { return a.store }

// GetGlobalConfig returns the global configuration
func (a *FleetKite) GetGlobalConfig() (*GlobalConfig, error) {
	cfg, err := a.store.GetGlobalConfig()
	if err != nil {
		return nil, err
	}
	return &GlobalConfig{
		DefaultPort:         cfg.DefaultPort,
		DefaultUser:         cfg.DefaultUser,
		DefaultPassword:     cfg.DefaultPassword,
		DefaultKeyPath:      cfg.DefaultKeyPath,
		DefaultBecome:       cfg.DefaultBecome,
		DefaultBecomeMethod: cfg.DefaultBecomeMethod,
		DefaultBecomeUser:   cfg.DefaultBecomeUser,
		LogLevel:            cfg.LogLevel,
		LogFile:             cfg.LogFile,
		WorkspaceDir:        cfg.WorkspaceDir,
		Concurrency:         cfg.Concurrency,
		TimeoutSeconds:      cfg.TimeoutSeconds,
	}, nil
}

// UpdateGlobalConfig updates the global configuration
func (a *FleetKite) UpdateGlobalConfig(cfg *GlobalConfig) error {
	storeCfg := &store.GlobalConfig{
		DefaultPort:         cfg.DefaultPort,
		DefaultUser:         cfg.DefaultUser,
		DefaultPassword:     cfg.DefaultPassword,
		DefaultKeyPath:      cfg.DefaultKeyPath,
		DefaultBecome:       cfg.DefaultBecome,
		DefaultBecomeMethod: cfg.DefaultBecomeMethod,
		DefaultBecomeUser:   cfg.DefaultBecomeUser,
		LogLevel:            cfg.LogLevel,
		LogFile:             cfg.LogFile,
		WorkspaceDir:        cfg.WorkspaceDir,
		Concurrency:         cfg.Concurrency,
		TimeoutSeconds:      cfg.TimeoutSeconds,
	}
	return a.store.UpdateGlobalConfig(storeCfg)
}

// ListGroups returns all groups
func (a *FleetKite) ListGroups() ([]Group, error) {
	groups, err := a.store.ListGroups()
	if err != nil {
		return nil, err
	}
	result := make([]Group, len(groups))
	for i, g := range groups {
		result[i] = Group{
			ID:   g.ID,
			Name: g.Name,
			Vars: g.Vars,
		}
	}
	return result, nil
}

// CreateGroup creates a new group
func (a *FleetKite) CreateGroup(group *Group) (int64, error) {
	storeGroup := &store.Group{
		Name: group.Name,
		Vars: group.Vars,
	}
	return a.store.CreateGroup(storeGroup)
}

// GetGroup retrieves a group by ID
func (a *FleetKite) GetGroup(id int64) (*Group, error) {
	g, err := a.store.GetGroup(id)
	if err != nil {
		return nil, err
	}
	return &Group{
		ID:   g.ID,
		Name: g.Name,
		Vars: g.Vars,
	}, nil
}

// UpdateGroup updates an existing group
func (a *FleetKite) UpdateGroup(id int64, group *Group) error {
	storeGroup := &store.Group{
		Name: group.Name,
		Vars: group.Vars,
	}
	return a.store.UpdateGroup(id, storeGroup)
}

// DeleteGroup deletes a group
func (a *FleetKite) DeleteGroup(id int64) error {
	return a.store.DeleteGroup(id)
}

// ListHosts returns all hosts
func (a *FleetKite) ListHosts() ([]Host, error) {
	hosts, err := a.store.ListHosts()
	if err != nil {
		return nil, err
	}
	result := make([]Host, len(hosts))
	for i, h := range hosts {
		result[i] = Host{
			ID:           h.ID,
			Name:         h.Name,
			Notes:        h.Notes,
			ProfileOS:    h.ProfileOS,
			IP:           h.IP,
			Port:         h.Port,
			User:         h.User,
			Password:     h.Password,
			AuthMode:     h.AuthMode,
			CredentialID: h.CredentialID,
			KeyPath:      h.KeyPath,
			Vars:         h.Vars,
			Groups:       h.Groups(),
		}
	}
	return result, nil
}

// CreateHost creates a new host
func (a *FleetKite) CreateHost(host *Host) (int64, error) {
	if err := validateHostAuthentication(host, true); err != nil {
		return 0, err
	}
	storeHost := &store.Host{
		Name:         host.Name,
		Notes:        host.Notes,
		IP:           host.IP,
		Port:         host.Port,
		User:         host.User,
		Password:     host.Password,
		KeepPassword: host.KeepPassword,
		AuthMode:     host.AuthMode,
		CredentialID: host.CredentialID,
		KeyPath:      host.KeyPath,
		Vars:         host.Vars,
		GroupIDs:     host.Groups,
	}
	return a.store.CreateHost(storeHost)
}

// GetHost retrieves a host by ID
func (a *FleetKite) GetHost(id int64) (*Host, error) {
	h, err := a.store.GetHost(id)
	if err != nil {
		return nil, err
	}
	return &Host{
		ID:           h.ID,
		Name:         h.Name,
		Notes:        h.Notes,
		ProfileOS:    h.ProfileOS,
		IP:           h.IP,
		Port:         h.Port,
		User:         h.User,
		Password:     h.Password,
		AuthMode:     h.AuthMode,
		CredentialID: h.CredentialID,
		KeyPath:      h.KeyPath,
		Vars:         h.Vars,
		Groups:       h.Groups(),
	}, nil
}

// UpdateHost updates an existing host
func (a *FleetKite) UpdateHost(id int64, host *Host) error {
	if err := validateHostAuthentication(host, false); err != nil {
		return err
	}
	storeHost := &store.Host{
		Name:         host.Name,
		Notes:        host.Notes,
		IP:           host.IP,
		Port:         host.Port,
		User:         host.User,
		Password:     host.Password,
		KeepPassword: host.KeepPassword,
		AuthMode:     host.AuthMode,
		CredentialID: host.CredentialID,
		KeyPath:      host.KeyPath,
		Vars:         host.Vars,
		GroupIDs:     host.Groups,
	}
	return a.store.UpdateHost(id, storeHost)
}

// DeleteHost deletes a host
func (a *FleetKite) DeleteHost(id int64) error {
	return a.store.DeleteHost(id)
}

// RemoveHostFromGroup removes a host's membership in one group.
func (a *FleetKite) RemoveHostFromGroup(hostID, groupID int64) error {
	return a.store.RemoveHostFromGroup(hostID, groupID)
}

// ListProjects returns all projects
func (a *FleetKite) ListProjects() ([]Project, error) {
	projects, err := a.store.ListProjects()
	if err != nil {
		return nil, err
	}
	result := make([]Project, len(projects))
	for i, p := range projects {
		result[i] = Project{
			ID:              p.ID,
			Name:            p.Name,
			Config:          p.Config,
			InventoryID:     p.InventoryID,
			BundleDirectory: p.BundleDirectory,
		}
	}
	return result, nil
}

// CreateProject creates a new project
func (a *FleetKite) CreateProject(project *Project) (int64, error) {
	storeProject := &store.Project{
		Name:        project.Name,
		Config:      project.Config,
		InventoryID: project.InventoryID,
	}
	return a.store.CreateProject(storeProject)
}

// GetProject retrieves a project by ID
func (a *FleetKite) GetProject(id int64) (*Project, error) {
	p, err := a.store.GetProject(id)
	if err != nil {
		return nil, err
	}
	return &Project{
		ID:              p.ID,
		Name:            p.Name,
		Config:          p.Config,
		InventoryID:     p.InventoryID,
		BundleDirectory: p.BundleDirectory,
	}, nil
}

// UpdateProject updates an existing project
func (a *FleetKite) UpdateProject(id int64, project *Project) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.updateProjectLocked(id, project)
}

// updateProjectLocked overwrites an existing project. Caller holds a.mu.
func (a *FleetKite) updateProjectLocked(id int64, project *Project) error {
	storeProject := &store.Project{
		Name:        project.Name,
		Config:      project.Config,
		InventoryID: project.InventoryID,
	}
	return a.store.UpdateProject(id, storeProject)
}

// DeleteProject deletes a project
func (a *FleetKite) DeleteProject(id int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.store.DeleteProject(id)
}

// ListPlays returns all plays for a playbook
func (a *FleetKite) ListPlays(playbookID int64) ([]Play, error) {
	plays, err := a.store.ListPlays(playbookID)
	if err != nil {
		return nil, err
	}
	result := make([]Play, len(plays))
	for i, p := range plays {
		result[i] = Play{
			ID:         p.ID,
			PlaybookID: p.PlaybookID,
			Name:       p.Name,
			Hosts:      p.Hosts,
			Vars:       p.Vars,
			Order:      p.Order,
		}
	}
	return result, nil
}

// CreatePlay creates a new play
func (a *FleetKite) CreatePlay(play *Play) (int64, error) {
	storePlay := &store.Play{
		PlaybookID: play.PlaybookID,
		Name:       play.Name,
		Hosts:      play.Hosts,
		Vars:       play.Vars,
		Order:      play.Order,
	}
	return a.store.CreatePlay(storePlay)
}

// UpdatePlay updates an existing play
func (a *FleetKite) UpdatePlay(id int64, play *Play) error {
	storePlay := &store.Play{
		PlaybookID: play.PlaybookID,
		Name:       play.Name,
		Hosts:      play.Hosts,
		Vars:       play.Vars,
		Order:      play.Order,
	}
	return a.store.UpdatePlay(id, storePlay)
}

// DeletePlay deletes a play
func (a *FleetKite) DeletePlay(id int64) error {
	return a.store.DeletePlay(id)
}

// ListTasks returns all tasks for a playbook
func (a *FleetKite) ListTasks(playbookID int64) ([]Task, error) {
	tasks, err := a.store.ListTasks(playbookID)
	if err != nil {
		return nil, err
	}
	result := make([]Task, len(tasks))
	for i, t := range tasks {
		result[i] = Task{
			ID:           t.ID,
			PlaybookID:   t.PlaybookID,
			PlayID:       t.PlayID,
			Name:         t.Name,
			ActionType:   t.ActionType,
			ActionArgs:   t.ActionArgs,
			When:         t.When,
			Tags:         t.Tags,
			Loop:         t.Loop,
			Retries:      t.Retries,
			Delay:        t.Delay,
			IgnoreErrors: t.IgnoreErrors,
			Order:        t.Order,
		}
	}
	return result, nil
}

// CreateTask creates a new task
func (a *FleetKite) CreateTask(task *Task) (int64, error) {
	storeTask := &store.Task{
		PlaybookID:   task.PlaybookID,
		PlayID:       task.PlayID,
		Name:         task.Name,
		ActionType:   task.ActionType,
		ActionArgs:   task.ActionArgs,
		When:         task.When,
		Tags:         task.Tags,
		Loop:         task.Loop,
		Retries:      task.Retries,
		Delay:        task.Delay,
		IgnoreErrors: task.IgnoreErrors,
		Order:        task.Order,
	}
	return a.store.CreateTask(storeTask)
}

// UpdateTask updates an existing task
func (a *FleetKite) UpdateTask(id int64, task *Task) error {
	storeTask := &store.Task{
		PlaybookID:   task.PlaybookID,
		PlayID:       task.PlayID,
		Name:         task.Name,
		ActionType:   task.ActionType,
		ActionArgs:   task.ActionArgs,
		When:         task.When,
		Tags:         task.Tags,
		Loop:         task.Loop,
		Retries:      task.Retries,
		Delay:        task.Delay,
		IgnoreErrors: task.IgnoreErrors,
		Order:        task.Order,
	}
	return a.store.UpdateTask(id, storeTask)
}

// DeleteTask deletes a task
func (a *FleetKite) DeleteTask(id int64) error {
	return a.store.DeleteTask(id)
}

// ListRoles returns all roles
func (a *FleetKite) ListRoles() ([]Role, error) {
	roles, err := a.store.ListRoles()
	if err != nil {
		return nil, err
	}
	result := make([]Role, len(roles))
	for i, r := range roles {
		createdAt, _ := time.Parse("2006-01-02 15:04:05", r.CreatedAt)
		result[i] = Role{
			ID:        r.ID,
			Name:      r.Name,
			TasksPath: r.TasksPath,
			VarsPath:  r.VarsPath,
			CreatedAt: createdAt,
		}
	}
	return result, nil
}

// CreateRole creates a new role
func (a *FleetKite) CreateRole(role *Role) (int64, error) {
	storeRole := &store.Role{
		Name:      role.Name,
		TasksPath: role.TasksPath,
		VarsPath:  role.VarsPath,
	}
	return a.store.CreateRole(storeRole)
}

// UpdateRole updates an existing role
func (a *FleetKite) UpdateRole(id int64, role *Role) error {
	storeRole := &store.Role{
		Name:      role.Name,
		TasksPath: role.TasksPath,
		VarsPath:  role.VarsPath,
	}
	return a.store.UpdateRole(id, storeRole)
}

// DeleteRole deletes a role
func (a *FleetKite) DeleteRole(id int64) error {
	return a.store.DeleteRole(id)
}

// GetRole returns a role by ID
func (a *FleetKite) GetRole(id int64) (*Role, error) {
	r, err := a.store.GetRole(id)
	if err != nil {
		return nil, err
	}
	createdAt, _ := time.Parse("2006-01-02 15:04:05", r.CreatedAt)
	return &Role{
		ID:        r.ID,
		Name:      r.Name,
		TasksPath: r.TasksPath,
		VarsPath:  r.VarsPath,
		CreatedAt: createdAt,
	}, nil
}

// Close closes the SDK and releases resources
func (a *FleetKite) Close() error {
	return a.store.Close()
}
