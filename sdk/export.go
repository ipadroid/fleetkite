package sdk

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/util"
	"gopkg.in/yaml.v3"
)

type ProjectExportOptions struct {
	IncludePasswords         bool
	IncludeExternalTransfers bool
}

// WriteProjectBundle writes a self-contained CLI bundle from the saved project.
func (a *FleetKite) WriteProjectBundle(w io.Writer, projectID int64, includePasswords bool) error {
	return a.WriteProjectBundleWithOptions(w, projectID, ProjectExportOptions{IncludePasswords: includePasswords})
}

func (a *FleetKite) WriteProjectBundleWithOptions(w io.Writer, projectID int64, opts ProjectExportOptions) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return err
	}
	defaults, err := a.store.GetGlobalConfig()
	if err != nil {
		return err
	}
	runner := a.Runner()
	document, err := runner.projectConfigRoot(project, defaults)
	if err != nil {
		return err
	}
	base, err := runner.projectWorkspace(project, defaults)
	if err != nil {
		return err
	}
	roleWorkspace := a.privateRoleWorkspace(project)
	cfg, usesAssets, err := runner.loadProjectConfig(document, base, roleWorkspace)
	if err != nil {
		return err
	}
	if err := validateExecutionConfig(cfg); err != nil {
		return err
	}
	if usesAssets {
		// Desktop asset group variables are already merged into each server.
		// The runner already supplies the SSH user to task variables.
		for i := range cfg.Servers {
			server := &cfg.Servers[i]
			server.Vars = cfg.TargetVars(*server)
			if user, ok := server.Vars["user"].(string); ok && user == cfg.GetEffectiveServer(*server).User {
				delete(server.Vars, "user")
			}
		}
		serverYAML, err := yaml.Marshal(cfg.Servers)
		if err != nil {
			return err
		}
		var servers []interface{}
		if err := yaml.Unmarshal(serverYAML, &servers); err != nil {
			return err
		}
		document["servers"] = servers
		delete(document, "inventory")
	}
	prepareBundleCredentials(document, opts.IncludePasswords)
	root, err := os.OpenRoot(cfg.BaseDir)
	if err != nil {
		return fmt.Errorf("open workspace: %w", err)
	}
	defer root.Close()
	var roleRoot *os.Root
	if roleWorkspace != "" {
		roleRoot, err = os.OpenRoot(roleWorkspace)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("open project role workspace: %w", err)
		}
		if roleRoot != nil {
			defer roleRoot.Close()
		}
	}
	files := &bundleFiles{
		root: root, roleRoot: roleRoot, includeExternalTransfers: opts.IncludeExternalTransfers,
		entries: make(map[string]bundleEntry), parsed: make(map[taskFile]bool),
		taskOutputs: make(map[string][32]byte), plannedRoles: make(map[string]bool),
	}
	if err := files.addDependencies(cfg, document); err != nil {
		return err
	}
	projectRoles := roleRoot
	if project.BundleDirectory != "" {
		projectRoles = root
	}
	if projectRoles != nil {
		roles, err := scanProjectRoles(projectRoles)
		if err != nil {
			return err
		}
		for name := range roles {
			if err := files.planDirectory(projectRoles, filepath.Join("roles", name), false); err != nil {
				return fmt.Errorf("project role %q: %w", name, err)
			}
		}
	}
	if roleRoot != nil {
		if err := files.planDirectory(roleRoot, "tasks", false); err != nil {
			return fmt.Errorf("project tasks: %w", err)
		}
	}
	mainYAML, err := yaml.Marshal(document)
	if err != nil {
		return err
	}
	lock, err := extension.ReadLock(cfg.PluginDirectory())
	if err != nil {
		return err
	}
	archive := zip.NewWriter(w)
	if len(lock.Plugins) > 0 {
		entry, err := archive.Create(extension.LockName)
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(entry)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(lock); err != nil {
			return err
		}
	}
	if err := files.writeFiles(archive); err != nil {
		return err
	}
	guide := fmt.Sprintf("FleetKite CLI project\n\nExtract the archive into a private directory and run from there.\n\nfleetkite validate --config playbook.yml\nfleetkite run --config playbook.yml --timeout %ds\n\nSet SSH credentials and trusted host keys on the CLI machine. Local private key paths, known_hosts paths and desktop log paths are omitted. The Vault password stays outside the archive. Review variables, role files and task arguments before sharing.\n", defaults.TimeoutSeconds)
	if len(lock.Plugins) > 0 {
		guide += "Install the matching offline plugin packages listed in plugins.lock.json and approve their digests locally before execution.\n"
	}
	for _, entry := range []struct{ name, contents string }{{"playbook.yml", string(mainYAML)}, {"README.txt", guide}} {
		file, err := archive.Create(entry.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(file, entry.contents); err != nil {
			return err
		}
	}
	return archive.Close()
}

