package sdk

import (
	"context"

	"github.com/ipadroid/fleetkite/sdk/store"
)

// ProjectManager manages projects
type ProjectManager struct {
	store *store.Store
}

// NewProjectManager creates a new ProjectManager
func NewProjectManager(s *store.Store) *ProjectManager {
	return &ProjectManager{store: s}
}

// CreateProject creates a new project
func (m *ProjectManager) CreateProject(ctx context.Context, project *Project) (int64, error) {
	storeProject := &store.Project{
		Name:        project.Name,
		Config:      project.Config,
		InventoryID: project.InventoryID,
	}
	return m.store.CreateProject(storeProject)
}

// GetProject retrieves a project by ID
func (m *ProjectManager) GetProject(ctx context.Context, id int64) (*Project, error) {
	p, err := m.store.GetProject(id)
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

// ListProjects retrieves all projects
func (m *ProjectManager) ListProjects(ctx context.Context) ([]Project, error) {
	projects, err := m.store.ListProjects()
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

// UpdateProject updates an existing project
func (m *ProjectManager) UpdateProject(ctx context.Context, id int64, project *Project) error {
	storeProject := &store.Project{
		Name:        project.Name,
		Config:      project.Config,
		InventoryID: project.InventoryID,
	}
	return m.store.UpdateProject(id, storeProject)
}

// DeleteProject deletes a project
func (m *ProjectManager) DeleteProject(ctx context.Context, id int64) error {
	return m.store.DeleteProject(id)
}
