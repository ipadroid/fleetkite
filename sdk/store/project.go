package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Project represents a project in the database
type Project struct {
	ID              int64
	Name            string
	Config          string
	InventoryID     int64
	CreatedAt       string
	UpdatedAt       string
	BundleDirectory string
}

// ErrProjectNotFound is returned when a project is not found
var ErrProjectNotFound = errors.New("project not found")

// CreateProject creates a new project
func (s *Store) CreateProject(project *Project) (int64, error) {
	encoded := *project
	var sealErr error
	encoded.Config, sealErr = s.seal(project.Config)
	if sealErr != nil {
		return 0, sealErr
	}
	project = &encoded

	result, err := s.db.Exec(
		`INSERT INTO projects (name, config, inventory_id) VALUES (?, ?, ?)`,
		project.Name, project.Config, project.InventoryID,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// CreateImportedProject saves a new project with a unique name and an optional bundle directory.
func (s *Store) CreateImportedProject(name, config, directory string) (int64, string, error) {
	sealed, err := s.seal(config)
	if err != nil {
		return 0, "", err
	}
	if directory != "" && !validBundleDirectory(directory) {
		return 0, "", fmt.Errorf("invalid project bundle directory")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	candidate := name
	for number := 2; ; number++ {
		result, err := tx.Exec(`INSERT INTO projects (name, config, inventory_id) VALUES (?, ?, 0)
			ON CONFLICT(name) DO NOTHING`, candidate, sealed)
		if err != nil {
			return 0, "", err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return 0, "", err
		}
		if inserted == 0 {
			candidate = fmt.Sprintf("%s (%d)", name, number)
			continue
		}
		id, err := result.LastInsertId()
		if err != nil {
			return 0, "", err
		}
		if directory != "" {
			if _, err := tx.Exec(`INSERT INTO project_bundles (project_id, directory) VALUES (?, ?)`, id, directory); err != nil {
				return 0, "", err
			}
		}
		if err := tx.Commit(); err != nil {
			return 0, "", err
		}
		return id, candidate, nil
	}
}

// ProjectBundlesDir returns the private root for imported assets.
func (s *Store) ProjectBundlesDir() string { return filepath.Join(s.dataDir, "project-bundles") }

// ProjectRolesDir is the private role workspace for a project that uses shared playbook assets.
func (s *Store) ProjectRolesDir(id int64) string {
	return filepath.Join(s.dataDir, "project-roles", strconv.FormatInt(id, 10))
}

// ProjectBundleDirectory returns an empty path when the project uses the global workspace.
func (s *Store) ProjectBundleDirectory(id int64) (string, error) {
	var directory string
	err := s.db.QueryRow(`SELECT directory FROM project_bundles WHERE project_id=?`, id).Scan(&directory)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.bundlePath(directory)
}

func (s *Store) bundlePath(directory string) (string, error) {
	if directory == "" {
		return "", nil
	}
	if !validBundleDirectory(directory) {
		return "", fmt.Errorf("invalid project bundle directory")
	}
	return filepath.Join(s.ProjectBundlesDir(), directory), nil
}

func validBundleDirectory(directory string) bool {
	return filepath.IsLocal(directory) && filepath.Base(directory) == directory && strings.HasPrefix(directory, "bundle-")
}

// GetProject retrieves a project by ID
func (s *Store) GetProject(id int64) (*Project, error) {
	p := &Project{}
	err := s.db.QueryRow(
		`SELECT p.id, p.name, p.config, p.inventory_id, p.created_at, p.updated_at, COALESCE(b.directory, '')
		 FROM projects p LEFT JOIN project_bundles b ON b.project_id=p.id WHERE p.id=?`, id,
	).Scan(&p.ID, &p.Name, &p.Config, &p.InventoryID, &p.CreatedAt, &p.UpdatedAt, &p.BundleDirectory)
	if err == sql.ErrNoRows {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = s.decodeProject(p); err != nil {
		return nil, err
	}
	return p, nil
}

// ListProjects retrieves all projects
func (s *Store) ListProjects() ([]Project, error) {
	rows, err := s.db.Query(`SELECT p.id, p.name, p.config, p.inventory_id, p.created_at, p.updated_at, COALESCE(b.directory, '')
		FROM projects p LEFT JOIN project_bundles b ON b.project_id=p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var projects []Project
	for rows.Next() {
		var p Project
		err := rows.Scan(&p.ID, &p.Name, &p.Config, &p.InventoryID, &p.CreatedAt, &p.UpdatedAt, &p.BundleDirectory)
		if err != nil {
			return nil, err
		}
		if err = s.decodeProject(&p); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, rows.Err()
}

// UpdateProject updates an existing project
func (s *Store) UpdateProject(id int64, project *Project) error {
	encoded := *project
	var sealErr error
	encoded.Config, sealErr = s.seal(project.Config)
	if sealErr != nil {
		return sealErr
	}
	project = &encoded

	_, err := s.db.Exec(
		`UPDATE projects SET name=?, config=?, inventory_id=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		project.Name, project.Config, project.InventoryID, id,
	)
	return err
}

// DeleteProject deletes a project
func (s *Store) DeleteProject(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var directory string
	if err := tx.QueryRow(`DELETE FROM project_bundles WHERE project_id=? RETURNING directory`, id).Scan(&directory); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if directory != "" && !validBundleDirectory(directory) {
		return fmt.Errorf("invalid project bundle directory")
	}
	if _, err := tx.Exec(`DELETE FROM projects WHERE id=?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if directory != "" {
		return root.RemoveAll(filepath.Join("project-bundles", directory))
	}
	return root.RemoveAll(filepath.Join("project-roles", strconv.FormatInt(id, 10)))
}

func (s *Store) decodeProject(value *Project) error {
	var err error
	value.Config, err = s.open(value.Config)
	if err != nil {
		return err
	}
	value.BundleDirectory, err = s.bundlePath(value.BundleDirectory)
	return err
}

// UpdateProjectIfCurrent compares the original ciphertext in the UPDATE itself.
// This also detects another store writing between the SDK check and pin commit.
func (s *Store) UpdateProjectIfCurrent(id int64, project *Project, baseConfig string) (bool, error) {
	var original string
	err := s.db.QueryRow("SELECT config FROM projects WHERE id=?", id).Scan(&original)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	plain, err := s.open(original)
	if err != nil || plain != baseConfig {
		return false, err
	}
	sealed, err := s.seal(project.Config)
	if err != nil {
		return false, err
	}
	result, err := s.db.Exec(`UPDATE projects SET name=?,config=?,inventory_id=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND config=?`,
		project.Name, sealed, project.InventoryID, id, original)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}