func prepareBundleCredentials(document map[string]interface{}, includePasswords bool) {
	global, _ := document["global"].(map[string]interface{})
	for _, key := range []string{"log_file", "known_hosts_path", "default_key_path"} {
		delete(global, key)
	}
	strip := func(values map[string]interface{}) {
		delete(values, "key_path")
		delete(values, "default_key_path")
		delete(values, "key_passphrase")
		delete(values, "default_key_passphrase")
		if !includePasswords {
			for _, key := range []string{"password", "root_password", "default_password", "default_root_password", "become_password"} {
				delete(values, key)
			}
		}
	}
	stripRoute := func(values map[string]any) {
		strip(values)
		jumps, _ := values["proxy_jump"].([]any)
		for _, jump := range jumps {
			settings, _ := jump.(map[string]any)
			strip(settings)
			delete(settings, "known_hosts_path")
		}
	}
	stripRoute(global)
	servers, _ := document["servers"].([]interface{})
	for _, server := range servers {
		values, _ := server.(map[string]interface{})
		stripRoute(values)
		vars, _ := values["vars"].(map[string]interface{})
		strip(vars)
	}
	inventory, _ := document["inventory"].(map[string]interface{})
	for _, raw := range inventory {
		group, _ := raw.(map[string]interface{})
		vars, _ := group["vars"].(map[string]interface{})
		strip(vars)
		switch hosts := group["hosts"].(type) {
		case map[string]interface{}:
			for _, host := range hosts {
				values, _ := host.(map[string]interface{})
				strip(values)
			}
		case []interface{}:
			for _, host := range hosts {
				inline, _ := host.(map[string]interface{})
				for _, hostVars := range inline {
					values, _ := hostVars.(map[string]interface{})
					strip(values)
				}
			}
		}
	}
}

type bundleEntry struct {
	source    *os.Root // nil for an explicitly included external file
	external  string
	rewritten []byte
	directory bool
}

type taskFile struct {
	name        string
	base        string
	roleDir     string
	taskFileDir string
	dependency  *os.Root
}

type bundleFiles struct {
	root                     *os.Root
	roleRoot                 *os.Root
	includeExternalTransfers bool
	entries                  map[string]bundleEntry
	parsed                   map[taskFile]bool
	taskOutputs              map[string][32]byte
	plannedRoles             map[string]bool
}

func (b *bundleFiles) addDependencies(cfg *config.Config, document map[string]interface{}) error {
	roles := slices.Clone(cfg.Roles)
	for _, play := range cfg.Plays {
		roles = append(roles, play.Roles...)
	}
	seen := make(map[string]bool)
	for _, name := range roles {
		if seen[name] {
			continue
		}
		seen[name] = true
		if err := b.planRole(name, "", "", "", true); err != nil {
			return fmt.Errorf("role %q: %w", name, err)
		}
	}
	for _, dir := range []string{"group_vars", "host_vars"} {
		if err := b.planDirectory(b.root, dir, true); err != nil {
			return err
		}
	}
	plays, _ := document["plays"].([]interface{})
	if len(plays) == 0 {
		if _, err := b.collectTasks(b.root, ".", document["tasks"]); err != nil {
			return err
		}
	}
	if _, err := b.collectTasks(b.root, ".", document["handlers"]); err != nil {
		return err
	}
	for _, raw := range plays {
		play, _ := raw.(map[string]interface{})
		for _, key := range []string{"tasks", "handlers"} {
			if _, err := b.collectTasks(b.root, ".", play[key]); err != nil {
				return err
			}
		}
	}
	return nil
}

