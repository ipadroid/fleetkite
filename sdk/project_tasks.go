package sdk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/sdk/store"
	"gopkg.in/yaml.v3"
)

// ProjectTaskFileEntry 表示项目级任务文件条目
type ProjectTaskFileEntry struct {
	Path       string `json:"path"`       // 相对项目根路径，统一 "/" 分隔，如 "tasks/core.yml"、"fixtures/included.yml"
	Source     string `json:"source"`     // "tasks_dir" | "referenced"
	Exists     bool   `json:"exists"`     // 磁盘上是否已存在
	Referenced bool   `json:"referenced"` // 是否被主剧本或任务文件 include_tasks 静态引用
	Location   string `json:"location"`   // "bundle" | "private" | "workspace" | "none"
}

// validateProjectTaskPath 校验项目任务文件路径安全性与扩展名限制。
func validateProjectTaskPath(raw string) (string, error) {
	clean, segments, err := normalizeSafeLocalPath(raw)
	if err != nil {
		return "", err
	}
	if !hasYAMLFileExt(clean) {
		return "", fmt.Errorf("project task file %q must use .yml or .yaml extension", clean)
	}
	if strings.EqualFold(segments[0], "roles") {
		return "", fmt.Errorf("project task path %q cannot reference roles directory", clean)
	}
	if strings.EqualFold(clean, "playbook.yml") || strings.EqualFold(clean, "playbook.yaml") {
		return "", fmt.Errorf("project task path %q cannot target main playbook", clean)
	}
	return clean, nil
}

// resolveStaticIncludeTaskPath 根据引用者所在目录规约静态 include_tasks 路径。
func resolveStaticIncludeTaskPath(baseDir, rawRef string) (string, bool) {
	ref := strings.TrimSpace(rawRef)
	if ref == "" || strings.Contains(ref, "{{") || strings.Contains(ref, "{%") {
		return "", false
	}
	if strings.ContainsAny(ref, "\\\x00") || path.IsAbs(ref) || filepath.IsAbs(ref) {
		return "", false
	}
	joined := path.Clean(path.Join(baseDir, ref))
	clean, err := validateProjectTaskPath(joined)
	if err != nil {
		return "", false
	}
	return clean, true
}

// collectIncludeTasks 递归提取任务列表（含 block/rescue/always/compensate）中的静态 include_tasks 引用。
func collectIncludeTasks(raw interface{}, baseDir string, out *[]string) {
	tasks, ok := raw.([]interface{})
	if !ok {
		return
	}
	for _, rawTask := range tasks {
		task, ok := rawTask.(map[string]interface{})
		if !ok {
			continue
		}
		typ, _ := task["type"].(string)
		if typ == "include_tasks" {
			if args, ok := task["args"].(map[string]interface{}); ok {
				if fileVal, ok := args["file"].(string); ok {
					if resolved, valid := resolveStaticIncludeTaskPath(baseDir, fileVal); valid {
						*out = append(*out, resolved)
					}
				}
			}
		}
		for _, nestedKey := range []string{"block", "rescue", "always", "compensate"} {
			collectIncludeTasks(task[nestedKey], baseDir, out)
		}
	}
}

// extractIncludesFromPlaybook 解析主剧本配置中的静态 include_tasks 引用。
func extractIncludesFromPlaybook(configText string) []string {
	if strings.TrimSpace(configText) == "" {
		return nil
	}
	var doc interface{}
	if err := yaml.Unmarshal([]byte(configText), &doc); err != nil {
		return nil
	}
	var refs []string
	collectFromPlays := func(rawPlays interface{}) {
		plays, ok := rawPlays.([]interface{})
		if !ok {
			return
		}
		for _, rawPlay := range plays {
			play, ok := rawPlay.(map[string]interface{})
			if !ok {
				continue
			}
			collectIncludeTasks(play["tasks"], ".", &refs)
			collectIncludeTasks(play["handlers"], ".", &refs)
		}
	}
	switch v := doc.(type) {
	case map[string]interface{}:
		collectIncludeTasks(v["tasks"], ".", &refs)
		collectIncludeTasks(v["handlers"], ".", &refs)
		collectFromPlays(v["plays"])
	case []interface{}:
		collectFromPlays(v)
	}
	return refs
}

// extractIncludesFromTaskFile 解析独立任务文件内的静态 include_tasks 引用。
func extractIncludesFromTaskFile(content, baseDir string) []string {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var raw interface{}
	if err := yaml.Unmarshal([]byte(content), &raw); err != nil {
		return nil
	}
	var refs []string
	collectIncludeTasks(raw, baseDir, &refs)
	return refs
}

