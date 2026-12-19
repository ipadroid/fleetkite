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

// A nil play denotes legacy top-level roles. An unnamed play still needs
// play-specific error context.
func (c *Config) loadRoles(configDir string, play *Play) ([]Task, []Task, error) {
	names := c.Roles
	if play != nil {
		names = play.Roles
	}
	var tasks, handlers []Task
	for _, name := range names {
		rt, rh, err := c.loadRole(name, configDir, c.RoleWorkspace)
		if err != nil {
			if play != nil {
				return nil, nil, fmt.Errorf("failed to load role '%s' for play '%s': %w", name, play.Name, err)
			}
			return nil, nil, fmt.Errorf("failed to load role '%s': %w", name, err)
		}
		tasks = append(tasks, rt...)
		handlers = append(handlers, rh...)
	}
	return tasks, handlers, nil
}

func (c *Config) assembleRoles(configDir string) error {
	tasks, handlers, err := c.loadRoles(configDir, nil)
	if err != nil {
		return err
	}
	c.Tasks = append(tasks, c.Tasks...)
	c.Handlers = append(handlers, c.Handlers...)

	if len(c.Plays) == 0 && len(c.Tasks) > 0 {
		c.Plays = []Play{{Name: "Default Play", Hosts: "all", GatherFacts: c.GatherFacts, Tasks: c.Tasks}}
	}

	for i := range c.Plays {
		play := &c.Plays[i]
		tasks, handlers, err := c.loadRoles(configDir, play)
		if err != nil {
			return err
		}
		play.Tasks = append(tasks, play.Tasks...)
		// Play roles precede global handlers, then the play's own handlers.
		play.Handlers = append(append(handlers, c.Handlers...), play.Handlers...)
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
