package sdk

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/store"
)

type ManagedPlugin struct {
	Info            workflow.PluginInfo `json:"info"`
	Approval        *extension.Approval `json:"approval,omitempty"`
	UpgradeProjects []int64             `json:"upgradeProjects,omitempty"`
}

type PluginProject struct {
	ID        int64                    `json:"id"`
	Name      string                   `json:"name"`
	Pins      map[string]extension.Pin `json:"pins"`
	LockError string                   `json:"lockError,omitempty"`
}

type PluginManagement struct {
	Plugins  []ManagedPlugin `json:"plugins"`
	Projects []PluginProject `json:"projects"`
}

func (a *FleetKite) PluginManagement() (PluginManagement, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	packages := extension.Store(a.store.DataDir())
	bundles, err := packages.Installed()
	if err != nil {
		return PluginManagement{}, err
	}
	approvals, err := packages.Approvals(bundles)
	if err != nil {
		return PluginManagement{}, err
	}
	projects, err := a.pluginProjects()
	if err != nil {
		return PluginManagement{}, err
	}
	plugins := make([]ManagedPlugin, 0, len(bundles))
	for _, bundle := range bundles {
		item := ManagedPlugin{Info: workflow.ExternalPluginInfo(bundle)}
		if approval, ok := approvals[bundle.Digest]; ok {
			approval.HTTPEndpoints = maps.Clone(approval.HTTPEndpoints)
			for alias, endpoint := range approval.HTTPEndpoints {
				endpoint.URL = ""
				approval.HTTPEndpoints[alias] = endpoint
			}
			approval.ArtifactSources = maps.Clone(approval.ArtifactSources)
			for alias, source := range approval.ArtifactSources {
				source.URL = ""
				approval.ArtifactSources[alias] = source
			}
			item.Approval = &approval
		}
		for _, project := range projects {
			if pin, ok := project.Pins[bundle.Manifest.ID]; ok && extension.CompareVersions(pin.Version, bundle.Manifest.Version) < 0 {
				item.UpgradeProjects = append(item.UpgradeProjects, project.ID)
			}
		}
		plugins = append(plugins, item)
	}
	return PluginManagement{Plugins: plugins, Projects: projects}, nil
}

func (a *FleetKite) InstallPlugin(filename string) (ManagedPlugin, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	source, err := extension.OpenSource(filename)
	if err != nil {
		return ManagedPlugin{}, err
	}
	bundle, err := extension.Store(a.store.DataDir()).Install(source)
	if err != nil {
		return ManagedPlugin{}, err
	}
	return ManagedPlugin{Info: workflow.ExternalPluginInfo(bundle)}, nil
}

func (a *FleetKite) PluginSuggestedRoots(id, digest string) ([]extension.TextRoots, error) {
	scopes, err := a.PluginSuggestedScopes(id, digest)
	return scopes.TextRoots, err
}

