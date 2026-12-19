package plugins

import (
	"context"
	"fmt"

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
	_, _, _, err := parsePackageArgs(args, p.Name(), true)
	return err
}

func (p *YumPlugin) ValidateRendered(args map[string]interface{}) error {
	_, _, _, err := parsePackageArgs(args, p.Name(), false)
	return err
}

func (p *YumPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *YumPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	return executePackage(ctx, conn, args, rpmManager)
}

// DNF keeps the existing yum-compatible command selection and result messages.
var rpmManager = packageManager{
	name: "yum", label: "Yum", command: "$fleetkite_pkg_manager", refresh: "makecache",
	prefix:  "fleetkite_pkg_manager=yum; if command -v dnf >/dev/null 2>&1; then fleetkite_pkg_manager=dnf; fi; ",
	matches: rpmMatches,
}

func rpmMatches(conn plugin.ServerConnection, name, state string) (bool, error) {
	output, err := queryRemote(conn, "LC_ALL=C rpm -q -- "+util.ShellEscape(name))
	if err == nil {
		if output == "" {
			return false, fmt.Errorf("rpm query returned no package details")
		}
		return state == "present", nil
	}
	if hasRemoteExitStatus(err, 1) && output == "package "+name+" is not installed" {
		return state == "absent", nil
	}
	return false, fmt.Errorf("rpm query failed: %w, output: %s", err, output)
}

func (p *YumPlugin) SupportsCheckMode() bool { return true }
