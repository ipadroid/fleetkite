package config

import (
	"fmt"
	"slices"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

// Validate performs basic validation of the configuration
func (c *Config) Validate() error {
	if len(c.Servers) == 0 {
		return fmt.Errorf("no servers defined")
	}
	if len(c.Plays) == 0 {
		return fmt.Errorf("no plays or tasks defined")
	}

	for i, server := range c.Servers {
		if err := ValidateConnection(server.Connection); err != nil {
			return fmt.Errorf("server %d: %w", i, err)
		}
		if server.IP == "" {
			return fmt.Errorf("server %d: IP is required", i)
		}
	}

	return c.ValidatePlayTasks()
}

// PluginDirectory contains the lock for the current main playbook.
func (c *Config) PluginDirectory() string {
	if c.PluginLockDir != "" {
		return c.PluginLockDir
	}
	return c.BaseDir
}

func (c *Config) NewPluginResolver(execution bool) (*extension.PluginResolver, error) {
	var lock extension.ProjectLock
	if dir := c.PluginDirectory(); dir != "" {
		var err error
		lock, err = extension.ReadLock(dir)
		if err != nil {
			return nil, err
		}
	}
	store := c.PluginStore
	if store == "" {
		store = extension.DefaultStore()
	}
	return store.NewResolver(lock, execution), nil
}

func (c *Config) ResolvePlugins(execution bool) (map[string]extension.Selected, error) {
	resolver, err := c.NewPluginResolver(execution)
	if err != nil {
		return nil, err
	}
	return c.ResolveReferencedPlugins(resolver)
}

// ResolveReferencedPlugins checks task declarations and expanded roles. The
// contents of include_tasks are resolved separately when execution reaches them.
func (c *Config) ResolveReferencedPlugins(resolver *extension.PluginResolver) (map[string]extension.Selected, error) {
	names := make(map[string]struct{})
	var collect func(tasks []Task)
	collect = func(tasks []Task) {
		for _, task := range tasks {
			if extension.ValidID(task.Type) {
				names[task.Type] = struct{}{}
			}
			collect(task.Block)
			collect(task.Rescue)
			collect(task.Always)
			collect(task.Compensate)
		}
	}
	for _, play := range c.Plays {
		collect(play.Tasks)
		collect(play.Handlers)
	}
	ids := make([]string, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	plugins := make(map[string]extension.Selected, len(ids))
	for _, id := range ids {
		selected, err := resolver.Resolve(id)
		if err != nil {
			return nil, err
		}
		plugins[id] = selected
	}
	return plugins, nil
}

// ValidatePlayTasks validates the visible play and task structure without checking
// for resolved hosts. This is also used for inline drafts.
func (c *Config) ValidatePlayTasks() error {
	plugins, err := c.ResolvePlugins(false)
	if err != nil {
		return err
	}
	if len(c.Plays) == 0 {
		return fmt.Errorf("no plays or tasks defined")
	}

	for pIdx := range c.Plays {
		if err := ValidateConnection(c.Plays[pIdx].Connection); err != nil {
			return fmt.Errorf("play %d: %w", pIdx, err)
		}
		if c.Plays[pIdx].Hosts == "" {
			return fmt.Errorf("play %d (%s): hosts pattern is required", pIdx, c.Plays[pIdx].Name)
		}

		if err := validateTasks(c.Plays[pIdx].Tasks, plugins); err != nil {
			return fmt.Errorf("play %d: %w", pIdx, err)
		}
		if err := validateTasks(c.Plays[pIdx].Handlers, plugins); err != nil {
			return fmt.Errorf("play %d handlers: %w", pIdx, err)
		}
	}

	return nil
}
