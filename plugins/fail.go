package plugins

import (
	"context"
	"errors"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

var _ plugin.RenderedValidator = (*FailPlugin)(nil)

// FailPlugin implements the fail functionality
// Compatible with Ansible's fail module
type FailPlugin struct{}

type failOptions struct {
	msg  string
	when string
}

func init() {
	plugin.Register(&FailPlugin{})
}

func (p *FailPlugin) Name() string {
	return "fail"
}

// parseFailOptions 统一解析并校验 fail 参数；错误信息仅描述字段与约束，不回显原始参数值。
func parseFailOptions(args map[string]any) (failOptions, error) {
	msg, err := config.GetStringArg(args, "msg", "Failed as requested")
	if err != nil {
		return failOptions{}, err
	}
	when, err := config.GetStringArg(args, "when", "")
	if err != nil {
		return failOptions{}, err
	}
	return failOptions{
		msg:  msg,
		when: when,
	}, nil
}

func (p *FailPlugin) Validate(args map[string]interface{}) error {
	_, err := parseFailOptions(args)
	return err
}

// ValidateRendered 严格校验模板渲染后的 fail 参数。
func (p *FailPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseFailOptions(args)
	return err
}

func (p *FailPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	opts, err := parseFailOptions(args)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed, Msg: err.Error()}, err
	}

	// Get VariableStore from context for variable substitution
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)

	// Check if we should fail based on condition
	if opts.when != "" && vs != nil {
		// Evaluate condition
		renderedWhen := plugin.RenderString(opts.when, vs.GetAll())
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
		renderedMsg = plugin.RenderString(opts.msg, vs.GetAll())
	} else {
		renderedMsg = opts.msg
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