func (a *FleetKite) PluginSuggestedScopes(id, digest string) (extension.ApprovalScopes, error) {
	if digest == "" {
		return extension.ApprovalScopes{}, fmt.Errorf("plugin SHA-256 is required")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	packages := extension.Store(a.store.DataDir())
	bundle, err := packages.Select(id, "", digest)
	if err != nil {
		return extension.ApprovalScopes{}, err
	}
	return packages.SuggestedScopes(bundle)
}

func (a *FleetKite) ApprovePlugin(id, digest string, roots []extension.TextRoots) error {
	return a.ApprovePluginWithScopes(id, digest, extension.ApprovalScopes{TextRoots: roots})
}

func (a *FleetKite) ApprovePluginWithScopes(id, digest string, scopes extension.ApprovalScopes) error {
	if digest == "" {
		return fmt.Errorf("plugin SHA-256 is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	packages := extension.Store(a.store.DataDir())
	bundle, err := packages.Select(id, "", digest)
	if err != nil {
		return err
	}
	return packages.ApproveWithScopes(bundle, scopes)
}

func (a *FleetKite) RevokePlugin(id, digest string) error {
	if digest == "" {
		return fmt.Errorf("plugin SHA-256 is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	packages := extension.Store(a.store.DataDir())
	bundle, err := packages.Select(id, "", digest)
	if err != nil {
		return err
	}
	return packages.Revoke(bundle)
}

func (a *FleetKite) ChangeProjectPlugin(projectID int64, id, previous, digest string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.changeProjectPluginLocked(projectID, id, previous, digest)
}

// SwitchReviewedPlugin rechecks saved dependencies and (for batch upgrades)
// approval under the same SDK lock as edits, revocations and the pin change.
func (a *FleetKite) SwitchReviewedPlugin(projectID int64, id, previous, digest string, requireApproval bool) error {
	if previous == "" || digest == "" || previous == digest {
		return errors.New("plugin switch requires distinct previous and next digests")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	report, err := a.PreviewPluginChange(projectID, id, digest)
	if err != nil {
		return err
	}
	if report.HasErrors() {
		return errors.New("project compatibility check failed; review the project before switching versions")
	}
	if requireApproval && !report.Approved {
		return errors.New("batch upgrade requires an approved plugin version")
	}
	return a.changeProjectPluginLocked(projectID, id, previous, digest)
}

func (a *FleetKite) changeProjectPluginLocked(projectID int64, id, previous, digest string) error {
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return err
	}
	dir := a.pluginProjectDirectory(project)
	var pin *extension.Pin
	if digest != "" {
		bundle, err := extension.Store(a.store.DataDir()).Select(id, "", digest)
		if err != nil {
			return err
		}
		pin = &extension.Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
		if project.BundleDirectory == "" {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
		}
	} else if previous == "" || !extension.ValidID(id) {
		return fmt.Errorf("provide an exact project dependency to remove")
	}
	return extension.SetProjectPin(dir, id, previous, pin)
}

func (a *FleetKite) UninstallPlugin(id, digest string) error {
	if digest == "" {
		return fmt.Errorf("plugin SHA-256 is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	projects, err := a.pluginProjects()
	if err != nil {
		return err
	}
	// Audit plans have their own editor and must never appear as ordinary
	// upgrade targets. Their pins still protect installed packages.
	plans, err := a.store.ListAuditPlans()
	if err != nil {
		return err
	}
	for i := range plans {
		lock, err := extension.ReadLock(a.pluginProjectDirectory(&plans[i]))
		if err != nil {
			return errors.New("cannot verify audit plan dependencies")
		}
		if lock.Plugins[id].Digest == digest {
			return fmt.Errorf("plugin is pinned by audit plan %q", plans[i].Name)
		}
	}
	var names []string
	for _, project := range projects {
		if project.LockError != "" {
			return fmt.Errorf("check plugin dependencies for project %q: %s", project.Name, project.LockError)
		}
		if project.Pins[id].Digest == digest {
			names = append(names, project.Name)
		}
	}
	if len(names) != 0 {
		return fmt.Errorf("plugin is pinned by %s; remove or replace the project dependency first", strings.Join(names, ", "))
	}
	return extension.Store(a.store.DataDir()).Uninstall(id, digest)
}

func (a *FleetKite) pluginProjects() ([]PluginProject, error) {
	projects, err := a.store.ListProjects()
	if err != nil {
		return nil, err
	}
	result := make([]PluginProject, 0, len(projects))
	for i := range projects {
		p := &projects[i]
		item := PluginProject{ID: p.ID, Name: p.Name}
		lock, err := extension.ReadLock(a.pluginProjectDirectory(p))
		if err != nil {
			item.LockError = err.Error()
		} else {
			item.Pins = lock.Plugins
		}
		result = append(result, item)
	}
	slices.SortFunc(result, func(a, b PluginProject) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}

func (a *FleetKite) pluginProjectDirectory(project *store.Project) string {
	if project.BundleDirectory != "" {
		return project.BundleDirectory
	}
	return a.store.ProjectRolesDir(project.ID)
}

// UpdateProjectWithPluginPins saves a task edit and its selected dependencies.
// Existing project pins can only be switched through plugin management.
func (a *FleetKite) UpdateProjectWithPluginPins(id int64, project *Project, choices map[string]string) error {
	if project == nil {
		return fmt.Errorf("project is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveWithPluginPinsLocked(id, choices, func() error { return a.updateProjectLocked(id, project) })
}

// UpdateProjectIfCurrent saves a project only when its stored playbook text
// still equals baseConfig. The comparison, pin check, and save share one lock.
func (a *FleetKite) UpdateProjectIfCurrent(id int64, project *Project, choices map[string]string, baseConfig string) error {
	if project == nil {
		return fmt.Errorf("project is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current, err := a.store.GetProject(id)
	if err != nil {
		if isProjectEditTargetMissing(err) {
			return ErrProjectEditConflict
		}
		return err
	}
	if current.Config != baseConfig {
		return ErrProjectEditConflict
	}
	err = a.saveWithPluginPinsLocked(id, choices, func() error {
		next := &store.Project{Name: project.Name, Config: project.Config, InventoryID: project.InventoryID}
		saved, err := a.store.UpdateProjectIfCurrent(id, next, baseConfig)
		if err == nil && !saved {
			return ErrProjectEditConflict
		}
		return err
	})
	if errors.Is(err, store.ErrProjectNotFound) {
		return ErrProjectEditConflict
	}
	return err
}

// Caller holds a.mu. Both project editors must resolve the exact digest and
// check an existing project pin under the same lock before saving.
func (a *FleetKite) saveWithPluginPinsLocked(id int64, choices map[string]string, save func() error) error {
	current, err := a.store.GetProject(id)
	if err != nil {
		return err
	}
	packages := extension.Store(a.store.DataDir())
	pins := make(map[string]extension.Pin, len(choices))
	for pluginID, digest := range choices {
		if digest == "" {
			return fmt.Errorf("plugin %s requires an exact SHA-256", pluginID)
		}
		bundle, err := packages.Select(pluginID, "", digest)
		if err != nil {
			return err
		}
		pins[pluginID] = extension.Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
	}
	if len(pins) == 0 {
		return save()
	}
	dir := a.pluginProjectDirectory(current)
	if current.BundleDirectory == "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	return extension.SaveWithProjectPins(dir, pins, save)
}

// ValidatePluginTask checks draft arguments against the exact installed package.
func (a *FleetKite) ValidatePluginTask(id, digest string, args map[string]any) ([]extension.PluginDraftIssue, error) {
	if digest == "" {
		return nil, fmt.Errorf("plugin SHA-256 is required")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	bundle, err := extension.Store(a.store.DataDir()).Select(id, "", digest)
	if err != nil {
		return nil, err
	}
	return bundle.DraftIssues(args), nil
}
