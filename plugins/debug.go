package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

var _ plugin.RenderedValidator = (*DebugPlugin)(nil)

// DebugPlugin implements the debug functionality
// Compatible with Ansible's debug module
type DebugPlugin struct{}

type debugOptions struct {
	msg       string
	varName   string
	verbosity uint64
}

func init() {
	plugin.Register(&DebugPlugin{})
}

func (p *DebugPlugin) Name() string {
	return "debug"
}

// parseDebugOptions 统一解析并校验 debug 参数；仅在 Validate 阶段允许未渲染的 verbosity 模板。
// 所有错误信息仅描述字段与约束，不回显原始参数值。
func parseDebugOptions(args map[string]any, allowTemplates bool) (debugOptions, error) {
	var opts debugOptions
	var err error

	if opts.msg, err = config.GetStringArg(args, "msg", ""); err != nil {
		return debugOptions{}, err
	}
	if opts.varName, err = config.GetStringArg(args, "var", ""); err != nil {
		return debugOptions{}, err
	}

	if raw, exists := args["verbosity"]; exists {
		if text, ok := raw.(string); ok && allowTemplates && strings.Contains(text, "{{") {
			// Validate 阶段允许未渲染的模板占位，执行与 ValidateRendered 阶段必须严格解析。
		} else {
			v, ok := unsignedDecimal(raw)
			if !ok {
				return debugOptions{}, fmt.Errorf("argument 'verbosity' must be a non-negative integer")
			}
			opts.verbosity = v
		}
	}

	return opts, nil
}

func (p *DebugPlugin) Validate(args map[string]interface{}) error {
	_, err := parseDebugOptions(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 debug 参数，拒绝未解析的 verbosity 模板与非法值。
func (p *DebugPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseDebugOptions(args, false)
	return err
}

func (p *DebugPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	opts, err := parseDebugOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed, Msg: err.Error()}, err
	}

	values, ok := ctx.Value(plugin.ContextKeyLoggingVars).(plugin.LoggingVariables)
	if !ok {
		vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
		if !ok || vs == nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("variable store not available")
		}
		values = vs.GetAllForLogging()
	}

	// Check verbosity (simplified - verbosity not fully implemented in context)
	if opts.verbosity > 0 {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    "Skipped due to verbosity",
		}, nil
	}

	var output string
	var resultData map[string]interface{}

	if opts.varName != "" {
		// Display variable value
		value := values.Lookup(opts.varName)
		output = fmt.Sprintf("%s: %v", opts.varName, value)
		resultData = map[string]interface{}{
			"var":   opts.varName,
			"value": value,
		}
	} else if opts.msg != "" {
		// Display message with variable substitution
		renderedMsg := plugin.RenderString(opts.msg, values)
		output = renderedMsg
		resultData = map[string]interface{}{
			"msg": renderedMsg,
		}
	} else {
		// No msg or var specified, show all variables
		allVars := map[string]any(values)
		var lines []string
		for k, v := range allVars {
			lines = append(lines, fmt.Sprintf("%s: %v", k, v))
		}
		output = strings.Join(lines, "\n")
		resultData = map[string]interface{}{
			"variables": allVars,
		}
	}

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    output,
		Data:   resultData,
	}, nil
}

func (p *DebugPlugin) SupportsCheckMode() bool { return true }
func (p *DebugPlugin) SupportsLocalMode() bool { return true }
