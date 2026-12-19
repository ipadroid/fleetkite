package plugins

import (
	"context"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type DockerPlugin struct{}

func init() {
	plugin.Register(&DockerPlugin{})
}

func (p *DockerPlugin) Name() string {
	return "docker"
}

func (p *DockerPlugin) Validate(args map[string]interface{}) error {
	return plugin.ValidateContainerArgs(args)
}

func (p *DockerPlugin) ValidateRendered(args map[string]interface{}) error {
	return plugin.ValidateRenderedContainerArgs(args)
}

func (p *DockerPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *DockerPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	return plugin.CommonContainerExecuteWithWriteOutcome(ctx, conn, "docker", args)
}
