package sdk

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/config"
)

// ListProjectExecutionTags discovers tags in saved tasks and their static dependencies.
func (a *FleetKite) ListProjectExecutionTags(projectID int64) ([]string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return nil, err
	}
	cfg, err := config.ParseInlineDocument(project.Config)
	if err != nil {
		return nil, err
	}
	primary, workspace, _, err := a.openProjectTaskReadRoots(project)
	if err != nil {
		return nil, err
	}
	if primary != nil {
		defer primary.Close()
	}
	if workspace != nil {
		defer workspace.Close()
	}

	scan := projectTagScan{
		primary: primary, workspace: workspace,
		tags: map[string]struct{}{"always": {}, "untagged": {}},
		seen: make(map[tagTaskFile]struct{}),
	}
	for _, name := range cfg.Roles {
		scan.role(name, "", "")
	}
	scan.tasks(cfg.Tasks, tagTaskFile{})
	scan.tasks(cfg.Handlers, tagTaskFile{})
	for _, play := range cfg.Plays {
		for _, name := range play.Roles {
			scan.role(name, "", "")
		}
		scan.tasks(play.Tasks, tagTaskFile{})
		scan.tasks(play.Handlers, tagTaskFile{})
	}
	return slices.Sorted(maps.Keys(scan.tags)), nil
}

type tagTaskFile struct {
	root *os.Root
	path string
	role string
}

type projectTagScan struct {
	primary, workspace *os.Root
	tags               map[string]struct{}
	seen               map[tagTaskFile]struct{}
}

func (s *projectTagScan) tasks(tasks []config.Task, source tagTaskFile) {
	for _, task := range tasks {
		for _, tag := range task.Tags {
			if tag != "" && tag == strings.TrimSpace(tag) && !strings.Contains(tag, ",") {
				s.tags[tag] = struct{}{}
			}
		}
		switch task.Type {
		case "include_tasks":
			path, _ := task.Args["file"].(string)
			s.include(source, path)
		case "include_role":
			name, _ := task.Args["name"].(string)
			name = strings.TrimSpace(name)
			tasksFrom, _ := task.Args["tasks_from"].(string)
			handlersFrom, _ := task.Args["handlers_from"].(string)
			if staticTagPath(name) {
				s.role(name, tasksFrom, handlersFrom)
			}
		}
		for _, nested := range [][]config.Task{task.Block, task.Rescue, task.Always, task.Compensate} {
			s.tasks(nested, source)
		}
	}
}

func staticTagPath(path string) bool {
	return path != "" && !strings.ContainsAny(path, "\\\x00") && !filepath.IsAbs(path) &&
		!strings.Contains(path, "{{") && !strings.Contains(path, "{%")
}

func (s *projectTagScan) include(source tagTaskFile, path string) {
	if !staticTagPath(path) {
		return
	}
	if source.role != "" {
		for _, dir := range []string{filepath.Dir(source.path), filepath.Join(source.role, "tasks"), source.role} {
			candidate := filepath.Join(dir, path)
			if !strings.HasPrefix(candidate, source.role+string(filepath.Separator)) {
				continue
			}
			if s.file(tagTaskFile{root: source.root, path: candidate, role: source.role}) {
				return
			}
		}
		return
	}
	rel, ok := resolveStaticIncludeTaskPath(filepath.ToSlash(filepath.Dir(source.path)), path)
	if !ok {
		return
	}
	if source.root != nil && filepath.Dir(source.path) != "." {
		s.file(tagTaskFile{root: source.root, path: rel})
		return
	}
	if !s.file(tagTaskFile{root: s.primary, path: rel}) {
		s.file(tagTaskFile{root: s.workspace, path: rel})
	}
}

func (s *projectTagScan) role(name, tasksFrom, handlersFrom string) {
	if !config.ValidRoleName(name) {
		return
	}
	roleDir := filepath.Join("roles", name)
	root := s.primary
	if root != nil {
		if _, err := root.Lstat(roleDir); errors.Is(err, fs.ErrNotExist) {
			root = s.workspace
		}
	} else {
		root = s.workspace
	}
	if root == nil {
		return
	}
	for _, entry := range []struct{ section, from string }{{"tasks", tasksFrom}, {"handlers", handlersFrom}} {
		if entry.from != "" && !staticTagPath(entry.from) {
			continue
		}
		file, err := resolveBundleRoleSubfile(root, roleDir, entry.section, entry.from, false)
		if err == nil && file != "" {
			s.file(tagTaskFile{root: root, path: file, role: roleDir})
		}
	}
}

// file reports whether a candidate shadows later candidates, even if its YAML cannot be parsed.
func (s *projectTagScan) file(source tagTaskFile) bool {
	if source.root == nil {
		return false
	}
	if _, visited := s.seen[source]; visited {
		return true
	}
	content, err := readRegularFileInRoot(source.root, source.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	s.seen[source] = struct{}{}
	if err == nil {
		if tasks, err := config.ParseTaskList([]byte(content)); err == nil {
			s.tasks(tasks, source)
		}
	}
	return true
}
