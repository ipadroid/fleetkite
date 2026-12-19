package executor

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"gopkg.in/yaml.v3"
)

const maxDynamicIncludeDepth = 64

type includeChainKey struct{}

// Each value is an immutable frame local to the active include call.
type includeFrame struct {
	path   string
	parent *includeFrame
}

func enterDynamicInclude(ctx context.Context, taskName, path string) (context.Context, error) {
	absolute := path
	var err error
	if !filepath.IsAbs(absolute) {
		absolute, err = filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("task '%s': failed to resolve include path '%s': %w", taskName, path, err)
		}
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, fmt.Errorf("task '%s': failed to resolve include path '%s': %w", taskName, path, err)
	}

	parent, _ := ctx.Value(includeChainKey{}).(*includeFrame)
	depth := 0
	for frame := parent; frame != nil; frame = frame.parent {
		if frame.path == canonical {
			return nil, fmt.Errorf("task '%s': dynamic include cycle at '%s'", taskName, canonical)
		}
		depth++
	}
	if depth >= maxDynamicIncludeDepth {
		return nil, fmt.Errorf("task '%s': dynamic include depth limit (%d) exceeded at '%s'", taskName, maxDynamicIncludeDepth, canonical)
	}
	return context.WithValue(ctx, includeChainKey{}, &includeFrame{path: canonical, parent: parent}), nil
}

// executeIncludeVars loads variables from a YAML file and merges them into the VariableStore
func (tr *TaskRunner) executeIncludeVars(task config.Task, vs *plugin.VariableStore) error {
	// Get the file path from args
	filePath, ok := task.Args["file"].(string)
	if !ok || filePath == "" {
		return fmt.Errorf("task '%s': include_vars requires 'file' argument", task.Name)
	}

	// Resolve template variables in the file path
	resolvedPath := plugin.RenderString(filePath, vs.VariablesFor(filePath))
	resolvedPath = tr.resolveIncludePath(task, resolvedPath, true)

	tr.logger.Debugf("  Task '%s': loading variables from %s", task.Name, resolvedPath)

	// Read the file
	data, err := os.ReadFile(resolvedPath)
	if err != nil {
		return fmt.Errorf("task '%s': failed to read file '%s': %w", task.Name, resolvedPath, err)
	}

	// Parse YAML
	var vars map[string]interface{}
	if err := yaml.Unmarshal(data, &vars); err != nil {
		return fmt.Errorf("task '%s': failed to parse YAML from '%s': %w", task.Name, resolvedPath, err)
	}

	if vars == nil {
		vars = make(map[string]interface{})
	}

	// Merge into VariableStore
	vs.MergeVars(vars)

	tr.logger.Debugf("  Task '%s': loaded %d variables from %s", task.Name, len(vars), resolvedPath)

	return nil
}

