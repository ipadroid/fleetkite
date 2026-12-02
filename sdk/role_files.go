package sdk

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ipadroid/fleetkite/config"
)

// maxManagedFileSize 限制角色文件与项目任务文件的单文件读写上限为 4 MiB。
const maxManagedFileSize int64 = 4 << 20

var roleFileSections = []string{"tasks", "vars", "handlers", "templates"}

// RoleFileEntry 表示角色目录（tasks/vars/handlers/templates）下的单个可管理文件
type RoleFileEntry struct {
	Section string `json:"section"`  // "tasks" | "vars" | "handlers" | "templates"
	Path    string `json:"path"`     // 相对 section 目录的路径，统一使用 "/" 分隔，如 "main.yml"、"sub/install.yml"、"nginx.conf.j2"
	IsEntry bool   `json:"is_entry"` // tasks/vars/handlers: main.yml 或 main.yaml；templates: main.j2
}

// isValidRoleSection 判断 section 是否属于受支持的角色目录分区。
func isValidRoleSection(section string) bool {
	switch section {
	case "tasks", "vars", "handlers", "templates":
		return true
	default:
		return false
	}
}

// hasYAMLFileExt 检查路径是否以 .yml 或 .yaml（大小写不敏感）结尾。
func hasYAMLFileExt(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return ext == ".yml" || ext == ".yaml"
}

// normalizeSafeLocalPath 校验并规范化相对路径，防路径穿越、反斜杠、空字节及隐藏段。
func normalizeSafeLocalPath(raw string) (string, []string, error) {
	if raw == "" {
		return "", nil, fmt.Errorf("path cannot be empty")
	}
	if strings.ContainsAny(raw, "\\\x00") {
		return "", nil, fmt.Errorf("path %q contains illegal characters", raw)
	}
	if strings.HasPrefix(raw, "/") || strings.HasSuffix(raw, "/") {
		return "", nil, fmt.Errorf("path %q must be a relative file path", raw)
	}
	if !filepath.IsLocal(raw) {
		return "", nil, fmt.Errorf("path %q is not a safe local path", raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", nil, fmt.Errorf("path %q contains parent traversal segment", raw)
		}
	}
	clean := path.Clean(raw)
	if clean == "" || clean == "." || !filepath.IsLocal(clean) {
		return "", nil, fmt.Errorf("path %q is not a safe local path", raw)
	}
	segments := strings.Split(clean, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", nil, fmt.Errorf("path %q contains invalid segment %q", raw, seg)
		}
	}
	return clean, segments, nil
}

// validateRoleSectionPath 校验角色分区及相对路径是否合法。
func validateRoleSectionPath(section, relPath string) (string, error) {
	if !isValidRoleSection(section) {
		return "", fmt.Errorf("invalid role section %q", section)
	}
	clean, _, err := normalizeSafeLocalPath(relPath)
	if err != nil {
		return "", err
	}
	if section != "templates" && !hasYAMLFileExt(clean) {
		return "", fmt.Errorf("role %s file %q must use .yml or .yaml extension", section, clean)
	}
	return clean, nil
}

// isRoleEntryFile 判断文件是否为所在分区的默认入口文件。
func isRoleEntryFile(section, cleanPath string) bool {
	if section == "templates" {
		return cleanPath == "main.j2"
	}
	return cleanPath == "main.yml" || cleanPath == "main.yaml"
}

// isProtectedRoleEntry 判断是否为禁止删除和重命名的主任务入口文件。
func isProtectedRoleEntry(section, cleanPath string) bool {
	return section == "tasks" && (cleanPath == "main.yml" || cleanPath == "main.yaml")
}

// verifyParentDirsInRoot 逐级校验目标文件的父目录均非符号链接且为目录；create=true 时自动创建缺失目录。
func verifyParentDirsInRoot(root *os.Root, cleanPath string, create bool) error {
	dir := path.Dir(cleanPath)
	if dir == "." {
		return nil
	}
	parts := strings.Split(dir, "/")
	current := ""
	for _, part := range parts {
		if current == "" {
			current = part
		} else {
			current = current + "/" + part
		}
		native := filepath.FromSlash(current)
		info, err := root.Lstat(native)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%s must be a directory", current)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !create {
			return err
		}
		if err := root.Mkdir(native, 0700); err != nil {
			return err
		}
	}
	return nil
}

