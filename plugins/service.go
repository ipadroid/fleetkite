package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/pkg/util"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type ServicePlugin struct{}

func init() {
	plugin.Register(&ServicePlugin{})
}

func (p *ServicePlugin) Name() string {
	return "service"
}

func (p *ServicePlugin) Validate(args map[string]interface{}) error {
	name, _ := config.GetStringArg(args, "name", "")
	if name == "" {
		return fmt.Errorf("name is required for service plugin")
	}
	return nil
}

func (p *ServicePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	name, _ := config.GetStringArg(args, "name", "")
	state, _ := config.GetStringArg(args, "state", "")
	enabled := ""
	if _, exists := args["enabled"]; exists {
		value, err := config.GetBoolArg(args, "enabled", false)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		enabled = strconv.FormatBool(value)
	}
	if state != "" && state != "started" && state != "stopped" && state != "restarted" && state != "reloaded" {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("invalid service state")
	}

	needsStateChange := false
	needsEnabledChange := false

	// Check current state
	if state == "started" || state == "stopped" {
		checkSession, err := conn.NewSession()
		if err == nil {
			output, err := checkSession.CombinedOutput(fmt.Sprintf("systemctl is-active %s", util.ShellEscape(name)))
			checkSession.Close()
			isActive := (err == nil && strings.TrimSpace(string(output)) == "active")
			if (state == "started" && !isActive) || (state == "stopped" && isActive) {
				needsStateChange = true
			}
		} else {
			needsStateChange = true // 无法检查则尝试执行
		}
	} else if state == "restarted" || state == "reloaded" {
		needsStateChange = true
	}

	// Check enabled status
	if enabled != "" {
		checkSession, err := conn.NewSession()
		if err == nil {
			output, err := checkSession.CombinedOutput(fmt.Sprintf("systemctl is-enabled %s", util.ShellEscape(name)))
			checkSession.Close()
			isEnabled := (err == nil && strings.TrimSpace(string(output)) == "enabled")
			if (enabled == "yes" || enabled == "true") && !isEnabled {
				needsEnabledChange = true
			} else if (enabled == "no" || enabled == "false") && isEnabled {
				needsEnabledChange = true
			}
		} else {
			needsEnabledChange = true
		}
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
			cmds = append(cmds, fmt.Sprintf("systemctl start %s", util.ShellEscape(name)))
		case "stopped":
			cmds = append(cmds, fmt.Sprintf("systemctl stop %s", util.ShellEscape(name)))
		case "restarted":
			cmds = append(cmds, fmt.Sprintf("systemctl restart %s", util.ShellEscape(name)))
		case "reloaded":
			cmds = append(cmds, fmt.Sprintf("systemctl reload %s", util.ShellEscape(name)))
		}
	}

	if needsEnabledChange {
		switch enabled {
		case "yes", "true":
			cmds = append(cmds, fmt.Sprintf("systemctl enable %s", util.ShellEscape(name)))
		case "no", "false":
			cmds = append(cmds, fmt.Sprintf("systemctl disable %s", util.ShellEscape(name)))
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