// executeIncludeTasks dynamically loads and executes tasks from an external YAML file
func (tr *TaskRunner) executeIncludeTasksContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool, loopIndex int) error {
	// Get the file path from args
	filePath, ok := task.Args["file"].(string)
	if !ok || filePath == "" {
		return fmt.Errorf("task '%s': include_tasks requires 'file' argument", task.Name)
	}

	// Resolve template variables in the file path
	resolvedPath := plugin.RenderString(filePath, vs.VariablesFor(filePath))
	resolvedPath = tr.resolveIncludePath(task, resolvedPath, false)
	ctx, err := enterDynamicInclude(ctx, task.Name, resolvedPath)
	if err != nil {
		return err
	}

	tr.logger.Debugf("  Task '%s': including tasks from %s", task.Name, resolvedPath)

	// Read the file
	data, err := os.ReadFile(resolvedPath)
	if err != nil {
		return fmt.Errorf("task '%s': failed to read file '%s': %w", task.Name, resolvedPath, err)
	}

	tasks, err := config.ParseIncludedTasks(data)
	if err != nil {
		return fmt.Errorf("task '%s': invalid included tasks in '%s': %w", task.Name, resolvedPath, err)
	}

	prefix := task.ExecutionID
	if loopIndex >= 0 {
		prefix = fmt.Sprintf("%s/loop/%d", prefix, loopIndex)
	}
	identified := identifyTasks(tasks, fmt.Sprintf("%s/include/%x", prefix, sha256.Sum256([]byte(resolvedPath))))
	for _, includedTask := range identified {
		includedTask, selected := tr.selectedChild(ctx, includedTask, task.Tags)
		if !selected {
			continue
		}
		inheritTaskDefaults(&includedTask, task)
		if task.RoleDir != "" {
			includedTask.RoleDir = task.RoleDir
			includedTask.SourceDir = task.RoleDir
			includedTask.TaskFileDir = filepath.Dir(resolvedPath)
		} else {
			includedTask.SourceDir = filepath.Dir(resolvedPath)
			includedTask.TaskFileDir = filepath.Dir(resolvedPath)
		}
		tr.logger.Debugf("  Task '%s': executing included task '%s'", task.Name, includedTask.Name)
		if err := tr.executeTaskWithProgress(ctx, sshClient, server, includedTask, vs, notifiedHandlers); err != nil {
			return fmt.Errorf("task '%s': included task '%s' failed: %w", task.Name, includedTask.Name, err)
		}
	}

	tr.logger.Debugf("  Task '%s': completed %d included tasks", task.Name, len(tasks))

	return nil
}

type runtimeHandlersKey struct{}

// runtimeHandlers 保存当前主机本轮 Play 的运行期 handlers，支持 include_role 动态注册并按名去重保持顺序
type runtimeHandlers struct {
	list []config.Task
}

func (r *runtimeHandlers) add(tasks []config.Task) {
	if r == nil {
		return
	}
	for _, h := range tasks {
		if h.Name != "" {
			idx := slices.IndexFunc(r.list, func(existing config.Task) bool {
				return existing.Name == h.Name
			})
			if idx >= 0 {
				r.list[idx] = h
				continue
			}
		}
		r.list = append(r.list, h)
	}
}

