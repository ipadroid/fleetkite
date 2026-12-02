package plugins

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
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
	if _, err := config.GetStringArg(args, "name", ""); err != nil {
		return fmt.Errorf("name is required")
	}
	if state, _ := config.GetStringArg(args, "state", "started"); state != "absent" {
		if _, err := config.GetStringArg(args, "image", ""); err != nil {
			return fmt.Errorf("image is required for state %s", state)
		}
	}
	return nil
}

func (p *PodmanPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	return plugin.CommonContainerExecute(ctx, conn, "podman", args)
}
