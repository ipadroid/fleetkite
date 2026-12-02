package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type SystemdPlugin struct{}

func init() {
	plugin.Register(&SystemdPlugin{})
}

func (p *SystemdPlugin) Name() string {
	return "systemd"
}

func (p *SystemdPlugin) Validate(args map[string]interface{}) error {
	if _, err := config.GetStringArg(args, "name", ""); err != nil {
		return fmt.Errorf("name is required: %w", err)
	}
	return nil
}

func (p *SystemdPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] unsafe operation skipped"}, nil
	}
	name, _ := config.GetStringArg(args, "name", "")
	state, _ := config.GetStringArg(args, "state", "")
	enabledVal, _ := args["enabled"]
	daemonReload, _ := config.GetBoolArg(args, "daemon_reload", false)

	changed := false
	var messages []string

	// 1. Daemon Reload
	if daemonReload {
		if _, err := p.runCommand(conn, "systemctl daemon-reload"); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("daemon-reload failed: %w", err)
		}
		changed = true
		messages = append(messages, "daemon-reload executed")
	}

	// 2. Handle State (started, stopped, restarted, reloaded)
	if state != "" {
		curActive, err := p.isActive(conn, name)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}

		actionCmd := ""

		switch state {
		case "started":
			if !curActive {
				actionCmd = "start"
			}
		case "stopped":
			if curActive {
				actionCmd = "stop"
			}
		case "restarted":
			actionCmd = "restart"
		case "reloaded":
			actionCmd = "reload"
		default:
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("invalid state: %s", state)
		}

		if actionCmd != "" {
			eName := util.ShellEscape(name)
			if _, err := p.runCommand(conn, fmt.Sprintf("systemctl %s %s", actionCmd, eName)); err != nil {
				return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to %s %s: %w", actionCmd, name, err)
			}
			changed = true
			messages = append(messages, fmt.Sprintf("service %s %s", name, actionCmd))
		}
	}

	// 3. Handle Enabled
	if enabledVal != nil {
		shouldEnable, ok := enabledVal.(bool)
		if ok {
			curEnabled, err := p.isEnabled(conn, name)
			if err != nil {
				// Some services might not be enable-able, treat as error or ignore?
				// In Ansible it usually fails if it can't be enabled.
				return plugin.Result{Status: plugin.StatusFailed}, err
			}

			if curEnabled != shouldEnable {
				action := "enable"
				if !shouldEnable {
					action = "disable"
				}
				eName := util.ShellEscape(name)
				if _, err := p.runCommand(conn, fmt.Sprintf("systemctl %s %s", action, eName)); err != nil {
					return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to %s %s: %w", action, name, err)
				}
				changed = true
				messages = append(messages, fmt.Sprintf("service %s %s", name, action))
			}
		}
	}

	status := plugin.StatusOk
	if changed {
		status = plugin.StatusChanged
	}

	msg := "no change"
	if len(messages) > 0 {
		msg = strings.Join(messages, ", ")
	}

	return plugin.Result{
		Status: status,
		Msg:    msg,
	}, nil
}

func (p *SystemdPlugin) isActive(conn plugin.ServerConnection, name string) (bool, error) {
	// systemctl is-active returns 0 if active, non-zero otherwise
	_, err := p.runCommand(conn, fmt.Sprintf("systemctl is-active %s", util.ShellEscape(name)))
	if err != nil {
		return false, nil // Assume inactive on error (like 3: inactive)
	}
	return true, nil
}

func (p *SystemdPlugin) isEnabled(conn plugin.ServerConnection, name string) (bool, error) {
	// systemctl is-enabled returns 0 if enabled, non-zero otherwise
	_, err := p.runCommand(conn, fmt.Sprintf("systemctl is-enabled %s", util.ShellEscape(name)))
	if err != nil {
		return false, nil
	}
	return true, nil
}

func (p *SystemdPlugin) runCommand(conn plugin.ServerConnection, cmd string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()

	output, err := session.CombinedOutput(cmd)
	return string(output), err
}