// resolveIncludePath 按 Ansible 角色目录顺序或项目私有/共享目录优先级解析相对路径
func (tr *TaskRunner) resolveIncludePath(task config.Task, resolvedPath string, isVars bool) string {
	if filepath.IsAbs(resolvedPath) {
		return resolvedPath
	}
	var candidates []string
	if task.RoleDir != "" {
		if isVars {
			candidates = append(candidates, filepath.Join(task.RoleDir, "vars", resolvedPath))
			if task.TaskFileDir != "" {
				candidates = append(candidates, filepath.Join(task.TaskFileDir, resolvedPath))
			}
			candidates = append(candidates, filepath.Join(task.RoleDir, resolvedPath))
		} else {
			if task.TaskFileDir != "" {
				candidates = append(candidates, filepath.Join(task.TaskFileDir, resolvedPath))
			}
			candidates = append(candidates, filepath.Join(task.RoleDir, "tasks", resolvedPath))
			candidates = append(candidates, filepath.Join(task.RoleDir, resolvedPath))
		}
	} else {
		if task.SourceDir != "" && task.SourceDir != tr.config.BaseDir {
			candidates = append(candidates, filepath.Join(task.SourceDir, resolvedPath))
		} else {
			if tr.config.RoleWorkspace != "" {
				candidates = append(candidates, filepath.Join(tr.config.RoleWorkspace, resolvedPath))
			}
			candidates = append(candidates, filepath.Join(tr.config.BaseDir, resolvedPath))
		}
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return candidates[0]
}

// inheritTaskDefaults 将父任务或块级控制字段继承到未显式覆盖的子任务
func inheritTaskDefaults(child *config.Task, parent config.Task) {
	if child.SourceDir == "" {
		child.SourceDir = parent.SourceDir
	}
	if child.RoleDir == "" {
		child.RoleDir = parent.RoleDir
	}
	if child.TaskFileDir == "" {
		child.TaskFileDir = parent.TaskFileDir
	}
	child.InheritIgnoreErrors(parent)
	if child.Timeout == "" {
		child.Timeout = parent.Timeout
	}
	if child.Become == nil && parent.Become != nil {
		b := *parent.Become
		child.Become = &b
	}
	if child.BecomeMethod == "" {
		child.BecomeMethod = parent.BecomeMethod
	}
	if child.BecomeUser == "" {
		child.BecomeUser = parent.BecomeUser
	}
	if child.BecomePassword == "" {
		child.BecomePassword = parent.BecomePassword
	}
	if child.Connection == "" {
		child.Connection = parent.Connection
	}
	if child.DelegateTo == "" {
		child.DelegateTo = parent.DelegateTo
	}
}

func resolveRoleSubfile(roleDir, subdir, rawName string, required bool) (string, error) {
	baseSubdir := filepath.Join(roleDir, subdir)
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
	var relCandidates []string
	if ext == ".yml" || ext == ".yaml" {
		relCandidates = []string{cleaned}
	} else {
		relCandidates = []string{cleaned + ".yml", cleaned + ".yaml"}
	}
	root, err := os.OpenRoot(baseSubdir)
	if err != nil {
		if !required && os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("role %s directory %q: %w", subdir, baseSubdir, err)
	}
	defer root.Close()
	for _, rel := range relCandidates {
		info, err := root.Stat(rel)
		if err == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("role %s path %q must be a regular file", subdir, rel)
			}
			return filepath.Join(baseSubdir, rel), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
	if !required {
		return "", nil
	}
	return "", fmt.Errorf("role %s file not found: %s", subdir, filepath.Join(baseSubdir, relCandidates[0]))
}

// A named optional subfile is required once it is explicitly requested.
func resolveRoleOptionFile(task config.Task, roleDir, subdir string, vars map[string]any, required bool) (string, error) {
	key := subdir + "_from"
	name := ""
	if raw := task.Args[key]; raw != nil {
		value, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("include_role %s must be a string", key)
		}
		name = strings.TrimSpace(plugin.RenderString(value, vars))
		if name == "" {
			return "", fmt.Errorf("include_role %s cannot be empty", key)
		}
		required = true
	} else if required {
		name = "main"
	}
	return resolveRoleSubfile(roleDir, subdir, name, required)
}

