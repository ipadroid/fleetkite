package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type ServicePlugin struct{}

var _ plugin.WriteAwarePlugin = (*ServicePlugin)(nil)

func init() {
	plugin.Register(&ServicePlugin{})
}

func (p *ServicePlugin) Name() string {
	return "service"
}

func (p *ServicePlugin) Validate(args map[string]interface{}) error {
	_, err := parseServiceArgs(args, p.Name(), true)
	return err
}

func (p *ServicePlugin) ValidateRendered(args map[string]interface{}) error {
	_, err := parseServiceArgs(args, p.Name(), false)
	return err
}

func (p *ServicePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *ServicePlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	spec, err := parseServiceArgs(args, p.Name(), false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, plugin.WriteOutcome{}, err
	}
	actions, err := spec.actions(conn)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, plugin.WriteOutcome{}, err
	}
	if len(actions) == 0 {
		return plugin.Result{Status: plugin.StatusOk, Msg: fmt.Sprintf("Service %s is already in target state", spec.name)}, plugin.WriteOutcome{}, nil
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged,
			Msg: fmt.Sprintf("[check mode] would update service %s (state: %s, enabled: %s)", spec.name, spec.state, spec.enabledText())}, plugin.WriteOutcome{}, nil
	}
	var commands []string
	for _, action := range actions {
		commands = append(commands, spec.command(action))
	}
	cmd := plugin.WrapWithBecome(strings.Join(commands, " && "), plugin.GetBecomeConfigFromArgs(args))
	return applyRemoteChangeWithOutcome(ctx, conn, p.Name(), cmd, fmt.Sprintf("Service %s updated (state: %s, enabled: %s)", spec.name, spec.state, spec.enabledText()))
}

func (p *ServicePlugin) SupportsCheckMode() bool { return true }
