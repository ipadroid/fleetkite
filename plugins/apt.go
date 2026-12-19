package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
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

func (p *AptPlugin) ValidateRendered(args map[string]interface{}) error {
	_, _, _, err := parsePackageArgs(args, p.Name(), false)
	return err
}

func (p *AptPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *AptPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	return executePackage(ctx, conn, args, aptManager)
}

var aptManager = packageManager{
	name: "apt", label: "Apt", command: "apt-get", refresh: "update",
	matches: aptMatches,
}

func aptMatches(conn plugin.ServerConnection, name, state string) (bool, error) {
	// Local files and version/release selectors go directly to apt-get install.
	if state == "present" && strings.ContainsAny(name, "=/") {
		return false, nil
	}
	current, err := queryDpkgStatus(conn, name)
	if err != nil {
		return false, err
	}
	if state == "present" {
		return current == "installed", nil
	}
	return current == "not-installed" || current == "config-files", nil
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
