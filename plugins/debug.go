package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// DebugPlugin implements the debug functionality
// Compatible with Ansible's debug module
type DebugPlugin struct{}

func init() {
	plugin.Register(&DebugPlugin{})
}

func (p *DebugPlugin) Name() string {
	return "debug"
}

func (p *DebugPlugin) Validate(args map[string]interface{}) error {
	// debug is optional, but at least one of msg or var should be provided
	// No strict validation needed
	return nil
}

func (p *DebugPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	values, ok := ctx.Value(plugin.ContextKeyLoggingVars).(plugin.LoggingVariables)
	if !ok {
		vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
		if !ok || vs == nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("variable store not available")
		}
		values = vs.GetAllForLogging()
	}

	// Extract parameters
	msg, _ := config.GetStringArg(args, "msg", "")
	varName, _ := config.GetStringArg(args, "var", "")
	verbosity, _ := config.GetIntArg(args, "verbosity", 0)

	// Check verbosity (simplified - verbosity not fully implemented in context)
	if verbosity > 0 {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    "Skipped due to verbosity",
		}, nil
	}

	var output string
	var resultData map[string]interface{}

	if varName != "" {
		// Display variable value
		value := values.Lookup(varName)
		output = fmt.Sprintf("%s: %v", varName, value)
		resultData = map[string]interface{}{
			"var":   varName,
			"value": value,
		}
	} else if msg != "" {
		// Display message with variable substitution
		renderedMsg := plugin.RenderString(msg, values)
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
