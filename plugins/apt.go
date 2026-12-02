package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/pkg/util"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type AptPlugin struct{}

func init() {
	plugin.Register(&AptPlugin{})
}

func (p *AptPlugin) Name() string {
	return "apt"
}

func (p *AptPlugin) Validate(args map[string]interface{}) error {
	name, _ := config.GetStringArg(args, "name", "")
	if name == "" {
		return fmt.Errorf("name is required for apt plugin")
	}
	if value, _ := args["update_cache"].(string); strings.Contains(value, "{{") {
		return nil
	}
	_, err := config.GetBoolArg(args, "update_cache", false)
	return err
}

func (p *AptPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	name, _ := config.GetStringArg(args, "name", "")
	state, _ := config.GetStringArg(args, "state", "present")
	updateCache, err := config.GetBoolArg(args, "update_cache", false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}

	// Idempotency check for 'present'
	if state == "present" {
		checkSession, err := conn.NewSession()
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
		}
		defer checkSession.Close()
		output, err := checkSession.CombinedOutput(fmt.Sprintf("dpkg -s %s", util.ShellEscape(name)))
		if err == nil && strings.Contains(string(output), "Status: install ok installed") {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("Package %s is already installed", name),
			}, nil
		}
	}

	// Idempotency check for 'absent'
	if state == "absent" {
		checkSession, err := conn.NewSession()
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
		}
		defer checkSession.Close()
		output, _ := checkSession.CombinedOutput(fmt.Sprintf("dpkg -s %s", util.ShellEscape(name)))
		outputStr := string(output)
		if strings.Contains(outputStr, "is not installed") || strings.Contains(outputStr, "dpkg-query: package") {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("Package %s is already absent", name),
			}, nil
		}
	}

	var cmds []string
	if updateCache {
		cmds = append(cmds, "apt-get update")
	}

	if state == "absent" {
		cmds = append(cmds, fmt.Sprintf("apt-get remove -y %s", util.ShellEscape(name)))
	} else {
		cmds = append(cmds, fmt.Sprintf("apt-get install -y %s", util.ShellEscape(name)))
	}

	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would set apt package %s state to %s", name, state),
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
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("apt command failed: %w, output: %s", err, string(output))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Apt package %s state set to %s", name, state),
	}, nil
}

func (p *AptPlugin) SupportsCheckMode() bool { return true }
