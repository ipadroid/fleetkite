package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type SystemdPlugin struct{}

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

func (p *SystemdPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] unsafe operation skipped"}, nil
	}
	spec, err := parseServiceArgs(args, p.Name(), false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	var messages []string
	if spec.daemonReload {
		// Unit definitions must be current before probing the unit.
		if _, err := runRemote(conn, "systemctl daemon-reload"); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("daemon-reload failed: %w", err)
		}
		messages = append(messages, "daemon-reload executed")
	}
	actions, err := spec.actions(conn)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	for _, action := range actions {
		if _, err := runRemote(conn, spec.command(action)); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to %s %s: %w", action, spec.name, err)
		}
		messages = append(messages, fmt.Sprintf("service %s %s", spec.name, action))
	}
	if len(messages) == 0 {
		return plugin.Result{Status: plugin.StatusOk, Msg: "no change"}, nil
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: strings.Join(messages, ", ")}, nil
}