// planRole 将指定角色目录及静态入口任务/handlers/vars 纳入导出打包集合
func (b *bundleFiles) planRole(name, tasksFrom, handlersFrom, varsFrom string, includeDefaultMain bool) error {
	source := b.root
	if b.roleRoot != nil {
		dir, err := config.ResolveRoleDirectory(name, b.root.Name(), b.roleRoot.Name())
		if err != nil {
			return err
		}
		if dir == filepath.Join(b.roleRoot.Name(), "roles", name) {
			source = b.roleRoot
		}
	}
	role := filepath.Join("roles", name)
	if includeDefaultMain {
		tasks := filepath.Join(role, "tasks", "main.yml")
		if _, err := source.Stat(tasks); os.IsNotExist(err) {
			tasks = filepath.Join(role, "tasks", "main.yaml")
		}
		if err := b.planTaskFileWithRole(tasks, role, role, filepath.Dir(tasks), source, source); err != nil {
			return err
		}
	} else if tasksFrom != "" && !strings.Contains(tasksFrom, "{{") {
		tasksPath, err := resolveBundleRoleSubfile(source, role, "tasks", tasksFrom, true)
		if err != nil {
			return err
		}
		if err := b.planTaskFileWithRole(tasksPath, role, role, filepath.Dir(tasksPath), source, source); err != nil {
			return err
		}
	}

	if handlersFrom != "" && !strings.Contains(handlersFrom, "{{") {
		handlersPath, err := resolveBundleRoleSubfile(source, role, "handlers", handlersFrom, true)
		if err != nil {
			return err
		}
		if err := b.planTaskFileWithRole(handlersPath, role, role, filepath.Dir(handlersPath), source, source); err != nil {
			return err
		}
	} else if handlersFrom == "" {
		handlers := filepath.Join(role, "handlers", "main.yml")
		if _, err := source.Stat(handlers); os.IsNotExist(err) {
			handlers = filepath.Join(role, "handlers", "main.yaml")
		}
		if _, err := source.Stat(handlers); err == nil {
			if err := b.planTaskFileWithRole(handlers, role, role, filepath.Dir(handlers), source, source); err != nil {
				return err
			}
		}
	}

	if varsFrom != "" && !strings.Contains(varsFrom, "{{") {
		varsPath, err := resolveBundleRoleSubfile(source, role, "vars", varsFrom, true)
		if err != nil {
			return err
		}
		if err := b.planFile(varsPath, source, ""); err != nil {
			return err
		}
	}

	if !b.plannedRoles[name] {
		b.plannedRoles[name] = true
		for _, dir := range []string{"tasks", "handlers", "vars", "defaults", "templates", "files", "meta"} {
			if err := b.planDirectory(source, filepath.Join(role, dir), false); err != nil {
				return err
			}
		}
	}
	return nil
}

func resolveBundleRoleSubfile(source *os.Root, role, subdir, rawName string, required bool) (string, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		if required {
			return "", fmt.Errorf("%s_from cannot be empty", subdir)
		}
		name = "main"
	}
	if strings.ContainsRune(name, '\x00') || filepath.IsAbs(name) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") {
		return "", fmt.Errorf("invalid relative role %s path %q", subdir, rawName)
	}
	cleaned := filepath.Clean(filepath.FromSlash(name))
	if !filepath.IsLocal(cleaned) || cleaned == "." {
		return "", fmt.Errorf("invalid relative role %s path %q", subdir, rawName)
	}
	ext := strings.ToLower(filepath.Ext(cleaned))
	var candidates []string
	if ext == ".yml" || ext == ".yaml" {
		candidates = []string{filepath.Join(role, subdir, cleaned)}
	} else {
		candidates = []string{filepath.Join(role, subdir, cleaned+".yml"), filepath.Join(role, subdir, cleaned+".yaml")}
	}
	for _, candidate := range candidates {
		if info, err := source.Stat(candidate); err == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("bundle requires a regular file at %s", candidate)
			}
			return candidate, nil
		}
	}
	if !required {
		return "", nil
	}
	return candidates[0], nil
}