// readRegularFileInRoot 在 os.Root 边界内读取常规文件，拦截符号链接和超过 4 MiB 的文件。
func readRegularFileInRoot(root *os.Root, cleanPath string) (string, error) {
	if err := verifyParentDirsInRoot(root, cleanPath, false); err != nil {
		return "", err
	}
	native := filepath.FromSlash(cleanPath)
	info, err := root.Lstat(native)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s must be a regular file", cleanPath)
	}
	if info.Size() > maxManagedFileSize {
		return "", fmt.Errorf("file %s exceeds maximum size of 4 MiB", cleanPath)
	}
	file, err := root.Open(native)
	if err != nil {
		return "", err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !stat.Mode().IsRegular() {
		return "", fmt.Errorf("%s must be a regular file", cleanPath)
	}
	if stat.Size() > maxManagedFileSize {
		return "", fmt.Errorf("file %s exceeds maximum size of 4 MiB", cleanPath)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxManagedFileSize+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > maxManagedFileSize {
		return "", fmt.Errorf("file %s exceeds maximum size of 4 MiB", cleanPath)
	}
	return string(data), nil
}

// writeRegularFileInRoot 在 os.Root 边界内以临时文件加 Rename 的方式原子写入文件。
func writeRegularFileInRoot(root *os.Root, cleanPath, content string, createOnly bool) error {
	if int64(len(content)) > maxManagedFileSize {
		return fmt.Errorf("file %s exceeds maximum size of 4 MiB", cleanPath)
	}
	if err := verifyParentDirsInRoot(root, cleanPath, true); err != nil {
		return err
	}
	native := filepath.FromSlash(cleanPath)
	info, err := root.Lstat(native)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file", cleanPath)
		}
		if createOnly {
			return fmt.Errorf("file %s already exists", cleanPath)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	parent := path.Dir(cleanPath)
	tempName := ".fleetkite-" + rand.Text()
	tempRel := tempName
	if parent != "." {
		tempRel = parent + "/" + tempName
	}
	tempNative := filepath.FromSlash(tempRel)

	tempFile, err := root.OpenFile(tempNative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = root.Remove(tempNative)
		}
	}()

	if _, writeErr := io.WriteString(tempFile, content); writeErr != nil {
		_ = tempFile.Close()
		return writeErr
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		return closeErr
	}

	if createOnly {
		if _, statErr := root.Lstat(native); statErr == nil {
			return fmt.Errorf("file %s already exists", cleanPath)
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return statErr
		}
	}
	if err := root.Rename(tempNative, native); err != nil {
		return err
	}
	committed = true
	return nil
}

// renameRegularFileInRoot 在 os.Root 边界内安全重命名常规文件，目标已存在时拒绝覆盖。
func renameRegularFileInRoot(root *os.Root, oldClean, newClean string) error {
	if err := verifyParentDirsInRoot(root, oldClean, false); err != nil {
		return err
	}
	oldNative := filepath.FromSlash(oldClean)
	oldInfo, err := root.Lstat(oldNative)
	if err != nil {
		return err
	}
	if !oldInfo.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file", oldClean)
	}
	if err := verifyParentDirsInRoot(root, newClean, true); err != nil {
		return err
	}
	newNative := filepath.FromSlash(newClean)
	if _, err := root.Lstat(newNative); err == nil {
		return fmt.Errorf("target file %s already exists", newClean)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.Rename(oldNative, newNative)
}

// deleteRegularFileInRoot 在 os.Root 边界内安全删除常规文件，拒绝符号链接或目录。
func deleteRegularFileInRoot(root *os.Root, cleanPath string) error {
	if err := verifyParentDirsInRoot(root, cleanPath, false); err != nil {
		return err
	}
	native := filepath.FromSlash(cleanPath)
	info, err := root.Lstat(native)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file", cleanPath)
	}
	return root.Remove(native)
}

// listRoleRootFiles 列出已打开角色根目录下的所有可管理文件并按规范排序。
func listRoleRootFiles(root *os.Root) ([]RoleFileEntry, error) {
	entries := make([]RoleFileEntry, 0)
	for _, section := range roleFileSections {
		info, err := root.Lstat(section)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("role section %q must be a directory", section)
		}
		secRoot, err := root.OpenRoot(section)
		if err != nil {
			return nil, err
		}
		var sectionEntries []RoleFileEntry
		walkErr := fs.WalkDir(secRoot.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if p == "." {
				return nil
			}
			base := path.Base(p)
			if strings.HasPrefix(base, ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			clean, err := validateRoleSectionPath(section, p)
			if err != nil {
				return nil
			}
			sectionEntries = append(sectionEntries, RoleFileEntry{
				Section: section,
				Path:    clean,
				IsEntry: isRoleEntryFile(section, clean),
			})
			return nil
		})
		closeErr := secRoot.Close()
		if walkErr != nil {
			return nil, walkErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		sort.Slice(sectionEntries, func(i, j int) bool {
			if sectionEntries[i].IsEntry != sectionEntries[j].IsEntry {
				return sectionEntries[i].IsEntry
			}
			return sectionEntries[i].Path < sectionEntries[j].Path
		})
		entries = append(entries, sectionEntries...)
	}
	return entries, nil
}

