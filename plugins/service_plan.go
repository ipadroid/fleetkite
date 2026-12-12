package plugins

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type serviceSpec struct {
	name, state  string
	enabled      *bool
	daemonReload bool
}

func parseServiceArgs(args map[string]interface{}, kind string, allowTemplates bool) (serviceSpec, error) {
	var spec serviceSpec
	name, err := config.GetStringArg(args, "name", "")
	if err != nil {
		return spec, err
	}
	spec.name = name
	state, err := config.GetStringArg(args, "state", "")
	if err != nil {
		return spec, err
	}
	switch state {
	case "", "started", "stopped", "restarted", "reloaded":
	default:
		if !allowTemplates || !strings.Contains(state, "{{") {
			return spec, fmt.Errorf("invalid %s state: %q", kind, state)
		}
	}
	spec.state = state
	if _, exists := args["enabled"]; exists {
		value, err := parseBoolOption(args, "enabled", allowTemplates)
		if err != nil {
			return spec, err
		}
		spec.enabled = &value
	}
	if kind == "systemd" {
		spec.daemonReload, err = parseBoolOption(args, "daemon_reload", allowTemplates)
		if err != nil {
			return spec, err
		}
	}
	// A standalone daemon-reload does not act on a specific unit.
	reload, _ := args["daemon_reload"].(string)
	reloadOnly := kind == "systemd" && state == "" && spec.enabled == nil &&
		(spec.daemonReload || (allowTemplates && strings.Contains(reload, "{{")))
	if strings.TrimSpace(name) == "" && !reloadOnly {
		return spec, fmt.Errorf("name is required for %s plugin", kind)
	}
	return spec, nil
}

func (s serviceSpec) enabledText() string {
	if s.enabled == nil {
		return ""
	}
	return strconv.FormatBool(*s.enabled)
}

func (s serviceSpec) command(action string) string {
	return "systemctl " + action + " -- " + util.ShellEscape(s.name)
}

// Complete all required probes before changing the unit. Restart and reload
// are explicit requests, independent of the current active state.
func (s serviceSpec) actions(conn plugin.ServerConnection) ([]string, error) {
	var actions []string
	name := util.ShellEscape(s.name)
	switch s.state {
	case "started", "stopped":
		active, err := queryServiceStatus(conn, "is-active", name)
		if err != nil {
			return nil, err
		}
		if active != (s.state == "started") {
			if active {
				actions = append(actions, "stop")
			} else {
				actions = append(actions, "start")
			}
		}
	case "restarted":
		actions = append(actions, "restart")
	case "reloaded":
		actions = append(actions, "reload")
	}
	if s.enabled != nil {
		enabled, err := queryServiceStatus(conn, "is-enabled", name)
		if err != nil {
			return nil, err
		}
		if enabled != *s.enabled {
			if enabled {
				actions = append(actions, "disable")
			} else {
				actions = append(actions, "enable")
			}
		}
	}
	return actions, nil
}

func queryServiceStatus(conn plugin.ServerConnection, operation, escapedName string) (bool, error) {
	output, err := queryRemote(conn, "LC_ALL=C systemctl "+operation+" -- "+escapedName)
	switch operation {
	case "is-active":
		switch output {
		case "active", "reloading", "refreshing":
			if err == nil {
				return true, nil
			}
		case "inactive", "failed", "activating", "deactivating", "maintenance":
			if hasRemoteExitStatus(err, 3) {
				return false, nil
			}
		}
	case "is-enabled":
		switch output {
		case "enabled":
			if err == nil {
				return true, nil
			}
		case "enabled-runtime", "alias", "linked", "linked-runtime", "masked", "masked-runtime",
			"static", "indirect", "disabled", "generated", "transient":
			if err == nil || hasRemoteExitStatus(err, 1) {
				return false, nil
			}
		}
	}
	missingActiveUnit := operation == "is-active" && hasRemoteExitStatus(err, 4) &&
		(output == "inactive" || output == "unknown" || output == "not-found")
	missingEnabledUnit := operation == "is-enabled" && output == "not-found" &&
		(hasRemoteExitStatus(err, 1) || hasRemoteExitStatus(err, 4))
	if missingActiveUnit || missingEnabledUnit {
		return false, fmt.Errorf("systemctl %s failed: service unit not found: %w", operation, err)
	}
	if err != nil {
		return false, fmt.Errorf("systemctl %s failed: %w, output: %s", operation, err, output)
	}
	return false, fmt.Errorf("unexpected systemctl %s output: %q", operation, output)
}
