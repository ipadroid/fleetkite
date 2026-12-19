package plugins

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

const (
	defaultExpectTimeoutSeconds = 30
	defaultExpectEndPrompt      = `#|\$|\%|\>`
)

// ExpectPlugin implements the expect functionality
// Compatible with Ansible's expect module - runs a command and responds to prompts
type ExpectPlugin struct{}

var (
	_ plugin.WriteAwarePlugin  = (*ExpectPlugin)(nil)
	_ plugin.RenderedValidator = (*ExpectPlugin)(nil)
)

type expectOptions struct {
	command     string
	expectPairs []plugin.ExpectPair
	endPrompt   string
	chdir       string
	outputVar   string
	timeout     time.Duration
}

func init() {
	plugin.Register(&ExpectPlugin{})
}

func (p *ExpectPlugin) Name() string {
	return "expect"
}

// parseExpectOptions 解析并校验 expect 参数。
// allowTemplates 为 true 时仅放行包含模板占位符的字符串字段（例如正则或 timeout）。
// 所有错误仅包含字段名，不回显用户传入的具体值。
func parseExpectOptions(args map[string]any, allowTemplates bool) (expectOptions, error) {
	var opts expectOptions
	var err error

	if opts.command, err = config.GetStringArg(args, "command", ""); err != nil {
		return expectOptions{}, err
	}
	if strings.TrimSpace(opts.command) == "" {
		return expectOptions{}, fmt.Errorf("expect requires 'command' parameter")
	}

	rawResponses, ok := args["responses"]
	if !ok {
		return expectOptions{}, fmt.Errorf("expect requires 'responses' parameter")
	}
	respMap, ok := rawResponses.(map[string]any)
	if !ok || respMap == nil {
		return expectOptions{}, fmt.Errorf("'responses' must be a map of prompt to response")
	}

	prompts := make([]string, 0, len(respMap))
	for prompt := range respMap {
		prompts = append(prompts, prompt)
	}
	sort.Strings(prompts)

	opts.expectPairs = make([]plugin.ExpectPair, 0, len(prompts))
	for _, prompt := range prompts {
		answer, ok := respMap[prompt].(string)
		if !ok {
			return expectOptions{}, fmt.Errorf("expect 'responses' values must be strings")
		}
		if !allowTemplates || !strings.Contains(prompt, "{{") {
			if _, err := regexp.Compile(prompt); err != nil {
				return expectOptions{}, fmt.Errorf("expect 'responses' contains invalid prompt regex")
			}
		}
		opts.expectPairs = append(opts.expectPairs, plugin.ExpectPair{
			Prompt: prompt,
			Answer: answer,
		})
	}

	if opts.endPrompt, err = config.GetStringArg(args, "end_prompt", ""); err != nil {
		return expectOptions{}, err
	}
	if opts.endPrompt != "" && (!allowTemplates || !strings.Contains(opts.endPrompt, "{{")) {
		if _, err := regexp.Compile(opts.endPrompt); err != nil {
			return expectOptions{}, fmt.Errorf("expect 'end_prompt' must be a valid regex")
		}
	}

	if opts.chdir, err = config.GetStringArg(args, "chdir", ""); err != nil {
		return expectOptions{}, err
	}
	if opts.outputVar, err = config.GetStringArg(args, "output_var", ""); err != nil {
		return expectOptions{}, err
	}

	seconds, err := parseSecondsOption(args, "timeout", defaultExpectTimeoutSeconds, 1, allowTemplates)
	if err != nil {
		return expectOptions{}, err
	}
	opts.timeout = time.Duration(seconds) * time.Second
	return opts, nil
}

func (p *ExpectPlugin) Validate(args map[string]interface{}) error {
	_, err := parseExpectOptions(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 expect 参数。
func (p *ExpectPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseExpectOptions(args, false)
	return err
}

// PrepareArguments also serves callers that bypass the executor. Prompt
// patterns are map keys, so the normal value renderer cannot expand them.
func (p *ExpectPlugin) PrepareArguments(args map[string]any, vs *plugin.VariableStore) (map[string]any, error) {
	if vs == nil {
		return args, nil
	}
	var data map[string]any
	render := func(text string) string {
		if !strings.Contains(text, "{{") {
			return text
		}
		if data == nil {
			data = vs.GetAllForTemplate()
		}
		return util.RenderTemplateSecure(text, data, func(key string) string {
			value, _ := vs.GetSensitive(key)
			return value
		})
	}
	var prepared map[string]any
	set := func(key string, value any) {
		if prepared == nil {
			prepared = maps.Clone(args)
		}
		prepared[key] = value
	}
	for _, key := range []string{"command", "end_prompt", "chdir", "timeout"} {
		if text, ok := args[key].(string); ok && strings.Contains(text, "{{") {
			set(key, render(text))
		}
	}
	responses, _ := args["responses"].(map[string]any)
	for prompt, answer := range responses {
		text, _ := answer.(string)
		if !strings.Contains(prompt, "{{") && !strings.Contains(text, "{{") {
			continue
		}
		rendered := make(map[string]any, len(responses))
		for pattern, value := range responses {
			key := render(pattern)
			if _, duplicate := rendered[key]; duplicate {
				return nil, fmt.Errorf("expect 'responses' contains duplicate rendered prompts")
			}
			if raw, ok := value.(string); ok {
				value = render(raw)
			}
			rendered[key] = value
		}
		set("responses", rendered)
		break
	}
	if prepared == nil {
		return args, nil
	}
	return prepared, nil
}

func (p *ExpectPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

// ExecuteWithWriteOutcome 执行交互式 expect 命令并原样返回写入证据。
func (p *ExpectPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] expect skipped"}, writes, nil
	}

	if err := ctx.Err(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
	args, err := p.PrepareArguments(args, vs)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	opts, err := parseExpectOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	command := opts.command
	if opts.chdir != "" {
		command = fmt.Sprintf("cd %s && %s", util.ShellEscape(opts.chdir), command)
	}
	if opts.endPrompt == "" {
		opts.endPrompt = defaultExpectEndPrompt
	}

	// 创建会话。
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// 创建交互式执行器。
	exec, err := plugin.NewInteractiveCommandExecutor(session, opts.timeout)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create executor: %w", err)
	}
	defer exec.Close()

	// 执行交互式命令并原样传回写入证据。
	output, writes, err := exec.ExecuteWithWriteOutcome(command, opts.expectPairs, opts.endPrompt)
	if err != nil {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    fmt.Sprintf("Expect command failed: %v", err),
			Data: map[string]interface{}{
				"command": command,
				"error":   err.Error(),
				"output":  output,
			},
		}, writes, err
	}

	// 若指定 output_var 则保存输出到变量。
	if vs != nil && opts.outputVar != "" {
		vs.Set(opts.outputVar, output)
	}

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    "Command executed successfully",
		Data: map[string]interface{}{
			"command": command,
			"output":  output,
		},
	}, writes, nil
}
