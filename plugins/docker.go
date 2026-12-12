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

func (p *DockerPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	return plugin.CommonContainerExecute(ctx, conn, "docker", args)
}
