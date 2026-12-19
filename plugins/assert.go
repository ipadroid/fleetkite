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

type assertOptions struct {
	conditions []string
	successMsg string
	failMsg    string
	quiet      bool
}

// parseAssertOptions 统一解析并校验 assert 插件参数；仅在 Validate 阶段允许未渲染的 quiet 模板。
func parseAssertOptions(args map[string]any, allowTemplates bool) (assertOptions, error) {
	that, ok := args["that"]
	if !ok {
		return assertOptions{}, fmt.Errorf("assert requires 'that' parameter")
	}

	var conditions []string
	switch v := that.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return assertOptions{}, fmt.Errorf("'that' cannot be empty")
		}
		conditions = []string{v}
	case []any:
		// 包含 typed nil ([]any)(nil)，len(v) == 0 会直接拒绝，避免空跑成功。
		if len(v) == 0 {
			return assertOptions{}, fmt.Errorf("'that' cannot be empty list")
		}
		conditions = make([]string, 0, len(v))
		for i, item := range v {
			str, ok := item.(string)
			if !ok || strings.TrimSpace(str) == "" {
				return assertOptions{}, fmt.Errorf("'that' list item %d must be a non-empty string", i)
			}
			conditions = append(conditions, str)
		}
	case []string:
		// 包含 typed nil ([]string)(nil)，len(v) == 0 会直接拒绝，避免空跑成功。
		if len(v) == 0 {
			return assertOptions{}, fmt.Errorf("'that' cannot be empty list")
		}
		for i, str := range v {
			if strings.TrimSpace(str) == "" {
				return assertOptions{}, fmt.Errorf("'that' list item %d must be a non-empty string", i)
			}
		}
		conditions = append([]string(nil), v...)
	default:
		return assertOptions{}, fmt.Errorf("'that' must be a string or list of strings")
	}

	successMsg, err := config.GetStringArg(args, "success_msg", "All assertions passed")
	if err != nil {
		return assertOptions{}, err
	}
	failMsg, err := config.GetStringArg(args, "fail_msg", "")
	if err != nil {
		return assertOptions{}, err
	}
	quiet, err := parseBoolOption(args, "quiet", allowTemplates)
	if err != nil {
		return assertOptions{}, err
	}

	return assertOptions{
		conditions: conditions,
		successMsg: successMsg,
		failMsg:    failMsg,
		quiet:      quiet,
	}, nil
}

func (p *AssertPlugin) Validate(args map[string]interface{}) error {
	_, err := parseAssertOptions(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 assert 插件参数，拒绝未解析的 quiet 模板。
func (p *AssertPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseAssertOptions(args, false)
	return err
}

func (p *AssertPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	opts, err := parseAssertOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed, Msg: err.Error()}, err
	}

	// Get VariableStore from context
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)

	conditions := opts.conditions
	successMsg := opts.successMsg
	failMsg := opts.failMsg
	quiet := opts.quiet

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
