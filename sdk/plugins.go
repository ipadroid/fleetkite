package sdk

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

type ProjectPluginCatalogue struct {
	Plugins   []workflow.PluginInfo `json:"plugins"`
	Missing   []string              `json:"missing"`
	Available []workflow.PluginInfo `json:"available,omitempty"`
}

func (a *FleetKite) ProjectPlugins(id int64) (ProjectPluginCatalogue, error) {
	project, err := a.store.GetProject(id)
	if err != nil {
		return ProjectPluginCatalogue{}, err
	}
	dir := a.pluginProjectDirectory(project)
	lock, err := extension.ReadLock(dir)
	if err != nil {
		return ProjectPluginCatalogue{}, err
	}
	result := a.pluginsForLock(lock)
	bundles, err := extension.Store(a.store.DataDir()).Installed()
	if err != nil {
		return result, err
	}
	for _, bundle := range bundles {
		if _, pinned := lock.Plugins[bundle.Manifest.ID]; !pinned {
			result.Available = append(result.Available, workflow.ExternalPluginInfo(bundle))
		}
	}
	return result, nil
}

func (a *FleetKite) pluginsInDirectory(dir string) (ProjectPluginCatalogue, error) {
	lock, err := extension.ReadLock(dir)
	if err != nil {
		return ProjectPluginCatalogue{}, err
	}
	return a.pluginsForLock(lock), nil
}

func (a *FleetKite) pluginsForLock(lock extension.ProjectLock) ProjectPluginCatalogue {
	list := ProjectPluginCatalogue{Plugins: []workflow.PluginInfo{}, Missing: []string{}}
	store := extension.Store(a.store.DataDir())
	for id, pin := range lock.Plugins {
		bundle, err := store.Select(id, pin.Version, pin.Digest)
		if err != nil {
			list.Missing = append(list.Missing, fmt.Sprintf("%s@%s (%s): %v", id, pin.Version, pin.Digest, err))
			continue
		}
		list.Plugins = append(list.Plugins, workflow.ExternalPluginInfo(bundle))
	}
	slices.Sort(list.Missing)
	slices.SortFunc(list.Plugins, func(a, b workflow.PluginInfo) int { return strings.Compare(a.Name, b.Name) })
	return list
}
