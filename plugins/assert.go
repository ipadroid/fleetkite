package plugins

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// AssertPlugin implements the assert functionality
// Compatible with Ansible's assert module
type AssertPlugin struct{}

func init() {
	plugin.Register(&AssertPlugin{})
}

func (p *AssertPlugin) Name() string {
	return "assert"
}

func (p *AssertPlugin) Validate(args map[string]interface{}) error {
	// that is required
	that, ok := args["that"]
	if !ok {
		return fmt.Errorf("assert requires 'that' parameter")
	}

	// that can be a string or a list of strings
	switch v := that.(type) {
	case string:
		if v == "" {
			return fmt.Errorf("'that' cannot be empty")
		}
	case []interface{}:
		if len(v) == 0 {
			return fmt.Errorf("'that' cannot be empty list")
		}
		for i, item := range v {
			if str, ok := item.(string); !ok || str == "" {
				return fmt.Errorf("'that' list item %d must be a non-empty string", i)
			}
		}
	default:
		return fmt.Errorf("'that' must be a string or list of strings")
	}

	return nil
}

func (p *AssertPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	// Get VariableStore from context
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)

	// Extract parameters
	that, _ := args["that"]
	successMsg, _ := config.GetStringArg(args, "success_msg", "All assertions passed")
	failMsg, _ := config.GetStringArg(args, "fail_msg", "")
	quiet, _ := config.GetBoolArg(args, "quiet", false)

	// Convert that to list of conditions
	var conditions []string
	switch v := that.(type) {
	case string:
		conditions = []string{v}
	case []interface{}:
		for _, item := range v {
			conditions = append(conditions, item.(string))
		}
	}

	// Interpolation can introduce a second expression that uses hostvars.
	allVars := make(map[string]any)
	if vs != nil {
		includeHosts := false
		for _, condition := range conditions {
			if strings.Contains(condition, "hostvars") || strings.Contains(condition, "{{") {
				includeHosts = true
				break
			}
		}
		allVars, _ = vs.ActionVariables(includeHosts, false)
	}

	// Evaluate each condition
	var failedConditions []string
	var failedMessages []string

	for _, condition := range conditions {
		// Render condition with variables
		renderedCondition := plugin.RenderString(condition, allVars)

		// Evaluate the condition
		result, err := util.EvaluateCondition(renderedCondition, allVars)
		if err != nil {
			failedConditions = append(failedConditions, condition)
			failedMessages = append(failedMessages, fmt.Sprintf("Error evaluating '%s': %v", condition, err))
			continue
		}

		if !result {
			failedConditions = append(failedConditions, condition)
			// Try to provide helpful context
			renderedDebug := plugin.RenderString(condition, allVars)
			failedMessages = append(failedMessages, fmt.Sprintf("Assertion '%s' failed (rendered: '%s')", condition, renderedDebug))
		}
	}

	// Check if all assertions passed
	if len(failedConditions) == 0 {
		if quiet {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    successMsg,
			}, nil
		}
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    successMsg,
			Data: map[string]interface{}{
				"msg":        successMsg,
				"evaluated":  len(conditions),
				"successful": len(conditions),
			},
		}, nil
	}

	// Build failure message
	var finalMsg string
	if failMsg != "" {
		finalMsg = failMsg
	} else {
		finalMsg = fmt.Sprintf("Assertion failed: %s", strings.Join(failedConditions, " AND "))
	}

	return plugin.Result{
		Status: plugin.StatusFailed,
		Msg:    finalMsg,
		Data: map[string]interface{}{
			"msg":             finalMsg,
			"failed":          failedConditions,
			"failed_messages": failedMessages,
			"evaluated":       len(conditions),
			"successful":      len(conditions) - len(failedConditions),
		},
	}, errors.New(finalMsg)
}

func (p *AssertPlugin) SupportsCheckMode() bool { return true }
func (p *AssertPlugin) SupportsLocalMode() bool { return true }
