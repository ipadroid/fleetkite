package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func parsePackageArgs(args map[string]interface{}, manager string, allowTemplates bool) (name, state string, updateCache bool, err error) {
	name, err = config.GetStringArg(args, "name", "")
	if err != nil {
		return
	}
	if strings.TrimSpace(name) == "" {
		err = fmt.Errorf("name is required for %s plugin", manager)
		return
	}
	state, err = config.GetStringArg(args, "state", "present")
	if err != nil {
		return
	}
	if state != "present" && state != "absent" && !(allowTemplates && strings.Contains(state, "{{")) {
		err = fmt.Errorf("invalid %s state: %q", manager, state)
		return
	}
	updateCache, err = parseBoolOption(args, "update_cache", allowTemplates)
	return
}

type packageManager struct {
	name, label              string
	prefix, command, refresh string
	matches                  func(plugin.ServerConnection, string, string) (bool, error)
}

func executePackage(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}, manager packageManager) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	name, state, updateCache, err := parsePackageArgs(args, manager.name, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	matches, err := manager.matches(conn, name, state)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	action, target := "install", "installed"
	if state == "absent" {
		action, target = "remove", "absent"
	}
	if matches {
		return plugin.Result{Status: plugin.StatusOk, Msg: fmt.Sprintf("Package %s is already %s", name, target)}, writes, nil
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged,
			Msg: fmt.Sprintf("[check mode] would set %s package %s state to %s", manager.name, name, state)}, writes, nil
	}
	cmd := manager.command + " " + action + " -y -- " + util.ShellEscape(name)
	if updateCache {
		cmd = manager.command + " " + manager.refresh + " && " + cmd
	}
	cmd = plugin.WrapWithBecome(manager.prefix+cmd, plugin.GetBecomeConfigFromArgs(args))
	return applyRemoteChangeWithOutcome(ctx, conn, manager.name, cmd, fmt.Sprintf("%s package %s state set to %s", manager.label, name, state))
}