func (b *bundleFiles) planDirectory(source *os.Root, path string, yamlOnly bool) error {
	return fs.WalkDir(source.FS(), filepath.ToSlash(path), func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			if name == filepath.ToSlash(path) && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if item.IsDir() {
			if yamlOnly && name != filepath.ToSlash(path) {
				return fs.SkipDir
			}
			return nil
		}
		if yamlOnly && filepath.Ext(name) != ".yml" && filepath.Ext(name) != ".yaml" {
			return nil
		}
		if !item.Type().IsRegular() {
			return fmt.Errorf("bundle requires a regular file at %s", name)
		}
		return b.planFile(filepath.FromSlash(name), source, "")
	})
}

func (b *bundleFiles) planTaskFile(name, base string, source, dependency *os.Root) error {
	return b.planTaskFileWithRole(name, base, "", "", source, dependency)
}

func (b *bundleFiles) planTaskFileWithRole(name, base, roleDir, taskFileDir string, source, dependency *os.Root) error {
	if err := b.planFile(name, source, ""); err != nil {
		return err
	}
	key := taskFile{name: name, base: base, roleDir: roleDir, taskFileDir: taskFileDir, dependency: dependency}
	if b.parsed[key] {
		return nil
	}
	b.parsed[key] = true
	data, err := source.ReadFile(name)
	if err != nil {
		return err
	}
	var tasks []interface{}
	if err := yaml.Unmarshal(data, &tasks); err != nil {
		return fmt.Errorf("read tasks in %s: %w", name, err)
	}
	changed, err := b.collectTasksWithRole(dependency, base, roleDir, taskFileDir, tasks)
	if err != nil {
		return err
	}
	if changed {
		data, err = yaml.Marshal(tasks)
		if err != nil {
			return err
		}
		b.entries[name] = bundleEntry{source: source, rewritten: data}
	}
	output := sha256.Sum256(data)
	if previous, ok := b.taskOutputs[name]; ok && previous != output {
		return fmt.Errorf("task file %s resolves to different paths from different locations", name)
	}
	b.taskOutputs[name] = output
	return nil
}

// collectTasks operates on the original YAML so rewritten paths are retained
// without discarding fields the runner does not use.
func (b *bundleFiles) collectTasks(source *os.Root, base string, raw interface{}) (bool, error) {
	return b.collectTasksWithRole(source, base, "", "", raw)
}

func (b *bundleFiles) collectTasksWithRole(source *os.Root, base, roleDir, taskFileDir string, raw interface{}) (bool, error) {
	tasks, _ := raw.([]interface{})
	changed := false
	for _, rawTask := range tasks {
		task, _ := rawTask.(map[string]interface{})
		args, _ := task["args"].(map[string]interface{})
		name, _ := task["name"].(string)
		typ, _ := task["type"].(string)
		if typ == "include_role" {
			roleName, _ := args["name"].(string)
			if roleName != "" && !strings.Contains(roleName, "{{") {
				if !config.ValidRoleName(roleName) {
					return false, fmt.Errorf("task %q: invalid role name %q", name, roleName)
				}
				tasksFrom, _ := args["tasks_from"].(string)
				handlersFrom, _ := args["handlers_from"].(string)
				varsFrom, _ := args["vars_from"].(string)
				_, hasTasksFrom := args["tasks_from"]
				includeDefaultMain := !hasTasksFrom || tasksFrom == ""
				if err := b.planRole(roleName, tasksFrom, handlersFrom, varsFrom, includeDefaultMain); err != nil {
					return false, fmt.Errorf("task %q: %w", name, err)
				}
			}
		}
		var key string
		switch typ {
		case "include_tasks", "include_vars":
			key = "file"
		case "template", "unarchive":
			if remote, _ := config.GetBoolArg(args, "remote_src", false); typ == "template" || !remote {
				key = "src"
			}
		case "transfer_file":
			if args["direction"] != "download" {
				key = "local_path"
			}
		}
		if key != "" {
			path, _ := args[key].(string)
			var entry string
			var err error
			recursive, _ := config.GetBoolArg(args, "recursive", false)
			if typ == "transfer_file" && recursive {
				excludes, parseErr := config.GetStringSliceArg(args, "exclude")
				if parseErr != nil {
					return false, parseErr
				}
				entry, err = b.planRecursiveUpload(source, base, path, excludes)
			} else if (typ == "include_tasks" || typ == "include_vars") && !filepath.IsAbs(path) {
				entry, err = b.planIncludeDependency(source, base, roleDir, taskFileDir, path, key, typ == "include_vars")
			} else {
				entry, err = b.planDependency(source, base, path, key)
			}
			if err != nil {
				return false, fmt.Errorf("task %q: %w", name, err)
			}
			if typ == "include_tasks" {
				entrySource := b.entries[entry].source
				nextBase := filepath.Dir(entry)
				if roleDir != "" {
					nextBase = roleDir
				}
				if err := b.planTaskFileWithRole(entry, nextBase, roleDir, filepath.Dir(entry), entrySource, entrySource); err != nil {
					return false, fmt.Errorf("task %q includes %s: %w", name, entry, err)
				}
			}
			if filepath.IsAbs(path) || typ == "transfer_file" && recursive {
				portable, err := filepath.Rel(base, entry)
				if err != nil {
					return false, err
				}
				args[key] = filepath.ToSlash(portable)
				changed = true
			}
		}
		for _, section := range []string{"block", "rescue", "always", "compensate"} {
			nestedChanged, err := b.collectTasksWithRole(source, base, roleDir, taskFileDir, task[section])
			if err != nil {
				return false, err
			}
			changed = changed || nestedChanged
		}
	}
	return changed, nil
}

