package plugins

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

type AptPlugin struct{}

func init() {
	plugin.Register(&AptPlugin{})
}

func (p *AptPlugin) Name() string {
	return "apt"
}

func (p *AptPlugin) Validate(args map[string]interface{}) error {
	_, _, _, err := parsePackageArgs(args, p.Name(), true)
	return err
}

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
	if value, _ := args["update_cache"].(string); allowTemplates && strings.Contains(value, "{{") {
		return
	}
	updateCache, err = config.GetBoolArg(args, "update_cache", false)
	return
}

func (p *AptPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	name, state, updateCache, err := parsePackageArgs(args, p.Name(), false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}

	// Local .deb files and apt version/release selectors go directly to apt-get install.
	if state != "present" || !strings.ContainsAny(name, "=/") {
		current, err := queryDpkgStatus(conn, name)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		if state == "present" && current == "installed" {
			return plugin.Result{Status: plugin.StatusOk, Msg: fmt.Sprintf("Package %s is already installed", name)}, nil
		}
		if state == "absent" && (current == "not-installed" || current == "config-files") {
			return plugin.Result{Status: plugin.StatusOk, Msg: fmt.Sprintf("Package %s is already absent", name)}, nil
		}
	}

	var cmds []string
	if updateCache {
		cmds = append(cmds, "apt-get update")
	}

	if state == "absent" {
		cmds = append(cmds, fmt.Sprintf("apt-get remove -y -- %s", util.ShellEscape(name)))
	} else {
		cmds = append(cmds, fmt.Sprintf("apt-get install -y -- %s", util.ShellEscape(name)))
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

func queryDpkgStatus(conn plugin.ServerConnection, name string) (string, error) {
	output, err := queryRemote(conn, "LC_ALL=C dpkg -s -- "+util.ShellEscape(name))
	if err != nil {
		missing := fmt.Sprintf("dpkg-query: package '%s' is not installed", name)
		fullMissing := missing + " and no information is available"
		if hasRemoteExitStatus(err, 1) {
			switch output {
			case missing, fullMissing, fullMissing + "\nUse dpkg --info (= dpkg-deb --info) to examine archive files.":
				return "not-installed", nil
			}
		}
		return "", fmt.Errorf("dpkg query failed: %w, output: %s", err, output)
	}
	for _, line := range strings.Split(output, "\n") {
		status, ok := strings.CutPrefix(line, "Status: ")
		if !ok {
			continue
		}
		fields := strings.Fields(status)
		if len(fields) == 3 {
			switch fields[2] {
			case "not-installed", "config-files", "half-installed", "unpacked", "half-configured",
				"triggers-awaited", "triggers-pending", "installed":
				return fields[2], nil
			}
		}
		break
	}
	return "", fmt.Errorf("unexpected dpkg query output: %q", output)
}

func queryRemote(conn plugin.ServerConnection, command string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()
	output, err := session.CombinedOutput(command)
	return strings.TrimSpace(string(output)), err
}

func hasRemoteExitStatus(err error, status int) bool {
	var exitErr *ssh.ExitError
	return errors.As(err, &exitErr) && exitErr.Signal() == "" && exitErr.ExitStatus() == status
}
