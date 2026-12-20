package store

// CreateAuditPlan stores an independent read-only audit plan as a restricted project.
// It shares the project ID space and directory layout, always with InventoryID=0.
func (s *Store) CreateAuditPlan(p *Project) (int64, error) {
	return s.createProject(p, projectAuditProtocolAuditPlan)
}

// GetAuditPlan retrieves a read-only audit plan by ID.
func (s *Store) GetAuditPlan(id int64) (*Project, error) {
	return s.getProjectByProtocol(id, projectAuditProtocolAuditPlan)
}

// ListAuditPlans retrieves all read-only audit plans.
func (s *Store) ListAuditPlans() ([]Project, error) {
	return s.listProjectsByProtocol(projectAuditProtocolAuditPlan)
}

// UpdateAuditPlanIfCurrent updates an audit plan only when the stored configuration still matches baseConfig.
func (s *Store) UpdateAuditPlanIfCurrent(id int64, p *Project, baseConfig string) (bool, error) {
	return s.updateProjectIfCurrentByProtocol(id, p, baseConfig, projectAuditProtocolAuditPlan)
}

// DeleteAuditPlan removes a read-only audit plan and its project directory.
func (s *Store) DeleteAuditPlan(id int64) error {
	return s.deleteProjectByProtocol(id, projectAuditProtocolAuditPlan)
}
