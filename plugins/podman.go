package plugins

import (
	"context"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type PodmanPlugin struct{}

func init() {
	plugin.Register(&PodmanPlugin{})
}

func (p *PodmanPlugin) Name() string {
	return "podman"
}

func (p *PodmanPlugin) Validate(args map[string]interface{}) error {
	return plugin.ValidateContainerArgs(args)
}

func (p *PodmanPlugin) ValidateRendered(args map[string]interface{}) error {
	return plugin.ValidateRenderedContainerArgs(args)
}

func (p *PodmanPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *PodmanPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	return plugin.CommonContainerExecuteWithWriteOutcome(ctx, conn, "podman", args)
}