func readRoleRootFile(root *os.Root, section, relPath string) (string, error) {
	clean, err := validateRoleSectionPath(section, relPath)
	if err != nil {
		return "", err
	}
	return readRegularFileInRoot(root, section+"/"+clean)
}

func saveRoleRootFile(root *os.Root, section, relPath, content string, createOnly bool) error {
	clean, err := validateRoleSectionPath(section, relPath)
	if err != nil {
		return err
	}
	return writeRegularFileInRoot(root, section+"/"+clean, content, createOnly)
}

func renameRoleRootFile(root *os.Root, section, oldPath, newPath string) error {
	oldClean, err := validateRoleSectionPath(section, oldPath)
	if err != nil {
		return err
	}
	newClean, err := validateRoleSectionPath(section, newPath)
	if err != nil {
		return err
	}
	if isProtectedRoleEntry(section, oldClean) {
		return fmt.Errorf("cannot rename role entry file %s/%s", section, oldClean)
	}
	return renameRegularFileInRoot(root, section+"/"+oldClean, section+"/"+newClean)
}

func deleteRoleRootFile(root *os.Root, section, relPath string) error {
	clean, err := validateRoleSectionPath(section, relPath)
	if err != nil {
		return err
	}
	if isProtectedRoleEntry(section, clean) {
		return fmt.Errorf("cannot delete role entry file %s/%s", section, clean)
	}
	return deleteRegularFileInRoot(root, section+"/"+clean)
}

func openRoleDirRoot(roleDir string, create bool) (*os.Root, error) {
	if strings.TrimSpace(roleDir) == "" {
		return nil, fmt.Errorf("role directory cannot be empty")
	}
	info, err := os.Lstat(roleDir)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, err
		}
		if err := os.MkdirAll(roleDir, 0755); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("role path %q must be a directory", roleDir)
	}
	return os.OpenRoot(roleDir)
}

