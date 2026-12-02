package plugins

import (
	"context"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// ExpectPlugin implements the expect functionality
// Compatible with Ansible's expect module - runs a command and responds to prompts
type ExpectPlugin struct{}

func init() {
	plugin.Register(&ExpectPlugin{})
}

func (p *ExpectPlugin) Name() string {
	return "expect"
}

func (p *ExpectPlugin) Validate(args map[string]interface{}) error {
	// command is required
	command, _ := config.GetStringArg(args, "command", "")
	if command == "" {
		return fmt.Errorf("expect requires 'command' parameter")
	}

	// responses is required (map of prompt -> response)
	responses, ok := args["responses"]
	if !ok {
		return fmt.Errorf("expect requires 'responses' parameter")
	}

	// Validate responses is a map
	_, ok = responses.(map[string]interface{})
	if !ok {
		return fmt.Errorf("'responses' must be a map of prompt to response")
	}

	return nil
}

func (p *ExpectPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	// Get VariableStore from context
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)

	// Extract parameters
	command, _ := config.GetStringArg(args, "command", "")
	timeout, _ := config.GetIntArg(args, "timeout", 30)
	endPrompt, _ := config.GetStringArg(args, "end_prompt", "")
	chdir, _ := config.GetStringArg(args, "chdir", "")
	outputVar, _ := config.GetStringArg(args, "output_var", "")

	// Get responses
	responsesArg, _ := args["responses"]

	// Prepare template variables
	var templateData map[string]interface{}
	if vs != nil {
		templateData = vs.GetAllForTemplate()
	} else {
		templateData = make(map[string]interface{})
	}

	// Secure resolver for sensitive data
	secureResolver := func(key string) string {
		if vs != nil {
			if val, exists := vs.GetSensitive(key); exists {
				return val
			}
		}
		return ""
	}

	// Build expect pairs
	var expectPairs []plugin.ExpectPair
	if respMap, ok := responsesArg.(map[string]interface{}); ok {
		for prompt, answer := range respMap {
			// Render prompt and answer with secure template
			renderedPrompt := util.RenderTemplateSecure(fmt.Sprintf("%v", prompt), templateData, secureResolver)
			renderedAnswer := util.RenderTemplateSecure(fmt.Sprintf("%v", answer), templateData, secureResolver)
			expectPairs = append(expectPairs, plugin.ExpectPair{
				Prompt: renderedPrompt,
				Answer: renderedAnswer,
			})
		}
	}

	// Render command and other parameters
	command = util.RenderTemplateSecure(command, templateData, secureResolver)
	endPrompt = util.RenderTemplateSecure(endPrompt, templateData, secureResolver)
	chdir = util.RenderTemplateSecure(chdir, templateData, secureResolver)

	// Change directory if specified
	if chdir != "" {
		command = fmt.Sprintf("cd %s && %s", chdir, command)
	}

	// Set default end prompt if not provided
	if endPrompt == "" {
		endPrompt = `#|\$|\%|\>` // Common shell prompts
	}

	// Create session
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Extract timeout from context
	var timeoutDuration time.Duration = 30 * time.Second
	if t, ok := ctx.Value(plugin.ContextKeyTimeout).(time.Duration); ok {
		timeoutDuration = t
	}
	if timeout > 0 {
		timeoutDuration = time.Duration(timeout) * time.Second
	}

	// Create interactive executor
	exec, err := plugin.NewInteractiveCommandExecutor(session, timeoutDuration)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create executor: %w", err)
	}
	defer exec.Close()

	// Execute the command with expect logic
	output, err := exec.Execute(command, expectPairs, endPrompt)
	if err != nil {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    fmt.Sprintf("Expect command failed: %v", err),
			Data: map[string]interface{}{
				"command": command,
				"error":   err.Error(),
				"output":  output,
			},
		}, err
	}

	// Store output in variable if specified
	if vs != nil && outputVar != "" {
		vs.Set(outputVar, output)
	}

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    fmt.Sprintf("Command executed successfully"),
		Data: map[string]interface{}{
			"command": command,
			"output":  output,
		},
	}, nil
}
