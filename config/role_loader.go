package config

import (
	"fmt"
	"maps"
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

// loadRoles 按顺序加载一组角色并汇总任务与 handler，通过 formatErr 保留不同调用点的错误上下文。
func (c *Config) loadRoles(roleNames []string, configDir, roleWorkspace string, formatErr func(roleName string, err error) error) ([]Task, []Task, error) {
	var tasks []Task
	var handlers []Task
	for _, roleName := range roleNames {
		roleTasks, roleHandlers, err := c.loadRole(roleName, configDir, roleWorkspace)
		if err != nil {
			return nil, nil, formatErr(roleName, err)
		}
		tasks = append(tasks, roleTasks...)
		handlers = append(handlers, roleHandlers...)
	}
	return tasks, handlers, nil
}

// assembleRoles 将顶层角色与各 Play 的角色按既有顺序合并到配置中，并在缺少 Play 时补齐默认 Play。
func (c *Config) assembleRoles(configDir, roleWorkspace string) error {
	allRoleTasks, allRoleHandlers, err := c.loadRoles(c.Roles, configDir, roleWorkspace, func(roleName string, err error) error {
		return fmt.Errorf("failed to load role '%s': %w", roleName, err)
	})
	if err != nil {
		return err
	}
	c.Tasks = append(allRoleTasks, c.Tasks...)
	c.Handlers = append(allRoleHandlers, c.Handlers...)

	if len(c.Plays) == 0 && len(c.Tasks) > 0 {
		c.Plays = []Play{
			{
				Name:        "Default Play",
				Hosts:       "all",
				GatherFacts: c.GatherFacts,
				Tasks:       c.Tasks,
			},
		}
	}

	for i := range c.Plays {
		playName := c.Plays[i].Name
		playRoleTasks, playRoleHandlers, err := c.loadRoles(c.Plays[i].Roles, configDir, roleWorkspace, func(roleName string, err error) error {
			return fmt.Errorf("failed to load role '%s' for play '%s': %w", roleName, playName, err)
		})
		if err != nil {
			return err
		}
		c.Plays[i].Tasks = append(playRoleTasks, c.Plays[i].Tasks...)
		c.Plays[i].Handlers = append(append(playRoleHandlers, c.Handlers...), c.Plays[i].Handlers...)
	}

	return nil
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
	tasks, err := loadRoleList(roleDir, "tasks", true)
	if err != nil {
		return nil, nil, err
	}
	for i := range tasks {
		if tasks[i].Name == "" {
			tasks[i].Name = fmt.Sprintf("[%s] Task %d", roleName, i)
		} else {
			tasks[i].Name = fmt.Sprintf("[%s] %s", roleName, tasks[i].Name)
		}
	}
	// Handler names must continue to match notify references.
	handlers, err := loadRoleList(roleDir, "handlers", false)
	if err != nil {
		return nil, nil, err
	}
	data, err := readRoleMain(roleDir, "vars", false)
	if err != nil {
		return nil, nil, err
	}
	if data != nil {
		var roleVars map[string]any
		if err := yaml.Unmarshal(data, &roleVars); err != nil {
			return nil, nil, fmt.Errorf("failed to parse role vars YAML: %w", err)
		}
		if c.GlobalVars == nil {
			c.GlobalVars = make(map[string]any)
		}
		maps.Copy(c.GlobalVars, roleVars)
	}
	return tasks, handlers, nil
}

func loadRoleList(roleDir, kind string, required bool) ([]Task, error) {
	data, err := readRoleMain(roleDir, kind, required)
	if err != nil || data == nil {
		return nil, err
	}
	tasks, err := ParseTaskList(data)
	if err != nil {
		return nil, fmt.Errorf("failed to parse role %s YAML: %w", kind, err)
	}
	dir := filepath.Join(roleDir, kind)
	for i := range tasks {
		tasks[i].SourceDir = roleDir
		tasks[i].RoleDir = roleDir
		tasks[i].TaskFileDir = dir
	}
	return tasks, nil
}

// Only a missing file permits fallback. Other errors must not silently
// disable an optional handler or variable file.
func readRoleMain(roleDir, kind string, required bool) ([]byte, error) {
	dir := filepath.Join(roleDir, kind)
	data, err := os.ReadFile(filepath.Join(dir, "main.yml"))
	if os.IsNotExist(err) {
		data, err = os.ReadFile(filepath.Join(dir, "main.yaml"))
	}
	if !required && os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read role %s: %w", kind, err)
	}
	return data, nil
}