// openProjectTaskReadRoots 打开项目只读扫描/读取所需的根目录（bundle，或 private + workspace）。
func (a *FleetKite) openProjectTaskReadRoots(project *store.Project) (primary *os.Root, workspace *os.Root, isBundle bool, err error) {
	if project.BundleDirectory != "" {
		root, err := a.openProjectRoleWorkspace(project.ID, false)
		if err != nil {
			return nil, nil, true, err
		}
		return root, nil, true, nil
	}

	dataRoot, err := os.OpenRoot(a.store.DataDir())
	if err != nil {
		return nil, nil, false, err
	}
	privateRel := filepath.Join("project-roles", strconv.FormatInt(project.ID, 10))
	privateRoot, err := openRoleSubdir(dataRoot, privateRel)
	dataRoot.Close()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, false, err
	}
	if errors.Is(err, fs.ErrNotExist) {
		privateRoot = nil
	}

	defaults, err := a.store.GetGlobalConfig()
	if err != nil {
		if privateRoot != nil {
			privateRoot.Close()
		}
		return nil, nil, false, err
	}
	wsDir := strings.TrimSpace(defaults.WorkspaceDir)
	if wsDir == "" {
		wsDir = a.store.DataDir()
	}
	wsRoot, err := os.OpenRoot(wsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		if privateRoot != nil {
			privateRoot.Close()
		}
		return nil, nil, false, err
	}
	if errors.Is(err, fs.ErrNotExist) {
		wsRoot = nil
	}
	return privateRoot, wsRoot, false, nil
}

// scanProjectTasksDir 扫描项目自有目录（bundle 或 private）下 tasks/ 目录中的所有合法任务文件。
func scanProjectTasksDir(primary *os.Root, location string, entries map[string]ProjectTaskFileEntry) error {
	if primary == nil {
		return nil
	}
	info, err := primary.Lstat("tasks")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("tasks must be a directory")
	}
	tasksRoot, err := primary.OpenRoot("tasks")
	if err != nil {
		return err
	}
	defer tasksRoot.Close()

	return fs.WalkDir(tasksRoot.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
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
		clean, err := validateProjectTaskPath("tasks/" + p)
		if err != nil {
			return nil
		}
		entries[clean] = ProjectTaskFileEntry{
			Path:       clean,
			Source:     "tasks_dir",
			Exists:     true,
			Referenced: false,
			Location:   location,
		}
		return nil
	})
}

// resolveTaskFileContent 按优先级定位任务文件位置并读取其文本内容用于静态扫描。
func resolveTaskFileContent(cleanPath string, primary, workspace *os.Root, isBundle bool) (exists bool, location string, content string) {
	if primary != nil {
		if data, err := readRegularFileInRoot(primary, cleanPath); err == nil {
			if isBundle {
				return true, "bundle", data
			}
			return true, "private", data
		} else if !errors.Is(err, fs.ErrNotExist) {
			// 私有/包目录内若存在非常规文件或越限文件，不再回退全局工作区
			return false, "none", ""
		}
	}
	if !isBundle && workspace != nil {
		if data, err := readRegularFileInRoot(workspace, cleanPath); err == nil {
			return true, "workspace", data
		}
	}
	return false, "none", ""
}

// ListProjectTaskFiles 扫描项目 tasks/ 目录及主剧本静态 include_tasks 引用的所有任务文件。
func (a *FleetKite) ListProjectTaskFiles(projectID int64) ([]ProjectTaskFileEntry, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	project, err := a.store.GetProject(projectID)
	if err != nil {
		return nil, err
	}
	primary, workspace, isBundle, err := a.openProjectTaskReadRoots(project)
	if err != nil {
		return nil, err
	}
	if primary != nil {
		defer primary.Close()
	}
	if workspace != nil {
		defer workspace.Close()
	}

	entries := make(map[string]ProjectTaskFileEntry)
	primaryLocation := "private"
	if isBundle {
		primaryLocation = "bundle"
	}
	if err := scanProjectTasksDir(primary, primaryLocation, entries); err != nil {
		return nil, err
	}

	visited := make(map[string]bool)
	queue := extractIncludesFromPlaybook(project.Config)
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]

		exists, loc, content := resolveTaskFileContent(ref, primary, workspace, isBundle)
		if existing, ok := entries[ref]; ok {
			existing.Referenced = true
			entries[ref] = existing
		} else {
			entries[ref] = ProjectTaskFileEntry{
				Path:       ref,
				Source:     "referenced",
				Exists:     exists,
				Referenced: true,
				Location:   loc,
			}
		}

		if visited[ref] {
			continue
		}
		visited[ref] = true
		if exists {
			queue = append(queue, extractIncludesFromTaskFile(content, path.Dir(ref))...)
		}
	}

	result := make([]ProjectTaskFileEntry, 0, len(entries))
	for _, entry := range entries {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool {
		iTasksDir := result[i].Source == "tasks_dir"
		jTasksDir := result[j].Source == "tasks_dir"
		if iTasksDir != jTasksDir {
			return iTasksDir
		}
		return result[i].Path < result[j].Path
	})
	return result, nil
}

