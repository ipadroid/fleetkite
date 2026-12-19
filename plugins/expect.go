package plugins

import (
	"context"
	"fmt"
	"math"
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
	maxExpectTimeoutSeconds     = uint64(math.MaxInt64 / time.Second)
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
	hasTimeout  bool
	timeoutRaw  string
	timeoutTmpl bool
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
	if opts.command == "" {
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

	opts.timeout = defaultExpectTimeoutSeconds * time.Second
	if rawTimeout, exists := args["timeout"]; exists {
		if strTimeout, ok := rawTimeout.(string); ok && allowTemplates && strings.Contains(strTimeout, "{{") {
			opts.timeoutRaw = strTimeout
			opts.timeoutTmpl = true
		} else {
			secs, ok := unsignedDecimal(rawTimeout)
			if !ok || secs == 0 || secs > maxExpectTimeoutSeconds {
				return expectOptions{}, fmt.Errorf("expect 'timeout' must be a positive integer number of seconds")
			}
			opts.timeout = time.Duration(secs) * time.Second
			opts.hasTimeout = true
		}
	}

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

	// 静态预检（允许尚未渲染的模板字段），保证非法参数零 I/O。
	opts, err := parseExpectOptions(args, true)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}

	// 获取变量存储与模板数据。
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
	var templateData map[string]any
	if vs != nil {
		templateData = vs.GetAllForTemplate()
	} else {
		templateData = make(map[string]any)
	}

	// 敏感变量解析器。
	secureResolver := func(key string) string {
		if vs != nil {
			if val, exists := vs.GetSensitive(key); exists {
				return val
			}
		}
		return ""
	}

	// 安全渲染命令、应答对与可选参数（保留模板化键的安全渲染）。
	renderedCommand := util.RenderTemplateSecure(opts.command, templateData, secureResolver)
	renderedEndPrompt := util.RenderTemplateSecure(opts.endPrompt, templateData, secureResolver)
	renderedChdir := util.RenderTemplateSecure(opts.chdir, templateData, secureResolver)

	expectPairs := make([]plugin.ExpectPair, len(opts.expectPairs))
	renderedResponses := make(map[string]any, len(opts.expectPairs))
	for i, pair := range opts.expectPairs {
		renderedPrompt := util.RenderTemplateSecure(pair.Prompt, templateData, secureResolver)
		renderedAnswer := util.RenderTemplateSecure(pair.Answer, templateData, secureResolver)
		expectPairs[i] = plugin.ExpectPair{
			Prompt: renderedPrompt,
			Answer: renderedAnswer,
		}
		renderedResponses[renderedPrompt] = renderedAnswer
	}

	// 组装渲染后参数并在创建 session 前执行严格校验。
	renderedArgs := map[string]any{
		"command":   renderedCommand,
		"responses": renderedResponses,
	}
	if renderedEndPrompt != "" {
		renderedArgs["end_prompt"] = renderedEndPrompt
	}
	if renderedChdir != "" {
		renderedArgs["chdir"] = renderedChdir
	}
	if opts.outputVar != "" {
		renderedArgs["output_var"] = opts.outputVar
	}
	if opts.timeoutTmpl {
		renderedArgs["timeout"] = util.RenderTemplateSecure(opts.timeoutRaw, templateData, secureResolver)
	} else if opts.hasTimeout {
		renderedArgs["timeout"] = args["timeout"]
	}

	renderedOpts, err := parseExpectOptions(renderedArgs, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	// 当多个模板化键渲染为相同键时，仍逐对校验全部 prompt 正则。
	for _, pair := range expectPairs {
		if _, err := regexp.Compile(pair.Prompt); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("expect 'responses' contains invalid prompt regex")
		}
	}

	command := renderedOpts.command
	if renderedOpts.chdir != "" {
		command = fmt.Sprintf("cd %s && %s", util.ShellEscape(renderedOpts.chdir), command)
	}

	endPrompt := renderedOpts.endPrompt
	if endPrompt == "" {
		endPrompt = defaultExpectEndPrompt
	}

	// 未显式指定 timeout 时优先沿用上下文超时，否则使用默认 30s。
	timeoutDuration := renderedOpts.timeout
	if !renderedOpts.hasTimeout {
		if t, ok := ctx.Value(plugin.ContextKeyTimeout).(time.Duration); ok && t > 0 {
			timeoutDuration = t
		}
	}

	// 创建会话。
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// 创建交互式执行器。
	exec, err := plugin.NewInteractiveCommandExecutor(session, timeoutDuration)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create executor: %w", err)
	}
	defer exec.Close()

	// 执行交互式命令并原样传回写入证据。
	output, writes, err := exec.ExecuteWithWriteOutcome(command, expectPairs, endPrompt)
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
	if vs != nil && renderedOpts.outputVar != "" {
		vs.Set(renderedOpts.outputVar, output)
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
