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

const (
	projectAuditProtocolNormal    = 0
	projectAuditProtocolAuditPlan = 1
)

const (
	projectSelectColumns = `p.id, p.name, p.config, p.inventory_id, p.created_at, p.updated_at, COALESCE(b.directory, '')`
	projectFromClause    = `FROM projects p LEFT JOIN project_bundles b ON b.project_id=p.id`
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

func (s *Store) createProject(project *Project, auditProtocol int) (int64, error) {
	if project == nil {
		return 0, errors.New("project is required")
	}
	sealed, err := s.seal(project.Config)
	if err != nil {
		return 0, err
	}
	inventoryID := project.InventoryID
	if auditProtocol != projectAuditProtocolNormal {
		inventoryID = 0
	}
	result, err := s.db.Exec(
		`INSERT INTO projects (name, config, inventory_id, audit_protocol) VALUES (?, ?, ?, ?)`,
		project.Name, sealed, inventoryID, auditProtocol,
	)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// CreateProject creates a new project
func (s *Store) CreateProject(project *Project) (int64, error) {
	return s.createProject(project, projectAuditProtocolNormal)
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

func (s *Store) getProjectByProtocol(id int64, auditProtocol int) (*Project, error) {
	p := &Project{}
	err := s.db.QueryRow(
		`SELECT `+projectSelectColumns+` `+projectFromClause+` WHERE p.id=? AND p.audit_protocol=?`, id, auditProtocol,
	).Scan(&p.ID, &p.Name, &p.Config, &p.InventoryID, &p.CreatedAt, &p.UpdatedAt, &p.BundleDirectory)
	if errors.Is(err, sql.ErrNoRows) {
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

// GetProject retrieves a project by ID
func (s *Store) GetProject(id int64) (*Project, error) {
	return s.getProjectByProtocol(id, projectAuditProtocolNormal)
}

func (s *Store) listProjectsByProtocol(auditProtocol int) ([]Project, error) {
	rows, err := s.db.Query(
		`SELECT `+projectSelectColumns+` `+projectFromClause+` WHERE p.audit_protocol=?`, auditProtocol,
	)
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

// ListProjects retrieves all projects
func (s *Store) ListProjects() ([]Project, error) {
	return s.listProjectsByProtocol(projectAuditProtocolNormal)
}

func (s *Store) updateProjectByProtocol(id int64, project *Project, auditProtocol int) error {
	if project == nil {
		return errors.New("project is required")
	}
	sealed, err := s.seal(project.Config)
	if err != nil {
		return err
	}
	inventoryID := project.InventoryID
	if auditProtocol != projectAuditProtocolNormal {
		inventoryID = 0
	}
	result, err := s.db.Exec(
		`UPDATE projects SET name=?, config=?, inventory_id=?, updated_at=CURRENT_TIMESTAMP WHERE id=? AND audit_protocol=?`,
		project.Name, sealed, inventoryID, id, auditProtocol,
	)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		var storedProtocol int
		err := s.db.QueryRow(`SELECT audit_protocol FROM projects WHERE id=?`, id).Scan(&storedProtocol)
		if errors.Is(err, sql.ErrNoRows) {
			if auditProtocol == projectAuditProtocolNormal {
				return nil
			}
			return ErrProjectNotFound
		}
		if err != nil {
			return err
		}
		if storedProtocol == auditProtocol {
			return nil
		}
		return ErrProjectNotFound
	}
	return nil
}

// UpdateProject updates an existing project
func (s *Store) UpdateProject(id int64, project *Project) error {
	return s.updateProjectByProtocol(id, project, projectAuditProtocolNormal)
}

func (s *Store) deleteProjectByProtocol(id int64, auditProtocol int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var storedProtocol int
	err = tx.QueryRow(`SELECT audit_protocol FROM projects WHERE id=?`, id).Scan(&storedProtocol)
	if errors.Is(err, sql.ErrNoRows) {
		if auditProtocol == projectAuditProtocolAuditPlan {
			return ErrProjectNotFound
		}
		// Preserve legacy DeleteProject behavior for a missing ID.
		storedProtocol = projectAuditProtocolNormal
	} else if err != nil {
		return err
	} else if storedProtocol != auditProtocol {
		return ErrProjectNotFound
	}
	var directory string
	if err := tx.QueryRow(`DELETE FROM project_bundles WHERE project_id=? RETURNING directory`, id).Scan(&directory); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if directory != "" && !validBundleDirectory(directory) {
		return fmt.Errorf("invalid project bundle directory")
	}
	if _, err := tx.Exec(`DELETE FROM projects WHERE id=? AND audit_protocol=?`, id, auditProtocol); err != nil {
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

// DeleteProject deletes a project
func (s *Store) DeleteProject(id int64) error {
	return s.deleteProjectByProtocol(id, projectAuditProtocolNormal)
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

func (s *Store) updateProjectIfCurrentByProtocol(id int64, project *Project, baseConfig string, auditProtocol int) (bool, error) {
	if project == nil {
		return false, errors.New("project is required")
	}
	var original string
	err := s.db.QueryRow(`SELECT config FROM projects WHERE id=? AND audit_protocol=?`, id, auditProtocol).Scan(&original)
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
	inventoryID := project.InventoryID
	if auditProtocol != projectAuditProtocolNormal {
		inventoryID = 0
	}
	result, err := s.db.Exec(`UPDATE projects SET name=?,config=?,inventory_id=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND config=? AND audit_protocol=?`,
		project.Name, sealed, inventoryID, id, original, auditProtocol)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// UpdateProjectIfCurrent compares the original ciphertext in the UPDATE itself.
// This also detects another store writing between the SDK check and pin commit.
func (s *Store) UpdateProjectIfCurrent(id int64, project *Project, baseConfig string) (bool, error) {
	return s.updateProjectIfCurrentByProtocol(id, project, baseConfig, projectAuditProtocolNormal)
}

// Legacy play/task rows are never part of a restricted plan.
const ordinaryPlaybookOwner = `EXISTS (SELECT 1 FROM projects WHERE id=playbook_id AND audit_protocol=0)`

// duplicateProjectCandidateName 根据来源项目名和语言选项生成递增副本名称。
func duplicateProjectCandidateName(base string, english bool, seq int) string {
	name := strings.TrimSpace(base)
	if name == "" {
		name = "Project"
	}
	suffix := " 副本"
	if english {
		suffix = " Copy"
	}
	if seq <= 1 {
		return name + suffix
	}
	return fmt.Sprintf("%s%s %d", name, suffix, seq)
}

// DuplicateProject 在单个事务内复制普通项目的配置、引用以及关联的旧版 plays/tasks 记录。
// 仅允许复制 audit_protocol=0 的普通项目，排除 audit_plan、定时任务、触发器和执行历史。
// bundleDir 仅在来源项目为 bundle 项目时非空且必须通过 validBundleDirectory 校验。
// attach（可选）在取得新项目 ID 后、事务提交前执行（例如将临时私有目录重命名为最终目录）；
// 若 attach 返回 rollback 函数，则当事务提交失败时会调用该 rollback 函数以清理文件系统残留。
func (s *Store) DuplicateProject(sourceID int64, english bool, bundleDir string, attach func(newID int64) (func(), error)) (int64, error) {
	if bundleDir != "" && !validBundleDirectory(bundleDir) {
		return 0, fmt.Errorf("invalid project bundle directory")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	committed := false
	var rollbackFS func()
	defer func() {
		if !committed {
			_ = tx.Rollback()
			if rollbackFS != nil {
				rollbackFS()
			}
		}
	}()

	var srcName, srcConfigSealed, srcBundle string
	var srcInventoryID int64
	err = tx.QueryRow(
		`SELECT p.name, COALESCE(p.config, ''), COALESCE(p.inventory_id, 0), COALESCE(b.directory, '')
		 FROM projects p
		 LEFT JOIN project_bundles b ON b.project_id = p.id
		 WHERE p.id = ? AND p.audit_protocol = ?`,
		sourceID, projectAuditProtocolNormal,
	).Scan(&srcName, &srcConfigSealed, &srcInventoryID, &srcBundle)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrProjectNotFound
	}
	if err != nil {
		return 0, err
	}
	if srcBundle != "" {
		if bundleDir == "" {
			return 0, fmt.Errorf("bundle directory copy is required for bundle project")
		}
	} else if bundleDir != "" {
		return 0, fmt.Errorf("unexpected bundle directory for non-bundle project")
	}

	srcConfig, err := s.open(srcConfigSealed)
	if err != nil {
		return 0, err
	}
	newConfigSealed, err := s.seal(srcConfig)
	if err != nil {
		return 0, err
	}

	var newID int64
	for seq := 1; ; seq++ {
		candidate := duplicateProjectCandidateName(srcName, english, seq)
		result, err := tx.Exec(
			`INSERT INTO projects (name, config, inventory_id, audit_protocol) VALUES (?, ?, ?, ?)
			 ON CONFLICT(name) DO NOTHING`,
			candidate, newConfigSealed, srcInventoryID, projectAuditProtocolNormal,
		)
		if err != nil {
			return 0, err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if inserted == 0 {
			continue
		}
		newID, err = result.LastInsertId()
		if err != nil {
			return 0, err
		}
		break
	}

	if bundleDir != "" {
		if _, err := tx.Exec(`INSERT INTO project_bundles (project_id, directory) VALUES (?, ?)`, newID, bundleDir); err != nil {
			return 0, err
		}
	}

	if err := s.copyPlaysAndTasksTx(tx, sourceID, newID); err != nil {
		return 0, err
	}

	if attach != nil {
		rollbackFS, err = attach(newID)
		if err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	committed = true
	return newID, nil
}

// copyPlaysAndTasksTx 在同一事务内复制普通项目关联的旧版 plays 和 tasks 记录，并重映射 play_id。
func (s *Store) copyPlaysAndTasksTx(tx *sql.Tx, sourceID, targetID int64) error {
	playRows, err := tx.Query(
		`SELECT id, name, hosts, COALESCE(vars, ''), sort_order
		 FROM plays WHERE playbook_id = ? ORDER BY sort_order, id`,
		sourceID,
	)
	if err != nil {
		return err
	}
	type playRow struct {
		oldID int64
		name  string
		hosts string
		vars  string
		order int
	}
	var plays []playRow
	for playRows.Next() {
		var p playRow
		if err := playRows.Scan(&p.oldID, &p.name, &p.hosts, &p.vars, &p.order); err != nil {
			playRows.Close()
			return err
		}
		plays = append(plays, p)
	}
	if err := playRows.Err(); err != nil {
		playRows.Close()
		return err
	}
	playRows.Close()

	playIDMap := make(map[int64]int64, len(plays))
	for _, p := range plays {
		plainVars, err := s.open(p.vars)
		if err != nil {
			return err
		}
		sealedVars, err := s.seal(plainVars)
		if err != nil {
			return err
		}
		res, err := tx.Exec(
			`INSERT INTO plays (playbook_id, name, hosts, vars, sort_order) VALUES (?, ?, ?, ?, ?)`,
			targetID, p.name, p.hosts, sealedVars, p.order,
		)
		if err != nil {
			return err
		}
		newPlayID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		playIDMap[p.oldID] = newPlayID
	}

	taskRows, err := tx.Query(
		`SELECT play_id, name, action_type, COALESCE(action_args, ''), when_cond, tags, loop_text, retries, delay, ignore_errors, sort_order
		 FROM tasks WHERE playbook_id = ? ORDER BY sort_order, id`,
		sourceID,
	)
	if err != nil {
		return err
	}
	type taskRow struct {
		playID       sql.NullInt64
		name         string
		actionType   string
		actionArgs   string
		when         string
		tags         string
		loop         string
		retries      int
		delay        int
		ignoreErrors bool
		order        int
	}
	var tasks []taskRow
	for taskRows.Next() {
		var t taskRow
		if err := taskRows.Scan(&t.playID, &t.name, &t.actionType, &t.actionArgs, &t.when, &t.tags, &t.loop, &t.retries, &t.delay, &t.ignoreErrors, &t.order); err != nil {
			taskRows.Close()
			return err
		}
		tasks = append(tasks, t)
	}
	if err := taskRows.Err(); err != nil {
		taskRows.Close()
		return err
	}
	taskRows.Close()

	for _, t := range tasks {
		plainArgs, err := s.open(t.actionArgs)
		if err != nil {
			return err
		}
		sealedArgs, err := s.seal(plainArgs)
		if err != nil {
			return err
		}
		var newPlayID interface{}
		if t.playID.Valid {
			mapped, ok := playIDMap[t.playID.Int64]
			if ok {
				newPlayID = mapped
			}
		}
		if _, err := tx.Exec(
			`INSERT INTO tasks (playbook_id, play_id, name, action_type, action_args, when_cond, tags, loop_text, retries, delay, ignore_errors, sort_order)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			targetID, newPlayID, t.name, t.actionType, sealedArgs, t.when, t.tags, t.loop, t.retries, t.delay, t.ignoreErrors, t.order,
		); err != nil {
			return err
		}
	}
	return nil
}
