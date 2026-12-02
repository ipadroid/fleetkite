package sdk

import (
	"fmt"
	"maps"
	"slices"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
)

// TargetPreview describes how the selected play resolves against the current inventory.
type TargetPreview struct {
	Source    string   `json:"source"`
	Pattern   string   `json:"pattern"`
	Total     int      `json:"total"`
	Matched   int      `json:"matched"`
	Groups    []string `json:"groups"`
	Unmatched []string `json:"unmatched"`
}

// PreviewProjectTargets reads a saved project or a candidate edit without running tasks or loading roles.
func (a *FleetKite) PreviewProjectTargets(projectID int64, playIndex int, draft string) (TargetPreview, error) {
	var result TargetPreview
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return result, err
	}
	if draft != "" {
		project.Config = draft
	}
	defaults, err := a.store.GetGlobalConfig()
	if err != nil {
		return result, err
	}
	runner := a.Runner()
	root, err := runner.projectConfigRoot(project, defaults)
	if err != nil {
		return result, err
	}
	cfg, err := config.ResolveTargetInventory(root)
	if err != nil {
		return result, err
	}

	result.Pattern = "all"
	if plays, ok := root["plays"].([]interface{}); ok {
		if playIndex < 0 || playIndex >= len(plays) {
			return result, fmt.Errorf("play %d not found", playIndex+1)
		}
		play, _ := plays[playIndex].(map[string]interface{})
		result.Pattern, _ = play["hosts"].(string)
	}

	names := make(map[string]struct{})
	switch {
	case len(cfg.Servers) == 0:
		result.Source = "assets"
		cfg.Servers, err = runner.assetServers()
		if err != nil {
			return result, err
		}
		groups, err := a.store.ListGroups()
		if err != nil {
			return result, err
		}
		for _, group := range groups {
			names[group.Name] = struct{}{}
		}
	case len(cfg.Inventory) > 0:
		result.Source = "inventory"
		for name := range cfg.Inventory {
			names[name] = struct{}{}
		}
	default:
		result.Source = "servers"
	}
	for _, server := range cfg.Servers {
		for _, name := range server.Groups {
			names[name] = struct{}{}
		}
	}
	delete(names, "all")
	delete(names, "*")
	result.Groups = append([]string{}, slices.Sorted(maps.Keys(names))...)
	result.Total = len(cfg.Servers)
	result.Matched = len(executor.MatchTargets(cfg, result.Pattern))
	result.Unmatched = executor.UnmatchedTargets(cfg, result.Pattern)
	return result, nil
}
