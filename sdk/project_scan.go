package sdk

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"gopkg.in/yaml.v3"
)

const (
	maxProjectScanDepth = 32
	maxProjectScanFiles = 256
	maxProjectScanTasks = 4096
)

type scanLoadStatus int

const (
	scanLoadOK scanLoadStatus = iota
	scanLoadMissing
	scanLoadAbsent
	scanLoadReadError
	scanLoadParseError
	scanLoadUnsafe
	scanLoadAborted
)

type scanFileEntry struct {
	status scanLoadStatus
	tasks  []config.Task
}

type scanSelection struct {
	rel    string
	status scanLoadStatus
	tasks  []config.Task
}

type scanRoleRef struct {
	name    string
	project bool
	root    *os.Root
}

func (r scanRoleRef) kind() string {
	if r.project {
		return "project"
	}
	return "workspace"
}

func (r scanRoleRef) fileKey(rel string) string {
	return "role:" + r.kind() + ":" + r.name + ":" + rel
}

type scanRoleContext struct {
	ref scanRoleRef
}

type scanTaskFile struct {
	locationFile string
	baseDir      string
	root         *os.Root
	role         *scanRoleContext
	roleRel      string
}

type projectScanner struct {
	primary, workspace *os.Root
	bytesRead          int
	visit              func(location string, task config.Task)
	issue              func(location, severity, message string)

	visitedTasks int
	loadedFiles  int
	aborted      bool

	active     map[string]bool
	scanned    map[string]bool
	reported   map[string]bool
	files      map[string]*scanFileEntry
	selections map[string]scanSelection
}

func (s *projectScanner) report(location, severity, message string) {
	s.issue(location, severity, message)
}

func (s *projectScanner) reportFileIssue(key, location, severity, message string) {
	reportKey := severity + "|" + message + "|" + key
	if s.reported[reportKey] {
		return
	}
	s.reported[reportKey] = true
	s.issue(location, severity, message)
}

func scanRoleLocation(roleName, rel string) string {
	return "roles/" + roleName + "/" + rel
}

