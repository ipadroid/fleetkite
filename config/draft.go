package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"gopkg.in/yaml.v3"
)

// draftContext 跟踪草稿静态校验中已知的连接与提权上下文。
// 零值字段表示该属性依赖外部环境或运行时继承，校验时予以延迟。
type draftContext struct {
	connection          string
	become              *bool
	globalBecome        bool
	skipConditionSyntax bool
}

func (ctx draftContext) forTask(task Task) draftContext {
	next := ctx
	if task.Connection != "" {
		next.connection = task.Connection
	} else if task.DelegateTo != "" {
		// 与 executor/task_dispatch.go 保持一致：未显式指定 local 的 delegate_to 走 ssh。
		next.connection = "ssh"
	}
	if task.Become != nil {
		b := *task.Become
		next.become = &b
	}
	return next
}

func (ctx draftContext) becomeEnabled() bool {
	if ctx.become != nil {
		return *ctx.become
	}
	return ctx.globalBecome
}

// ValidateDraftDocument 在无 I/O 的前提下校验桌面端草稿 YAML。
// kind 支持 "playbook"、"tasks" 和 "task"；允许空草稿及缺少主机/库存的未完成项目，
// 不读取角色文件、不解析外部插件、不执行命令，也不会在错误中回显敏感值。
func ValidateDraftDocument(kind, source string) error {
	var probe any
	if err := yaml.Unmarshal([]byte(source), &probe); err != nil {
		return fmt.Errorf("invalid YAML: %w", err)
	}
	if probe == nil {
		return nil
	}

	switch kind {
	case "playbook":
		if plays, ok := probe.([]any); ok {
			probe = map[string]any{"plays": plays}
		}
		root, ok := probe.(map[string]any)
		if !ok {
			return fmt.Errorf("configuration must be an object or a play list")
		}
		cfg, err := parseConfigRoot(root)
		if err != nil {
			return err
		}
		return cfg.ValidateDraft()
	case "tasks":
		tasks, err := parseObjects("tasks", probe, parseTask)
		if err != nil {
			return err
		}
		return validateDraftTasks(tasks, "tasks", draftContext{})
	case "task":
		fields, ok := probe.(map[string]any)
		if !ok {
			return fmt.Errorf("task must be an object")
		}
		task, err := parseTask(fields)
		if err != nil {
			return fmt.Errorf("task.%w", err)
		}
		return validateDraftTask(&task, "task", draftContext{})
	default:
		return fmt.Errorf("unsupported draft kind %q (expected playbook, tasks, or task)", kind)
	}
}

// ValidateDraft 对已解析的配置执行无 I/O 草稿校验，不要求定义主机或库存，
// 也不加载角色文件或解析外置插件。
func (c *Config) ValidateDraft() error {
	return c.validateDraft(draftContext{})
}

// ValidateDraftStructure checks the same draft except for CEL syntax. The
// project scanner checks conditions separately to report each source location,
// including tasks loaded from files and roles outside the root document.
func (c *Config) ValidateDraftStructure() error {
	return c.validateDraft(draftContext{skipConditionSyntax: true})
}

func (c *Config) validateDraft(baseCtx draftContext) error {
	if c == nil {
		return nil
	}
	baseCtx.globalBecome = c.Global.Become
	if err := validateDraftTasks(c.Tasks, "tasks", baseCtx); err != nil {
		return err
	}
	if err := validateDraftTasks(c.Handlers, "handlers", baseCtx); err != nil {
		return err
	}
	for pIdx := range c.Plays {
		play := &c.Plays[pIdx]
		playPath := fmt.Sprintf("plays[%d]", pIdx)
		if err := ValidateConnection(play.Connection); err != nil {
			return fmt.Errorf("%s.connection: %w", playPath, err)
		}
		playCtx := baseCtx
		playCtx.connection = play.Connection
		if err := validateDraftTasks(play.Tasks, playPath+".tasks", playCtx); err != nil {
			return err
		}
		if play.Connection == "local" {
			if err := validateDraftTasks(c.Handlers, "handlers", playCtx); err != nil {
				return err
			}
		}
		if err := validateDraftTasks(play.Handlers, playPath+".handlers", playCtx); err != nil {
			return err
		}
	}
	return nil
}

func validateDraftTasks(tasks []Task, prefix string, ctx draftContext) error {
	for i := range tasks {
		if err := validateDraftTask(&tasks[i], fmt.Sprintf("%s[%d]", prefix, i), ctx); err != nil {
			return err
		}
	}
	return nil
}

// ValidateConditionSyntax returns the first malformed condition on this task.
// The field is relative to the task, including nested when list indices.
// Children are checked by the caller while traversing the document.
func (task *Task) ValidateConditionSyntax() (string, error) {
	if field, err := validateWhenSyntax("when", task.When); err != nil {
		return field, err
	}
	for _, c := range [...]struct{ field, expr string }{
		{"failed_when", task.FailedWhen}, {"changed_when", task.ChangedWhen}, {"until", task.Until},
	} {
		if err := util.ValidateConditionSyntax(c.expr); err != nil {
			return c.field, err
		}
	}
	return "", nil
}