// planIncludeDependency 依照运行期相同优先级解析角色内或项目私有目录下的相对 include_tasks/include_vars 路径
func (b *bundleFiles) planIncludeDependency(source *os.Root, base, roleDir, taskFileDir, path, key string, isVars bool) (string, error) {
	if path == "" || strings.Contains(path, "{{") || strings.Contains(path, "{%") {
		return "", fmt.Errorf("%s must be a fixed file path for CLI export", key)
	}
	type candidate struct {
		root *os.Root
		path string
	}
	var candidates []candidate
	if roleDir != "" {
		if isVars {
			candidates = append(candidates, candidate{source, filepath.Join(roleDir, "vars", path)})
			if taskFileDir != "" {
				candidates = append(candidates, candidate{source, filepath.Join(taskFileDir, path)})
			}
			candidates = append(candidates, candidate{source, filepath.Join(roleDir, path)})
		} else {
			if taskFileDir != "" {
				candidates = append(candidates, candidate{source, filepath.Join(taskFileDir, path)})
			}
			candidates = append(candidates, candidate{source, filepath.Join(roleDir, "tasks", path)})
			candidates = append(candidates, candidate{source, filepath.Join(roleDir, path)})
		}
	} else if base != "." && base != "" {
		candidates = append(candidates, candidate{source, filepath.Join(base, path)})
	} else {
		if b.roleRoot != nil {
			candidates = append(candidates, candidate{b.roleRoot, path})
		}
		candidates = append(candidates, candidate{source, filepath.Join(base, path)})
	}
	for _, cand := range candidates {
		if info, err := cand.root.Stat(cand.path); err == nil && info.Mode().IsRegular() {
			return cand.path, b.planFile(cand.path, cand.root, "")
		}
	}
	first := candidates[0]
	return first.path, b.planFile(first.path, first.root, "")
}

func (b *bundleFiles) planRecursiveUpload(source *os.Root, base, name string, excludes []string) (string, error) {
	if name == "" || strings.Contains(name, "{{") {
		return "", fmt.Errorf("recursive upload requires a fixed workspace directory for CLI export")
	}
	local, err := util.ResolveLocalPath(name, filepath.Join(source.Name(), base))
	if err != nil {
		return "", err
	}
	root, err := filepath.Rel(source.Name(), local)
	if err != nil || !filepath.IsLocal(root) || root == "." {
		return "", fmt.Errorf("recursive upload must name a subdirectory of its workspace for CLI export")
	}
	for current := root; current != "."; current = filepath.Dir(current) {
		info, err := source.Lstat(current)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("recursive upload requires directory components without symlinks")
		}
	}

	err = fs.WalkDir(source.FS(), filepath.ToSlash(root), func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name = filepath.FromSlash(name)
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		if relative != "." && executor.ExcludedTransferPath(filepath.ToSlash(relative), excludes) {
			if item.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !item.IsDir() {
			if !item.Type().IsRegular() {
				return fmt.Errorf("recursive upload contains a link or nonregular file")
			}
			return b.planFile(name, source, "")
		}
		if previous, ok := b.entries[name]; ok && (!previous.directory || previous.source != source) {
			return fmt.Errorf("conflicting archive directory %s", name)
		}
		b.entries[name] = bundleEntry{source: source, directory: true}
		return nil
	})
	return root, err
}

