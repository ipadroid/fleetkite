package config

import (
	"slices"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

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
