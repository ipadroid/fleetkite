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

func (p *PodmanPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	return plugin.CommonContainerExecute(ctx, conn, "podman", args)
}
