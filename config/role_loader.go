package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ValidRoleName reports whether a role name is a single, local directory name.
func ValidRoleName(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\\x00")
}

// ResolveRoleDirectory uses the same precedence for execution and export.
func ResolveRoleDirectory(name, baseDir, roleWorkspace string) (string, error) {
	if !ValidRoleName(name) {
		return "", fmt.Errorf("invalid role name %q", name)
	}
	if roleWorkspace != "" {
		private := filepath.Join(roleWorkspace, "roles", name)
		if info, err := os.Lstat(private); err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("project role %q must be a directory", name)
			}
			return private, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	return filepath.Join(baseDir, "roles", name), nil
}

// loadRole loads tasks, handlers, and vars from a role directory.
func (c *Config) loadRole(roleName, configDir, roleWorkspace string) ([]Task, []Task, error) {
	roleDir, err := ResolveRoleDirectory(roleName, configDir, roleWorkspace)
	if err != nil {
		return nil, nil, err
	}
	if _, err := os.Stat(roleDir); err != nil {
		return nil, nil, fmt.Errorf("role %q not found: %w", roleName, err)
	}
	var loadedTasks []Task
	var loadedHandlers []Task

	// Load tasks
	tasksPath := filepath.Join(roleDir, "tasks", "main.yml")
	if _, err := os.Stat(tasksPath); os.IsNotExist(err) {
		tasksPath = filepath.Join(roleDir, "tasks", "main.yaml")
	}
	if _, err := os.Stat(tasksPath); err != nil {
		return nil, nil, fmt.Errorf("role %q tasks file: %w", roleName, err)
	}
	if _, err := os.Stat(tasksPath); err == nil {
		data, err := os.ReadFile(tasksPath)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read role tasks: %w", err)
		}
		var roleTasks []Task
		if err := yaml.Unmarshal(data, &roleTasks); err != nil {
			return nil, nil, fmt.Errorf("failed to parse role tasks YAML: %w", err)
		}
		tasksDir := filepath.Dir(tasksPath)
		// Add role prefix to task names if needed, or just append
		for i := range roleTasks {
			roleTasks[i].SourceDir = roleDir
			roleTasks[i].RoleDir = roleDir
			roleTasks[i].TaskFileDir = tasksDir
			if roleTasks[i].Name == "" {
				roleTasks[i].Name = fmt.Sprintf("[%s] Task %d", roleName, i)
			} else {
				roleTasks[i].Name = fmt.Sprintf("[%s] %s", roleName, roleTasks[i].Name)
			}
		}
		loadedTasks = append(loadedTasks, roleTasks...)
	}

	// Load handlers (优先 main.yml，兼容 main.yaml)
	handlersPath := filepath.Join(roleDir, "handlers", "main.yml")
	if _, err := os.Stat(handlersPath); os.IsNotExist(err) {
		handlersPath = filepath.Join(roleDir, "handlers", "main.yaml")
	}
	if _, err := os.Stat(handlersPath); err == nil {
		data, err := os.ReadFile(handlersPath)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read role handlers: %w", err)
		}
		var roleHandlers []Task
		if err := yaml.Unmarshal(data, &roleHandlers); err != nil {
			return nil, nil, fmt.Errorf("failed to parse role handlers YAML: %w", err)
		}
		handlersDir := filepath.Dir(handlersPath)
		for i := range roleHandlers {
			roleHandlers[i].SourceDir = roleDir
			roleHandlers[i].RoleDir = roleDir
			roleHandlers[i].TaskFileDir = handlersDir
		}
		// NOTE: Handlers keep their original names (no prefix) to match notify references
		loadedHandlers = append(loadedHandlers, roleHandlers...)
	}

	// Load variables (优先 main.yml，兼容 main.yaml)
	varsPath := filepath.Join(roleDir, "vars", "main.yml")
	if _, err := os.Stat(varsPath); os.IsNotExist(err) {
		varsPath = filepath.Join(roleDir, "vars", "main.yaml")
	}
	if _, err := os.Stat(varsPath); err == nil {
		data, err := os.ReadFile(varsPath)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read role vars: %w", err)
		}
		var roleVars map[string]interface{}
		if err := yaml.Unmarshal(data, &roleVars); err != nil {
			return nil, nil, fmt.Errorf("failed to parse role vars YAML: %w", err)
		}
		if c.GlobalVars == nil {
			c.GlobalVars = make(map[string]interface{})
		}
		for k, v := range roleVars {
			c.GlobalVars[k] = v
		}
	}

	return loadedTasks, loadedHandlers, nil
}
