package sdk

import (
	"errors"
	"os"
)

// RoleFileChange distinguishes a missing optional entry from an existing empty file.
type RoleFileChange struct {
	Section string `json:"section"`
	Path    string `json:"path"`
	Base    string `json:"base"`
	Content string `json:"content"`
	Missing bool   `json:"missing"`
}

func (a *FleetKite) SaveProjectRoleChanges(projectID int64, name string, changes []RoleFileChange) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	root, err := a.openProjectRoleRoot(projectID, name, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return saveRoleChanges(root, changes)
}

// SaveRoleDirChanges is called with the desktop public-role lock held.
func SaveRoleDirChanges(dir string, changes []RoleFileChange) error {
	root, err := openRoleDirRoot(dir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return saveRoleChanges(root, changes)
}

func saveRoleChanges(root *os.Root, changes []RoleFileChange) error {
	fields := make([]roleField, 0, len(changes))
	seen := map[string]bool{}
	for i := range changes {
		change := &changes[i]
		clean, err := validateRoleSectionPath(change.Section, change.Path)
		if err != nil {
			return err
		}
		path := change.Section + "/" + clean
		if seen[path] || clean != change.Path || int64(len(change.Content)) > maxManagedFileSize {
			return errors.New("duplicate, invalid or oversized role file")
		}
		seen[path] = true
		current, err := readRegularFileInRoot(root, path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if change.Missing != (err != nil) || current != change.Base {
			return ErrProjectEditConflict
		}
		fields = append(fields, roleField{path, &change.Content})
	}
	// No file is staged until every old version has been checked.
	return updateRoleFiles(root, fields)
}