func validateWhenSyntax(field string, value any) (string, error) {
	switch v := value.(type) {
	case string:
		if err := util.ValidateConditionSyntax(v); err != nil {
			return field, err
		}
	case []any:
		for i, item := range v {
			if path, err := validateWhenSyntax(fmt.Sprintf("%s[%d]", field, i), item); err != nil {
				return path, err
			}
		}
	case []string:
		for i, expr := range v {
			if err := util.ValidateConditionSyntax(expr); err != nil {
				return fmt.Sprintf("%s[%d]", field, i), err
			}
		}
	}
	return "", nil
}

func validateDraftTask(task *Task, path string, ctx draftContext) error {
	if err := task.ValidateExecutionControls(); err != nil {
		return fmt.Errorf("%s: %s", path, redactDraftError(err.Error(), taskSecrets(*task)))
	}
	if !ctx.skipConditionSyntax {
		if field, err := task.ValidateConditionSyntax(); err != nil {
			return fmt.Errorf("%s.%s: %w", path, field, err)
		}
	}
	if err := ValidateConnection(task.Connection); err != nil {
		return fmt.Errorf("%s.connection: %w", path, err)
	}
	effectiveCtx := ctx.forTask(*task)

	if len(task.Compensate) > 0 {
		if !task.canCompensate() {
			return fmt.Errorf("%s.compensate: compensate requires a synchronous task on the current host", path)
		}
		for cIdx, action := range task.Compensate {
			if !action.canCompensate() || len(action.Compensate) > 0 || action.RunOnce || action.IgnoreErrors {
				return fmt.Errorf("%s.compensate[%d]: compensation steps must be synchronous tasks on the current host", path, cIdx)
			}
		}
		// compensate 不复制父任务的 become，仅继承 connection 与全局 become。
		compensateCtx := effectiveCtx
		compensateCtx.become = nil
		if err := validateDraftTasks(task.Compensate, path+".compensate", compensateCtx); err != nil {
			return err
		}
	}

	if len(task.Block) > 0 {
		if err := validateDraftTasks(task.Block, path+".block", effectiveCtx); err != nil {
			return err
		}
		if err := validateDraftTasks(task.Rescue, path+".rescue", effectiveCtx); err != nil {
			return err
		}
		if err := validateDraftTasks(task.Always, path+".always", effectiveCtx); err != nil {
			return err
		}
		return nil
	}
	if len(task.Rescue) > 0 || len(task.Always) > 0 {
		return fmt.Errorf("%s: rescue and always require a non-empty block", path)
	}

	if task.Type == "include_tasks" || task.Type == "include_vars" {
		if file, ok := task.Args["file"].(string); !ok || file == "" {
			return fmt.Errorf("%s.args.file: %s requires file", path, task.Type)
		}
		return nil
	}
	if task.Type == "include_role" {
		rawName, ok := task.Args["name"]
		if !ok {
			return fmt.Errorf("%s.args.name: include_role requires name", path)
		}
		roleName, ok := rawName.(string)
		if !ok || strings.TrimSpace(roleName) == "" {
			return fmt.Errorf("%s.args.name: include_role name must be a non-empty string", path)
		}
		if !strings.Contains(roleName, "{{") && !ValidRoleName(roleName) {
			return fmt.Errorf("%s.args.name: invalid role name", path)
		}
		return nil
	}
	if task.Type == "" {
		return fmt.Errorf("%s.type: type is required", path)
	}
	if extension.ValidID(task.Type) {
		// 草稿校验不要求解析外置插件锁文件或 bundle；async 已在 ValidateExecutionControls 中拒绝。
		return nil
	}

	p, ok := plugin.GetPlugin(task.Type)
	if !ok {
		return fmt.Errorf("%s.type: plugin '%s' not found", path, task.Type)
	}
	if effectiveCtx.connection == "local" {
		if task.DelegateTo != "" && task.DelegateTo != "localhost" && !strings.Contains(task.DelegateTo, "{{") {
			return fmt.Errorf("%s.delegate_to: connection: local may only delegate to localhost", path)
		}
		if effectiveCtx.becomeEnabled() {
			return fmt.Errorf("%s.become: connection: local does not support become; set become: false for this task", path)
		}
		if !plugin.SupportsLocalMode(p) {
			return fmt.Errorf("%s.connection: %s requires connection: ssh", path, task.Type)
		}
	}
	if err := p.Validate(task.Args); err != nil {
		return fmt.Errorf("%s.args (%s): %s", path, task.Type, redactDraftError(err.Error(), taskSecrets(*task)))
	}
	return nil
}

func taskSecrets(task Task) []string {
	secrets := plugin.SensitiveValues(task.Args)
	if task.BecomePassword != "" {
		secrets = append(secrets, task.BecomePassword)
	}
	return secrets
}

func redactDraftError(msg string, secrets []string) string {
	filtered := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if len(s) >= 4 {
			filtered = append(filtered, s)
		}
	}
	if len(filtered) == 0 {
		return msg
	}
	// 按长度降序替换，避免较短子串破坏长秘密的脱敏结果。
	slices.SortFunc(filtered, func(a, b string) int {
		return len(b) - len(a)
	})
	for _, s := range filtered {
		msg = strings.ReplaceAll(msg, s, "[REDACTED]")
	}
	return msg
}