// ListRoleDirFiles 列出指定公共角色目录下的所有可管理文件。
func ListRoleDirFiles(roleDir string) ([]RoleFileEntry, error) {
	root, err := openRoleDirRoot(roleDir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return []RoleFileEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return listRoleRootFiles(root)
}

// ReadRoleDirFile 读取指定公共角色目录下的单个文件。
func ReadRoleDirFile(roleDir, section, relPath string) (string, error) {
	if _, err := validateRoleSectionPath(section, relPath); err != nil {
		return "", err
	}
	root, err := openRoleDirRoot(roleDir, false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return readRoleRootFile(root, section, relPath)
}

// SaveRoleDirFile 保存指定公共角色目录下的单个文件，目录不存在时自动创建。
func SaveRoleDirFile(roleDir, section, relPath, content string, createOnly bool) error {
	if _, err := validateRoleSectionPath(section, relPath); err != nil {
		return err
	}
	if int64(len(content)) > maxManagedFileSize {
		return fmt.Errorf("file %s exceeds maximum size of 4 MiB", relPath)
	}
	root, err := openRoleDirRoot(roleDir, true)
	if err != nil {
		return err
	}
	defer root.Close()
	return saveRoleRootFile(root, section, relPath, content, createOnly)
}

// RenameRoleDirFile 重命名指定公共角色目录下的单个文件。
func RenameRoleDirFile(roleDir, section, oldPath, newPath string) error {
	oldClean, err := validateRoleSectionPath(section, oldPath)
	if err != nil {
		return err
	}
	if _, err := validateRoleSectionPath(section, newPath); err != nil {
		return err
	}
	if isProtectedRoleEntry(section, oldClean) {
		return fmt.Errorf("cannot rename role entry file %s/%s", section, oldClean)
	}
	root, err := openRoleDirRoot(roleDir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return renameRoleRootFile(root, section, oldPath, newPath)
}

// DeleteRoleDirFile 删除指定公共角色目录下的单个文件。
func DeleteRoleDirFile(roleDir, section, relPath string) error {
	clean, err := validateRoleSectionPath(section, relPath)
	if err != nil {
		return err
	}
	if isProtectedRoleEntry(section, clean) {
		return fmt.Errorf("cannot delete role entry file %s/%s", section, clean)
	}
	root, err := openRoleDirRoot(roleDir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return deleteRoleRootFile(root, section, relPath)
}

// openProjectRoleRoot 在项目资产工作区内打开指定角色根目录。
func (a *FleetKite) openProjectRoleRoot(projectID int64, roleName string, create bool) (*os.Root, error) {
	if !config.ValidRoleName(roleName) {
		return nil, fmt.Errorf("invalid role name %q", roleName)
	}
	workspace, err := a.openProjectRoleWorkspace(projectID, create)
	if err != nil {
		return nil, err
	}
	defer workspace.Close()

	roleRel := "roles/" + roleName
	if create {
		if err := verifyParentDirsInRoot(workspace, roleRel+"/sentinel", true); err != nil {
			return nil, err
		}
	} else {
		if err := verifyParentDirsInRoot(workspace, roleRel, false); err != nil {
			return nil, err
		}
	}
	return openRoleSubdir(workspace, filepath.FromSlash(roleRel))
}

// ListProjectRoleFiles 列出项目角色目录下的所有可管理文件。
func (a *FleetKite) ListProjectRoleFiles(projectID int64, roleName string) ([]RoleFileEntry, error) {
	if !config.ValidRoleName(roleName) {
		return nil, fmt.Errorf("invalid role name %q", roleName)
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	roleRoot, err := a.openProjectRoleRoot(projectID, roleName, false)
	if errors.Is(err, fs.ErrNotExist) {
		return []RoleFileEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer roleRoot.Close()
	return listRoleRootFiles(roleRoot)
}

// ReadProjectRoleFile 读取项目角色目录下的单个文件。
func (a *FleetKite) ReadProjectRoleFile(projectID int64, roleName, section, relPath string) (string, error) {
	if !config.ValidRoleName(roleName) {
		return "", fmt.Errorf("invalid role name %q", roleName)
	}
	if _, err := validateRoleSectionPath(section, relPath); err != nil {
		return "", err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	roleRoot, err := a.openProjectRoleRoot(projectID, roleName, false)
	if err != nil {
		return "", err
	}
	defer roleRoot.Close()
	return readRoleRootFile(roleRoot, section, relPath)
}

// SaveProjectRoleFile 保存项目角色目录下的单个文件。
func (a *FleetKite) SaveProjectRoleFile(projectID int64, roleName, section, relPath, content string, createOnly bool) error {
	if !config.ValidRoleName(roleName) {
		return fmt.Errorf("invalid role name %q", roleName)
	}
	if _, err := validateRoleSectionPath(section, relPath); err != nil {
		return err
	}
	if int64(len(content)) > maxManagedFileSize {
		return fmt.Errorf("file %s exceeds maximum size of 4 MiB", relPath)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	roleRoot, err := a.openProjectRoleRoot(projectID, roleName, true)
	if err != nil {
		return err
	}
	defer roleRoot.Close()
	return saveRoleRootFile(roleRoot, section, relPath, content, createOnly)
}

// RenameProjectRoleFile 重命名项目角色目录下的单个文件。
func (a *FleetKite) RenameProjectRoleFile(projectID int64, roleName, section, oldPath, newPath string) error {
	if !config.ValidRoleName(roleName) {
		return fmt.Errorf("invalid role name %q", roleName)
	}
	oldClean, err := validateRoleSectionPath(section, oldPath)
	if err != nil {
		return err
	}
	if _, err := validateRoleSectionPath(section, newPath); err != nil {
		return err
	}
	if isProtectedRoleEntry(section, oldClean) {
		return fmt.Errorf("cannot rename role entry file %s/%s", section, oldClean)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	roleRoot, err := a.openProjectRoleRoot(projectID, roleName, false)
	if err != nil {
		return err
	}
	defer roleRoot.Close()
	return renameRoleRootFile(roleRoot, section, oldPath, newPath)
}

// DeleteProjectRoleFile 删除项目角色目录下的单个文件。
func (a *FleetKite) DeleteProjectRoleFile(projectID int64, roleName, section, relPath string) error {
	if !config.ValidRoleName(roleName) {
		return fmt.Errorf("invalid role name %q", roleName)
	}
	clean, err := validateRoleSectionPath(section, relPath)
	if err != nil {
		return err
	}
	if isProtectedRoleEntry(section, clean) {
		return fmt.Errorf("cannot delete role entry file %s/%s", section, clean)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	roleRoot, err := a.openProjectRoleRoot(projectID, roleName, false)
	if err != nil {
		return err
	}
	defer roleRoot.Close()
	return deleteRoleRootFile(roleRoot, section, relPath)
}