// ReadProjectTaskFile 读取项目任务文件；普通项目优先读取私有目录，未命中时回退全局工作区。
func (a *FleetKite) ReadProjectTaskFile(projectID int64, relPath string) (string, error) {
	clean, err := validateProjectTaskPath(relPath)
	if err != nil {
		return "", err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.readProjectTaskFileLocked(projectID, clean)
}

// readProjectTaskFileLocked keeps the existing bundle/private/workspace read priority. Caller holds a.mu.
func (a *FleetKite) readProjectTaskFileLocked(projectID int64, clean string) (string, error) {
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return "", err
	}
	primary, workspace, isBundle, err := a.openProjectTaskReadRoots(project)
	if err != nil {
		return "", err
	}
	if primary != nil {
		defer primary.Close()
	}
	if workspace != nil {
		defer workspace.Close()
	}

	if primary != nil {
		content, err := readRegularFileInRoot(primary, clean)
		if err == nil {
			return content, nil
		}
		if isBundle || !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	if !isBundle && workspace != nil {
		return readRegularFileInRoot(workspace, clean)
	}
	return "", fs.ErrNotExist
}

// SaveProjectTaskFile 原子写入项目任务文件；普通项目严格写入项目私有目录以保证隔离。
func (a *FleetKite) SaveProjectTaskFile(projectID int64, relPath, content string, createOnly bool) error {
	return a.SaveProjectTaskFileWithPluginPins(projectID, relPath, content, createOnly, nil)
}

func (a *FleetKite) saveProjectTaskFileLocked(projectID int64, clean, content string, createOnly bool) error {
	root, err := a.openProjectRoleWorkspace(projectID, true)
	if err != nil {
		return err
	}
	defer root.Close()
	return writeRegularFileInRoot(root, clean, content, createOnly)
}

// SaveProjectTaskFileWithPluginPins 在持有项目插件锁的情况下原子保存独立任务文件及首次使用的插件版本钉选。
// 若已有钉选与提交的摘要冲突，或任务文件写入失败，则拒绝保存并回滚新增钉选。
func (a *FleetKite) SaveProjectTaskFileWithPluginPins(projectID int64, relPath, content string, createOnly bool, choices map[string]string) error {
	clean, err := validateProjectTaskPath(relPath)
	if err != nil {
		return err
	}
	if int64(len(content)) > maxManagedFileSize {
		return fmt.Errorf("file %s exceeds maximum size of 4 MiB", clean)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveProjectTaskFileWithPluginPinsLocked(projectID, clean, content, createOnly, choices)
}

func (a *FleetKite) saveProjectTaskFileWithPluginPinsLocked(projectID int64, clean, content string, createOnly bool, choices map[string]string) error {
	save := func() error {
		return a.saveProjectTaskFileLocked(projectID, clean, content, createOnly)
	}
	if len(choices) == 0 {
		return save()
	}
	return a.saveWithPluginPinsLocked(projectID, choices, save)
}

// SaveProjectTaskFileIfCurrent 仅在当前读取到的任务文件内容与 baseContent 完全一致时保存，
// 并沿用普通/私有、bundle 与工作区回退的既有读取语义。检查、钉选与写入处于同一临界区。
func (a *FleetKite) SaveProjectTaskFileIfCurrent(projectID int64, relPath, content string, choices map[string]string, baseContent string) error {
	clean, err := validateProjectTaskPath(relPath)
	if err != nil {
		return err
	}
	if int64(len(content)) > maxManagedFileSize {
		return fmt.Errorf("file %s exceeds maximum size of 4 MiB", clean)
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	current, err := a.readProjectTaskFileLocked(projectID, clean)
	if err != nil {
		if isProjectEditTargetMissing(err) {
			return ErrProjectEditConflict
		}
		return err
	}
	if current != baseContent {
		return ErrProjectEditConflict
	}
	return a.saveProjectTaskFileWithPluginPinsLocked(projectID, clean, content, false, choices)
}

// RenameProjectTaskFile 重命名项目自有目录（bundle 或 private）内的任务文件。
func (a *FleetKite) RenameProjectTaskFile(projectID int64, oldPath, newPath string) error {
	oldClean, err := validateProjectTaskPath(oldPath)
	if err != nil {
		return err
	}
	newClean, err := validateProjectTaskPath(newPath)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	root, err := a.openProjectRoleWorkspace(projectID, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return renameRegularFileInRoot(root, oldClean, newClean)
}

// DeleteProjectTaskFile 删除项目自有目录（bundle 或 private）内的任务文件。
func (a *FleetKite) DeleteProjectTaskFile(projectID int64, relPath string) error {
	clean, err := validateProjectTaskPath(relPath)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	root, err := a.openProjectRoleWorkspace(projectID, false)
	if err != nil {
		return err
	}
	defer root.Close()
	return deleteRegularFileInRoot(root, clean)
}
