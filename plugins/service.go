package plugins

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type ServicePlugin struct{}

func init() {
	plugin.Register(&ServicePlugin{})
}

func (p *ServicePlugin) Name() string {
	return "service"
}

func (p *ServicePlugin) Validate(args map[string]interface{}) error {
	_, _, _, err := parseServiceArgs(args, true)
	return err
}

func parseServiceArgs(args map[string]interface{}, allowTemplates bool) (name, state, enabled string, err error) {
	name, err = config.GetStringArg(args, "name", "")
	if err != nil {
		return
	}
	if strings.TrimSpace(name) == "" {
		err = fmt.Errorf("name is required for service plugin")
		return
	}
	state, err = config.GetStringArg(args, "state", "")
	if err != nil {
		return
	}
	switch state {
	case "", "started", "stopped", "restarted", "reloaded":
	default:
		if !allowTemplates || !strings.Contains(state, "{{") {
			err = fmt.Errorf("invalid service state: %q", state)
			return
		}
	}
	if _, exists := args["enabled"]; exists {
		if value, _ := args["enabled"].(string); allowTemplates && strings.Contains(value, "{{") {
			return
		}
		value, boolErr := config.GetBoolArg(args, "enabled", false)
		if boolErr != nil {
			err = boolErr
			return
		}
		enabled = strconv.FormatBool(value)
	}
	return
}

func (p *ServicePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	name, state, enabled, err := parseServiceArgs(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	eName := util.ShellEscape(name)
	needsStateChange := state == "restarted" || state == "reloaded"
	needsEnabledChange := false

	if state == "started" || state == "stopped" {
		active, err := queryServiceStatus(conn, "is-active", eName)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		needsStateChange = active != (state == "started")
	}

	if enabled != "" {
		isEnabled, err := queryServiceStatus(conn, "is-enabled", eName)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		needsEnabledChange = isEnabled != (enabled == "true")
	}

	if !needsStateChange && !needsEnabledChange {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("Service %s is already in target state", name),
		}, nil
	}

	var cmds []string
	if needsStateChange {
		switch state {
		case "started":
			cmds = append(cmds, fmt.Sprintf("systemctl start -- %s", eName))
		case "stopped":
			cmds = append(cmds, fmt.Sprintf("systemctl stop -- %s", eName))
		case "restarted":
			cmds = append(cmds, fmt.Sprintf("systemctl restart -- %s", eName))
		case "reloaded":
			cmds = append(cmds, fmt.Sprintf("systemctl reload -- %s", eName))
		}
	}

	if needsEnabledChange {
		switch enabled {
		case "true":
			cmds = append(cmds, fmt.Sprintf("systemctl enable -- %s", eName))
		case "false":
			cmds = append(cmds, fmt.Sprintf("systemctl disable -- %s", eName))
		}
	}

	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would update service %s (state: %s, enabled: %s)", name, state, enabled),
		}, nil
	}

	fullCmd := strings.Join(cmds, " && ")
	fullCmd = plugin.WrapWithBecome(fullCmd, plugin.GetBecomeConfigFromArgs(args))

	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	output, err := session.CombinedOutput(fullCmd)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("service command failed: %w, output: %s", err, string(output))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Service %s updated (state: %s, enabled: %s)", name, state, enabled),
	}, nil
}

func (p *ServicePlugin) SupportsCheckMode() bool { return true }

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
