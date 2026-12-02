package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type YumPlugin struct{}

type DNFPlugin struct{ YumPlugin }

func init() {
	plugin.Register(&YumPlugin{})
	plugin.Register(&DNFPlugin{})
}

func (p *YumPlugin) Name() string { return "yum" }
func (p *DNFPlugin) Name() string { return "dnf" }

func (p *YumPlugin) Validate(args map[string]interface{}) error {
	name, _ := config.GetStringArg(args, "name", "")
	if name == "" {
		return fmt.Errorf("name is required for yum plugin")
	}
	if value, _ := args["update_cache"].(string); strings.Contains(value, "{{") {
		return nil
	}
	_, err := config.GetBoolArg(args, "update_cache", false)
	return err
}

func (p *YumPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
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
		eName := util.ShellEscape(name)
		err = checkSession.Run(fmt.Sprintf("rpm -q -- %s", eName))
		if err == nil {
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
		eName := util.ShellEscape(name)
		err = checkSession.Run(fmt.Sprintf("rpm -q -- %s", eName))
		if err != nil { // rpm -q returns non-zero if not installed
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("Package %s is already absent", name),
			}, nil
		}
	}

	var cmds []string
	if updateCache {
		cmds = append(cmds, "$fleetkite_pkg_manager makecache")
	}

	eName := util.ShellEscape(name)
	if state == "absent" {
		cmds = append(cmds, fmt.Sprintf("$fleetkite_pkg_manager remove -y -- %s", eName))
	} else {
		cmds = append(cmds, fmt.Sprintf("$fleetkite_pkg_manager install -y -- %s", eName))
	}

	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would set yum package %s state to %s", name, state),
		}, nil
	}

	fullCmd := "fleetkite_pkg_manager=yum; if command -v dnf >/dev/null 2>&1; then fleetkite_pkg_manager=dnf; fi; " +
		strings.Join(cmds, " && ")
	fullCmd = plugin.WrapWithBecome(fullCmd, plugin.GetBecomeConfigFromArgs(args))

	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	output, err := session.CombinedOutput(fullCmd)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("yum command failed: %w, output: %s", err, string(output))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Yum package %s state set to %s", name, state),
	}, nil
}

func (p *YumPlugin) SupportsCheckMode() bool { return true }
