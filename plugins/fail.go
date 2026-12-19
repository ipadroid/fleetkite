package plugins

import (
	"context"
	"errors"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// FailPlugin implements the fail functionality
// Compatible with Ansible's fail module
type FailPlugin struct{}

func init() {
	plugin.Register(&FailPlugin{})
}

func (p *FailPlugin) Name() string {
	return "fail"
}

func (p *FailPlugin) Validate(args map[string]interface{}) error {
	// fail is valid with or without parameters
	// msg is optional, can be empty
	return nil
}

func (p *FailPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	// Get VariableStore from context for variable substitution
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)

	// Extract parameters
	msg, _ := config.GetStringArg(args, "msg", "Failed as requested")

	// Check if we should fail based on condition
	when, _ := config.GetStringArg(args, "when", "")
	if when != "" && vs != nil {
		// Evaluate condition
		renderedWhen := plugin.RenderString(when, vs.GetAll())
		shouldFail := renderedWhen != "false"
		if !shouldFail {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    "Condition not met, not failing",
			}, nil
		}
	}

	// Render message with variables
	var renderedMsg string
	if vs != nil {
		renderedMsg = plugin.RenderString(msg, vs.GetAll())
	} else {
		renderedMsg = msg
	}

	return plugin.Result{
		Status: plugin.StatusFailed,
		Msg:    renderedMsg,
		Data: map[string]interface{}{
			"msg": renderedMsg,
		},
	}, errors.New(renderedMsg)
}

func (p *FailPlugin) SupportsCheckMode() bool { return true }
func (p *FailPlugin) SupportsLocalMode() bool { return true }