func (b *bundleFiles) planDependency(source *os.Root, base, path, key string) (string, error) {
	if path == "" || strings.Contains(path, "{{") || strings.Contains(path, "{%") {
		return "", fmt.Errorf("%s must be a fixed file path for CLI export", key)
	}
	if !filepath.IsAbs(path) {
		entry := filepath.Join(base, path)
		return entry, b.planFile(entry, source, "")
	}
	clean := filepath.Clean(path)
	realPath, pathErr := filepath.EvalSymlinks(clean)
	for _, candidate := range []*os.Root{source, b.root} {
		if entry, err := filepath.Rel(candidate.Name(), clean); err == nil && filepath.IsLocal(entry) {
			return entry, b.planFile(entry, candidate, "")
		}
		// An absolute path may use a different spelling of the same workspace.
		if realWorkspace, err := filepath.EvalSymlinks(candidate.Name()); err == nil && pathErr == nil {
			if entry, err := filepath.Rel(realWorkspace, realPath); err == nil && filepath.IsLocal(entry) {
				return entry, b.planFile(entry, candidate, "")
			}
		}
	}
	if key != "local_path" {
		return "", fmt.Errorf("%s points outside the workspace: %s", key, clean)
	}
	if !b.includeExternalTransfers {
		return "", fmt.Errorf("upload file is outside the workspace: %s. Enable external upload files in the export dialog", clean)
	}
	// Use a separate archive path so equal basenames from different locations coexist.
	hash := sha256.Sum256([]byte(clean))
	archivePath := filepath.Join("external-files", fmt.Sprintf("%x", hash[:8]), filepath.Base(clean))
	return archivePath, b.planFile(archivePath, nil, clean)
}

func (b *bundleFiles) planFile(name string, source *os.Root, external string) error {
	if !filepath.IsLocal(name) || name == "." || name == "playbook.yml" || name == "README.txt" || name == extension.LockName {
		return fmt.Errorf("invalid bundle dependency path: %s", name)
	}
	if entry, ok := b.entries[name]; ok {
		if entry.directory || entry.source != source || entry.external != external {
			return fmt.Errorf("conflicting files for archive path %s", name)
		}
		return nil
	}
	var info os.FileInfo
	var err error
	if external == "" {
		info, err = source.Stat(name)
	} else {
		info, err = os.Stat(external)
	}
	if os.IsNotExist(err) {
		if external != "" {
			name = external
		}
		return fmt.Errorf("local dependency file does not exist: %s", name)
	}
	if err != nil {
		return fmt.Errorf("read local dependency %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("bundle requires a regular file at %s", name)
	}
	b.entries[name] = bundleEntry{source: source, external: external}
	return nil
}

func (b *bundleFiles) writeFiles(archive *zip.Writer) error {
	names := make([]string, 0, len(b.entries))
	for name := range b.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry := b.entries[name]
		if entry.directory {
			if _, err := archive.Create(filepath.ToSlash(name) + "/"); err != nil {
				return err
			}
			continue
		}
		out, err := archive.Create(filepath.ToSlash(name))
		if err != nil {
			return err
		}
		if entry.rewritten != nil {
			if _, err := out.Write(entry.rewritten); err != nil {
				return err
			}
			continue
		}
		var input *os.File
		if entry.external == "" {
			input, err = entry.source.Open(name)
		} else {
			input, err = os.Open(entry.external)
		}
		if err != nil {
			return err
		}
		info, statErr := input.Stat()
		if statErr == nil && !info.Mode().IsRegular() {
			statErr = fmt.Errorf("bundle requires a regular file at %s", name)
		}
		if statErr == nil {
			_, statErr = io.Copy(out, input)
		}
		input.Close()
		if statErr != nil {
			return statErr
		}
	}
	return nil
}