func resolveScanTaskRef(baseDir, raw string) (string, bool) {
	ref := strings.TrimSpace(raw)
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

func scanRoleSubfileCandidates(raw string) ([]string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "{{") || strings.Contains(raw, "{%") {
		return nil, false
	}
	if strings.ContainsAny(raw, "\\\x00") || strings.HasPrefix(raw, "/") {
		return nil, false
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || !filepath.IsLocal(filepath.FromSlash(cleaned)) {
		return nil, false
	}
	if _, _, err := normalizeSafeLocalPath(cleaned); err != nil {
		return nil, false
	}
	ext := strings.ToLower(path.Ext(cleaned))
	if ext == ".yml" || ext == ".yaml" {
		return []string{cleaned}, true
	}
	return []string{cleaned + ".yml", cleaned + ".yaml"}, true
}

func scanRoleIncludeCandidates(roleRel, raw string) ([]string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "{{") || strings.Contains(raw, "{%") {
		return nil, false
	}
	if strings.ContainsAny(raw, "\\\x00") || strings.HasPrefix(raw, "/") {
		return nil, false
	}
	dir := path.Dir(roleRel)
	rawCandidates := []string{
		path.Clean(path.Join(dir, raw)),
		path.Clean(path.Join("tasks", raw)),
		path.Clean(raw),
	}
	var out []string
	seen := make(map[string]bool)
	for _, candidate := range rawCandidates {
		if candidate == "." || candidate == ".." || strings.HasPrefix(candidate, "../") || !filepath.IsLocal(filepath.FromSlash(candidate)) {
			continue
		}
		if _, _, err := normalizeSafeLocalPath(candidate); err != nil {
			continue
		}
		if !seen[candidate] {
			seen[candidate] = true
			out = append(out, candidate)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// Only the outermost reference searches both roots. Nested files resolve
// relative to the file actually loaded, even when the other root has a namesake.
func (s *projectScanner) taskRoot(file scanTaskFile, clean string) *os.Root {
	if file.root != nil {
		return file.root
	}
	if s.primary != nil {
		if _, err := s.primary.Lstat(filepath.FromSlash(clean)); !errors.Is(err, fs.ErrNotExist) {
			return s.primary
		}
	}
	return s.workspace
}

func (s *projectScanner) loadTaskFile(root *os.Root, key, clean, refLoc string) ([]config.Task, scanLoadStatus) {
	if entry, ok := s.files[key]; ok {
		return entry.tasks, entry.status
	}
	if s.aborted {
		return nil, scanLoadAborted
	}
	if s.loadedFiles >= maxProjectScanFiles {
		s.report(refLoc, "error", "Maximum scanned files exceeded.")
		s.aborted = true
		return nil, scanLoadAborted
	}
	if root == nil {
		return nil, scanLoadMissing
	}
	return s.parseFile(root, key, clean, refLoc)
}

func (s *projectScanner) parseFile(root *os.Root, key, clean, refLoc string) ([]config.Task, scanLoadStatus) {
	content, err := readRegularFileInRoot(root, clean)
	if errors.Is(err, fs.ErrNotExist) {
		s.files[key] = &scanFileEntry{status: scanLoadMissing}
		return nil, scanLoadMissing
	}
	if err != nil {
		s.files[key] = &scanFileEntry{status: scanLoadReadError}
		return nil, scanLoadReadError
	}
	s.loadedFiles++
	s.bytesRead += len(content)
	if s.bytesRead > 32<<20 {
		s.report(refLoc, "error", "Maximum scanned bytes exceeded.")
		s.aborted = true
		return nil, scanLoadAborted
	}
	tasks, parseErr := config.ParseTaskList([]byte(content))
	if parseErr != nil {
		s.files[key] = &scanFileEntry{status: scanLoadParseError}
		return nil, scanLoadParseError
	}
	s.files[key] = &scanFileEntry{status: scanLoadOK, tasks: tasks}
	return tasks, scanLoadOK
}

func (s *projectScanner) loadRoleActualFile(ref scanRoleRef, rel, refLoc string) ([]config.Task, scanLoadStatus) {
	section, sub, ok := strings.Cut(rel, "/")
	if !ok || (section != "tasks" && section != "handlers") {
		return nil, scanLoadUnsafe
	}
	if _, err := validateRoleSectionPath(section, sub); err != nil {
		return nil, scanLoadUnsafe
	}
	key := ref.fileKey(rel)
	if entry, ok := s.files[key]; ok {
		return entry.tasks, entry.status
	}
	if s.aborted {
		return nil, scanLoadAborted
	}
	if s.loadedFiles >= maxProjectScanFiles {
		s.report(refLoc, "error", "Maximum scanned files exceeded.")
		s.aborted = true
		return nil, scanLoadAborted
	}
	if ref.root == nil {
		return nil, scanLoadMissing
	}
	return s.parseFile(ref.root, key, scanRoleLocation(ref.name, rel), refLoc)
}

func (s *projectScanner) loadRoleSelection(ref scanRoleRef, section, raw string, required bool, refLoc string) (string, []config.Task, scanLoadStatus) {
	candidates, safe := scanRoleSubfileCandidates(raw)
	if !safe {
		return "", nil, scanLoadUnsafe
	}
	selKey := ref.kind() + "|" + ref.name + "|" + section + "|" + strings.Join(candidates, ",")
	if sel, ok := s.selections[selKey]; ok {
		return sel.rel, sel.tasks, sel.status
	}
	for _, candidate := range candidates {
		rel := section + "/" + candidate
		tasks, status := s.loadRoleActualFile(ref, rel, refLoc)
		if status == scanLoadAborted {
			return "", nil, status
		}
		if status == scanLoadMissing {
			continue
		}
		sel := scanSelection{rel: rel, status: status, tasks: tasks}
		s.selections[selKey] = sel
		return rel, tasks, status
	}
	status := scanLoadMissing
	if !required {
		status = scanLoadAbsent
	}
	s.selections[selKey] = scanSelection{status: status}
	return "", nil, status
}

func (s *projectScanner) resolveRoleRef(name string) scanRoleRef {
	if s.primary != nil {
		if _, err := s.primary.Lstat(filepath.Join("roles", name)); !errors.Is(err, fs.ErrNotExist) {
			return scanRoleRef{name: name, project: true, root: s.primary}
		}
	}
	return scanRoleRef{name: name, root: s.workspace}
}

func (s *projectScanner) walkList(file scanTaskFile, listKey string, tasks []config.Task, depth int) {
	for i := range tasks {
		if s.aborted {
			return
		}
		location := file.locationFile + ":" + listKey + "[" + strconv.Itoa(i) + "]"
		s.walkTask(file, tasks[i], location, depth)
	}
}

func (s *projectScanner) walkTask(file scanTaskFile, task config.Task, location string, depth int) {
	if s.aborted {
		return
	}
	if depth > maxProjectScanDepth {
		s.report(location, "error", "Maximum scan depth exceeded.")
		return
	}
	if s.visitedTasks >= maxProjectScanTasks {
		s.report(location, "error", "Maximum scanned tasks exceeded.")
		s.aborted = true
		return
	}
	s.visitedTasks++
	if file.role != nil {
		task.RoleDir = filepath.Join(file.role.ref.root.Name(), "roles", file.role.ref.name)
		task.SourceDir = task.RoleDir
		task.TaskFileDir = filepath.Join(task.RoleDir, filepath.FromSlash(path.Dir(file.roleRel)))
	} else if file.root != nil {
		task.SourceDir = filepath.Join(file.root.Name(), filepath.FromSlash(file.baseDir))
	}
	s.visit(location, task)
	if s.aborted {
		return
	}

	switch task.Type {
	case "include_tasks":
		s.handleIncludeTasks(file, task, location, depth)
	case "include_role":
		s.handleIncludeRole(task, location, depth)
	}
	if s.aborted {
		return
	}

	for _, nested := range []struct {
		key   string
		tasks []config.Task
	}{
		{"block", task.Block},
		{"rescue", task.Rescue},
		{"always", task.Always},
		{"compensate", task.Compensate},
	} {
		if s.aborted {
			return
		}
		for i := range nested.tasks {
			if s.aborted {
				return
			}
			childLocation := location + "." + nested.key + "[" + strconv.Itoa(i) + "]"
			s.walkTask(file, nested.tasks[i], childLocation, depth+1)
		}
	}
}

func (s *projectScanner) walkLoadedFile(key string, file scanTaskFile, listKey string, tasks []config.Task, refLoc string, depth int, cycleMessage string) {
	if s.aborted {
		return
	}
	if depth > maxProjectScanDepth {
		s.report(refLoc, "error", "Maximum scan depth exceeded.")
		return
	}
	if s.active[key] {
		s.report(refLoc, "error", cycleMessage)
		return
	}
	if s.scanned[key] {
		return
	}
	s.active[key] = true
	s.walkList(file, listKey, tasks, depth)
	delete(s.active, key)
	s.scanned[key] = true
}

func (s *projectScanner) handleIncludeTasks(file scanTaskFile, task config.Task, location string, depth int) {
	rawVal, ok := task.Args["file"]
	if !ok || rawVal == nil {
		s.report(location, "error", "include_tasks requires a file argument.")
		return
	}
	raw, ok := rawVal.(string)
	if !ok || strings.TrimSpace(raw) == "" {
		s.report(location, "error", "include_tasks requires a file argument.")
		return
	}
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "{{") || strings.Contains(raw, "{%") {
		s.report(location, "deferred", "include_tasks file is dynamic.")
		return
	}
	childDepth := depth + 1
	if childDepth > maxProjectScanDepth {
		s.report(location, "error", "Maximum scan depth exceeded.")
		return
	}
	if file.role != nil {
		s.includeRoleTaskFile(file, raw, location, childDepth)
		return
	}
	clean, ok := resolveScanTaskRef(file.baseDir, raw)
	if !ok {
		s.report(location, "deferred", "include_tasks file cannot be resolved safely.")
		return
	}
	root := s.taskRoot(file, clean)
	key := "task:" + clean
	if root == s.primary {
		key = "primary:" + key
	}
	if s.active[key] {
		s.report(location, "error", "Include cycle detected.")
		return
	}
	if s.scanned[key] {
		return
	}
	tasks, status := s.loadTaskFile(root, key, clean, location)
	if s.aborted {
		return
	}
	switch status {
	case scanLoadMissing:
		s.reportFileIssue("missing|"+key, location, "error", "Included task file is missing.")
	case scanLoadReadError:
		s.reportFileIssue("read|"+key, location, "error", "Included task file could not be read.")
	case scanLoadParseError:
		s.reportFileIssue("parse|"+key, clean, "error", "Included task file could not be parsed.")
	case scanLoadOK:
		childFile := scanTaskFile{locationFile: clean, baseDir: path.Dir(clean), root: root}
		s.walkLoadedFile(key, childFile, "tasks", tasks, location, childDepth, "Include cycle detected.")
	}
}

func (s *projectScanner) includeRoleTaskFile(file scanTaskFile, raw, location string, childDepth int) {
	ref := file.role.ref
	candidates, ok := scanRoleIncludeCandidates(file.roleRel, raw)
	if !ok {
		s.report(location, "deferred", "Role include file cannot be resolved safely.")
		return
	}
	for _, rel := range candidates {
		section, sub, hasSection := strings.Cut(rel, "/")
		if !hasSection || (section != "tasks" && section != "handlers") {
			s.report(location, "deferred", "Role include file cannot be resolved safely.")
			return
		}
		if _, err := validateRoleSectionPath(section, sub); err != nil {
			s.report(location, "deferred", "Role include file cannot be resolved safely.")
			return
		}
		tasks, status := s.loadRoleActualFile(ref, rel, location)
		if s.aborted {
			return
		}
		switch status {
		case scanLoadMissing:
			continue
		case scanLoadParseError:
			s.reportFileIssue("parse|"+ref.fileKey(rel), scanRoleLocation(ref.name, rel), "error", "Included task file could not be parsed.")
			return
		case scanLoadReadError:
			s.reportFileIssue("read|"+ref.fileKey(rel), location, "error", "Included task file could not be read.")
			return
		case scanLoadUnsafe:
			s.report(location, "deferred", "Role include file cannot be resolved safely.")
			return
		case scanLoadOK:
			key := ref.fileKey(rel)
			if s.active[key] {
				s.report(location, "error", "Include cycle detected.")
				return
			}
			childFile := scanTaskFile{locationFile: scanRoleLocation(ref.name, rel), role: file.role, roleRel: rel}
			s.walkLoadedFile(key, childFile, "tasks", tasks, location, childDepth, "Include cycle detected.")
			return
		}
	}
	missingKey := "missing-role-include|" + ref.kind() + "|" + ref.name + "|" + strings.Join(candidates, ",")
	s.reportFileIssue(missingKey, location, "error", "Role include file is missing.")
}

func (s *projectScanner) handleIncludeRole(task config.Task, location string, depth int) {
	rawNameVal, ok := task.Args["name"]
	if !ok || rawNameVal == nil {
		s.report(location, "error", "include_role requires a name argument.")
		return
	}
	rawName, ok := rawNameVal.(string)
	if !ok || strings.TrimSpace(rawName) == "" {
		s.report(location, "error", "include_role requires a name argument.")
		return
	}
	if strings.Contains(rawName, "{{") || strings.Contains(rawName, "{%") {
		s.report(location, "deferred", "include_role name is dynamic.")
		return
	}
	name := strings.TrimSpace(rawName)
	if !config.ValidRoleName(name) {
		s.report(location, "error", "include_role name is invalid.")
		return
	}

	tasksSkip := false
	tasksRaw := "main"
	if raw, exists := task.Args["tasks_from"]; exists && raw != nil {
		value, ok := raw.(string)
		if !ok {
			s.report(location, "error", "include_role tasks_from must be a string.")
			return
		}
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			s.report(location, "error", "include_role tasks_from cannot be empty.")
			return
		}
		if strings.Contains(trimmed, "{{") || strings.Contains(trimmed, "{%") {
			s.report(location, "deferred", "include_role tasks_from is dynamic.")
			tasksSkip = true
		} else {
			tasksRaw = trimmed
		}
	}

	handlersSkip := false
	handlersRaw := "main"
	handlersRequired := false
	if raw, exists := task.Args["handlers_from"]; exists && raw != nil {
		handlersRequired = true
		value, ok := raw.(string)
		if !ok {
			s.report(location, "error", "include_role handlers_from must be a string.")
			return
		}
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			s.report(location, "error", "include_role handlers_from cannot be empty.")
			return
		}
		if strings.Contains(trimmed, "{{") || strings.Contains(trimmed, "{%") {
			s.report(location, "deferred", "include_role handlers_from is dynamic.")
			handlersSkip = true
		} else {
			handlersRaw = trimmed
		}
	}

	if tasksSkip && handlersSkip {
		return
	}
	s.scanRoleFiles(name, tasksRaw, tasksSkip, handlersRaw, handlersSkip, handlersRequired, location, depth)
}

