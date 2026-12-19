package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type SystemdPlugin struct{}

var _ plugin.WriteAwarePlugin = (*SystemdPlugin)(nil)

func init() {
	plugin.Register(&SystemdPlugin{})
}

func (p *SystemdPlugin) Name() string {
	return "systemd"
}

func (p *SystemdPlugin) Validate(args map[string]interface{}) error {
	_, err := parseServiceArgs(args, p.Name(), true)
	return err
}

func (p *SystemdPlugin) ValidateRendered(args map[string]interface{}) error {
	_, err := parseServiceArgs(args, p.Name(), false)
	return err
}

func (p *SystemdPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *SystemdPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] unsafe operation skipped"}, plugin.WriteOutcome{}, nil
	}
	spec, err := parseServiceArgs(args, p.Name(), false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, plugin.WriteOutcome{}, err
	}
	var messages []string
	var writes plugin.WriteOutcome
	if spec.daemonReload {
		// Unit definitions must be current before probing the unit.
		if _, err := runRemoteCommand(ctx, conn, "systemctl daemon-reload", &writes); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("daemon-reload failed: %w", err)
		}
		messages = append(messages, "daemon-reload executed")
	}
	actions, err := spec.actions(conn)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	for _, action := range actions {
		if _, err := runRemoteCommand(ctx, conn, spec.command(action), &writes); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to %s %s: %w", action, spec.name, err)
		}
		messages = append(messages, fmt.Sprintf("service %s %s", spec.name, action))
	}
	if len(messages) == 0 {
		return plugin.Result{Status: plugin.StatusOk, Msg: "no change"}, writes, nil
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: strings.Join(messages, ", ")}, writes, nil
}