// executeIncludeRoleContext 运行期动态加载并执行角色的任务、变量与 handlers
func (tr *TaskRunner) executeIncludeRoleContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool, loopIdx int) error {
	vars, _ := vs.ActionVariables(referencesHostVars(task.Args), false)
	rawName, ok := task.Args["name"].(string)
	if !ok || strings.TrimSpace(rawName) == "" {
		return fmt.Errorf("task '%s': include_role requires 'name' argument", task.Name)
	}
	roleName := strings.TrimSpace(plugin.RenderString(rawName, vars))
	if !config.ValidRoleName(roleName) {
		return fmt.Errorf("task '%s': invalid role name %q", task.Name, roleName)
	}
	roleDir, err := config.ResolveRoleDirectory(roleName, tr.config.BaseDir, tr.config.RoleWorkspace)
	if err != nil {
		return fmt.Errorf("task '%s': %w", task.Name, err)
	}
	info, err := os.Stat(roleDir)
	if err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("not a directory")
		}
		return fmt.Errorf("task '%s': role %q not found: %w", task.Name, roleName, err)
	}

	tasksPath, err := resolveRoleOptionFile(task, roleDir, "tasks", vars, true)
	if err != nil {
		return fmt.Errorf("task '%s': %w", task.Name, err)
	}
	ctx, err = enterDynamicInclude(ctx, task.Name, tasksPath)
	if err != nil {
		return err
	}

	varsPath, err := resolveRoleOptionFile(task, roleDir, "vars", vars, false)
	if err != nil {
		return fmt.Errorf("task '%s': %w", task.Name, err)
	}
	var roleVars map[string]any
	if varsPath != "" {
		data, err := os.ReadFile(varsPath)
		if err != nil {
			return fmt.Errorf("task '%s': failed to read role vars '%s': %w", task.Name, varsPath, err)
		}
		if err := yaml.Unmarshal(data, &roleVars); err != nil {
			return fmt.Errorf("task '%s': failed to parse role vars '%s': %w", task.Name, varsPath, err)
		}
	}

	handlersPath, err := resolveRoleOptionFile(task, roleDir, "handlers", vars, false)
	if err != nil {
		return fmt.Errorf("task '%s': %w", task.Name, err)
	}
	var roleHandlers []config.Task
	if handlersPath != "" {
		data, err := os.ReadFile(handlersPath)
		if err != nil {
			return fmt.Errorf("task '%s': failed to read role handlers '%s': %w", task.Name, handlersPath, err)
		}
		roleHandlers, err = config.ParseIncludedTasks(data)
		if err != nil {
			return fmt.Errorf("task '%s': failed to parse role handlers '%s': %w", task.Name, handlersPath, err)
		}
		handlersPrefix := fmt.Sprintf("%s/role/%x/handlers", task.ExecutionID, sha256.Sum256([]byte(handlersPath)))
		if loopIdx >= 0 {
			handlersPrefix = fmt.Sprintf("%s/loop/%d/role/%x/handlers", task.ExecutionID, loopIdx, sha256.Sum256([]byte(handlersPath)))
		}
		roleHandlers = identifyTasks(roleHandlers, handlersPrefix)
		handlersDir := filepath.Dir(handlersPath)
		for i := range roleHandlers {
			roleHandlers[i].SourceDir = roleDir
			roleHandlers[i].RoleDir = roleDir
			roleHandlers[i].TaskFileDir = handlersDir
		}
	}

	// 读取并执行角色任务列表
	data, err := os.ReadFile(tasksPath)
	if err != nil {
		return fmt.Errorf("task '%s': failed to read role tasks '%s': %w", task.Name, tasksPath, err)
	}
	roleTasks, err := config.ParseIncludedTasks(data)
	if err != nil {
		return fmt.Errorf("task '%s': failed to parse role tasks '%s': %w", task.Name, tasksPath, err)
	}

	// Publish only after all three files have been read and validated.
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(roleVars) > 0 {
		vs.MergeVars(roleVars)
	}
	if reg, ok := ctx.Value(runtimeHandlersKey{}).(*runtimeHandlers); ok {
		reg.add(roleHandlers)
	}

	idPrefix := fmt.Sprintf("%s/role/%x", task.ExecutionID, sha256.Sum256([]byte(tasksPath)))
	if loopIdx >= 0 {
		idPrefix = fmt.Sprintf("%s/loop/%d/role/%x", task.ExecutionID, loopIdx, sha256.Sum256([]byte(tasksPath)))
	}
	identified := identifyTasks(roleTasks, idPrefix)
	tasksDir := filepath.Dir(tasksPath)
	for i, roleTask := range identified {
		if roleTask.Name == "" {
			roleTask.Name = fmt.Sprintf("[%s] Task %d", roleName, i)
		} else {
			roleTask.Name = fmt.Sprintf("[%s] %s", roleName, roleTask.Name)
		}
		roleTask.SourceDir = roleDir
		roleTask.RoleDir = roleDir
		roleTask.TaskFileDir = tasksDir
		inheritTaskDefaults(&roleTask, task)

		roleTask, selected := tr.selectedChild(ctx, roleTask, task.Tags)
		if !selected {
			continue
		}
		if err := tr.executeTaskWithProgress(ctx, sshClient, server, roleTask, vs, notifiedHandlers); err != nil {
			return fmt.Errorf("task '%s': role %q task '%s' failed: %w", task.Name, roleName, roleTask.Name, err)
		}
	}
	return nil
}