func (s *projectScanner) handleRoleReference(name, location string, depth int) {
	if s.aborted {
		return
	}
	if strings.Contains(name, "{{") || strings.Contains(name, "{%") {
		s.report(location, "deferred", "Role reference is dynamic.")
		return
	}
	if !config.ValidRoleName(name) {
		s.report(location, "error", "Role reference is invalid.")
		return
	}
	s.scanRoleFiles(name, "main", false, "main", false, false, location, depth)
}

func (s *projectScanner) scanRoleFiles(name, tasksRaw string, tasksSkip bool, handlersRaw string, handlersSkip bool, handlersRequired bool, refLoc string, depth int) {
	childDepth := depth + 1
	if childDepth > maxProjectScanDepth {
		s.report(refLoc, "error", "Maximum scan depth exceeded.")
		return
	}
	ref := s.resolveRoleRef(name)
	tasksDiscovered := tasksSkip
	if !tasksSkip {
		rel, tasks, status := s.loadRoleSelection(ref, "tasks", tasksRaw, true, refLoc)
		if s.aborted {
			return
		}
		switch status {
		case scanLoadUnsafe:
			s.report(refLoc, "deferred", "Role file path cannot be resolved safely.")
		case scanLoadMissing:
			s.reportFileIssue("missing-role|"+ref.kind()+"|"+ref.name, refLoc, "error", "Role tasks file is missing.")
			return
		case scanLoadReadError:
			s.reportFileIssue("read-role|"+ref.kind()+"|"+ref.name+":tasks", refLoc, "error", "Role file could not be read.")
			return
		case scanLoadParseError:
			s.reportFileIssue("parse|"+ref.fileKey(rel), scanRoleLocation(name, rel), "error", "Role tasks could not be parsed.")
			return
		case scanLoadOK:
			tasksDiscovered = true
			roleCtx := &scanRoleContext{ref: ref}
			file := scanTaskFile{locationFile: scanRoleLocation(name, rel), role: roleCtx, roleRel: rel}
			s.walkLoadedFile(ref.fileKey(rel), file, "tasks", tasks, refLoc, childDepth, "Role cycle detected.")
		}
	}
	if s.aborted || handlersSkip || !tasksDiscovered {
		return
	}
	rel, tasks, status := s.loadRoleSelection(ref, "handlers", handlersRaw, handlersRequired, refLoc)
	if s.aborted {
		return
	}
	switch status {
	case scanLoadUnsafe:
		s.report(refLoc, "deferred", "Role file path cannot be resolved safely.")
	case scanLoadMissing:
		s.reportFileIssue("missing-role-handlers|"+ref.kind()+"|"+ref.name, refLoc, "error", "Role handlers file is missing.")
	case scanLoadReadError:
		s.reportFileIssue("read-role|"+ref.kind()+"|"+ref.name+":handlers", refLoc, "error", "Role file could not be read.")
	case scanLoadParseError:
		s.reportFileIssue("parse|"+ref.fileKey(rel), scanRoleLocation(name, rel), "error", "Role handlers could not be parsed.")
	case scanLoadOK:
		roleCtx := &scanRoleContext{ref: ref}
		file := scanTaskFile{locationFile: scanRoleLocation(name, rel), role: roleCtx, roleRel: rel}
		s.walkLoadedFile(ref.fileKey(rel), file, "handlers", tasks, refLoc, childDepth, "Role cycle detected.")
	}
}

// scanProjectTasks 离线扫描项目主剧本及可达的静态任务/角色引用。
// 调用方不得持有 a.mu；扫描过程只读，不执行插件、脚本或网络访问。
func (a *FleetKite) scanProjectTasks(projectID int64, source string, visit func(location string, task config.Task), issue func(location, severity, message string)) {
	if visit == nil {
		visit = func(string, config.Task) {}
	}
	if issue == nil {
		issue = func(string, string, string) {}
	}
	if int64(len(source)) > maxManagedFileSize {
		issue("playbook.yml", "error", "Playbook exceeds the scan size limit.")
		return
	}
	project, err := a.store.GetProject(projectID)
	if err != nil {
		issue("playbook.yml", "error", "Project could not be loaded.")
		return
	}
	primary, workspace, _, err := a.openProjectTaskReadRoots(project)
	if err != nil {
		issue("playbook.yml", "error", "Project settings could not be loaded.")
		return
	}
	if primary != nil {
		defer primary.Close()
	}
	if workspace != nil {
		defer workspace.Close()
	}
	var rawDoc any
	_ = yaml.Unmarshal([]byte(source), &rawDoc)
	cfg, err := config.ParseInlineDocument(source)
	if err != nil {
		issue("playbook.yml", "error", "Playbook could not be parsed.")
		return
	}
	s := &projectScanner{
		primary: primary, workspace: workspace,
		visit:      visit,
		issue:      issue,
		active:     make(map[string]bool),
		scanned:    make(map[string]bool),
		reported:   make(map[string]bool),
		files:      make(map[string]*scanFileEntry),
		selections: make(map[string]scanSelection),
	}
	mainFile := scanTaskFile{locationFile: "playbook.yml", baseDir: "."}

	for i, name := range cfg.Roles {
		if s.aborted {
			break
		}
		s.handleRoleReference(name, "playbook.yml:roles["+strconv.Itoa(i)+"]", 0)
	}
	if !s.aborted {
		s.walkList(mainFile, "tasks", cfg.Tasks, 0)
	}
	if !s.aborted {
		s.walkList(mainFile, "handlers", cfg.Handlers, 0)
	}

	explicitPlays := false
	switch doc := rawDoc.(type) {
	case []any:
		explicitPlays = true
	case map[string]any:
		if rawPlays, ok := doc["plays"]; ok {
			if plays, ok := rawPlays.([]any); ok && len(plays) > 0 {
				explicitPlays = true
			}
		}
	}
	if !explicitPlays {
		return
	}
	for pi := range cfg.Plays {
		if s.aborted {
			return
		}
		play := &cfg.Plays[pi]
		playPrefix := "plays[" + strconv.Itoa(pi) + "]"
		for ri, name := range play.Roles {
			if s.aborted {
				return
			}
			s.handleRoleReference(name, "playbook.yml:"+playPrefix+".roles["+strconv.Itoa(ri)+"]", 0)
		}
		if s.aborted {
			return
		}
		s.walkList(mainFile, playPrefix+".tasks", play.Tasks, 0)
		if s.aborted {
			return
		}
		s.walkList(mainFile, playPrefix+".handlers", play.Handlers, 0)
	}
}
