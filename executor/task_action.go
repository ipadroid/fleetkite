package executor

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// executeTaskBody handles the core execution logic for a task
// Keep infrastructure failures separate from action failures that a playbook
// may override through failed_when or ignore_errors.
type actionExecution struct {
	result         plugin.Result
	taskError      error
	engineError    error
	changedOnError bool
}

func (tr *TaskRunner) executeTaskBodyContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) (*plugin.Result, error) {
	mode := taskConnection(ctx, server, task)
	if managed, _ := ctx.Value(managedTransportKey{}).(bool); managed && mode == "ssh" && (sshClient == nil || !sshClient.IsAlive()) {
		client, err := tr.connPool.Acquire(ctx, server, tr.config.Global)
		if err != nil {
			return nil, &hostConnectionError{host: server.IP, err: err}
		}
		defer tr.connPool.Release(client)
		sshClient = client
	}
	external := extension.ValidID(task.Type)
	if mode == "local" && external {
		return nil, fmt.Errorf("external plugins require connection: ssh")
	}
	var action actionExecution
	diffMode := tr.diffMode && (task.Diff == nil || *task.Diff)
	if external {
		action = tr.executeExtension(ctx, sshClient, server, task, vs)
	} else {
		action = tr.executeBuiltinPlugin(ctx, sshClient, server, task, vs)
	}
	result, err := action.result, action.taskError
	if action.engineError != nil {
		if result.Status == "" {
			return nil, action.engineError
		}
		if diff, ok := result.Data["diff"].(string); ok {
			result.Data["diff"] = tr.logger.Redact(diff)
		}
		return &result, action.engineError
	}
	registerResult := func() {
		if task.Register == "" {
			return
		}
		vs.Set(task.Register, resultVariables(result))
	}
	if result.Status == plugin.StatusSkipped && (external || tr.checkMode) {
		if external && result.Data["host_operations"] != nil {
			tr.logger.Infof("  [skipped] %s: %s", task.Type, result.Msg)
		}
		registerResult()
		return &result, nil
	}

	// Display diff if diff mode is enabled and diff data exists
	if diffMode && result.Data != nil {
		if diffText, ok := result.Data["diff"].(string); ok && diffText != "" {
			tr.logger.Infof("--- %s diff ---\n%s", task.Name, diffText)
		}
	}

	registerResult()
	// Apply failed_when logic
	if task.FailedWhen != "" {
		failed, conditionErr := tr.evaluateResultCondition("failed_when", task.FailedWhen, result, vs)
		if conditionErr != nil {
			return &result, fmt.Errorf("failed_when: %w", conditionErr)
		}
		if failed {
			err = fmt.Errorf("failed_when condition met: %s", task.FailedWhen)
			result.Status = plugin.StatusFailed
		} else {
			err = nil
			if result.Status == plugin.StatusFailed {
				result.Status = plugin.StatusOk
				if action.changedOnError {
					result.Status = plugin.StatusChanged
				}
			}
		}
	}

	// Apply changed_when logic (independent of failed_when)
	if task.ChangedWhen != "" && err == nil {
		changed, conditionErr := tr.evaluateResultCondition("changed_when", task.ChangedWhen, result, vs)
		if conditionErr != nil {
			return &result, fmt.Errorf("changed_when: %w", conditionErr)
		}
		if changed {
			result.Status = plugin.StatusChanged
			tr.logger.Debugf("    changed_when condition met, status set to changed")
		} else {
			result.Status = plugin.StatusOk
		}
	}

	// Refresh registered values with the final task state.
	registerResult()

	// Handle errors
	if err != nil {
		result.Msg = tr.logger.Redact(result.Msg)
		if result.Msg != "" {
			tr.logger.Warnf("  [failed] %s: %s", task.Type, result.Msg)
		}
		if task.IgnoreErrors {
			// Log with result status and message
			tr.logger.Warnf("  [warn] %s: %s (ignored)", task.Type, err.Error())
			return &result, nil
		}
		return &result, fmt.Errorf("task %q failed: %s", task.Name, tr.logger.Redact(err.Error()))
	}

	result.Msg = tr.logger.Redact(result.Msg)
	if diff, ok := result.Data["diff"].(string); ok {
		result.Data["diff"] = tr.logger.Redact(diff)
	}

	if result.Status == plugin.StatusOk || result.Status == plugin.StatusChanged {
		tr.logger.Infof("  [%s] %s: %s", result.Status, task.Type, result.Msg)
	}
	return &result, nil
}

func resultVariables(result plugin.Result) map[string]any {
	values := map[string]any{"msg": result.Msg}
	for key, value := range result.Data {
		values[key] = value
	}
	values["status"] = result.Status
	if result.Status == plugin.StatusSkipped {
		values["skipped"] = true
	}
	return values
}

func localPluginSupported(name string) bool {
	switch name {
	case "setup", "shell", "assert", "debug", "fail", "set_fact", "http", "file", "stat", "template", "lineinfile", "wait_for", "get_url", "unarchive":
		return true
	}
	return false
}

func (tr *TaskRunner) executeBuiltinPlugin(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) actionExecution {
	p, ok := plugin.GetPlugin(task.Type)
	if !ok {
		return actionExecution{engineError: fmt.Errorf("task '%s': plugin '%s' not found", task.Name, task.Type)}
	}

	// Create context and pass timeout, variables, check mode and diff mode
	timeout := tr.actionTimeout(task)
	ctx = context.WithValue(ctx, plugin.ContextKeyTimeout, timeout)
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)
	ctx = context.WithValue(ctx, plugin.ContextKeySSHUser, server.User)
	ctx = context.WithValue(ctx, plugin.ContextKeyWorkspace, tr.config.BaseDir)
	ctx = context.WithValue(ctx, plugin.ContextKeyCheckMode, tr.checkMode)
	ctx = context.WithValue(ctx, plugin.ContextKeyDiffMode, tr.diffMode && (task.Diff == nil || *task.Diff))
	ctx = context.WithValue(ctx, plugin.ContextKeyTransferSecurity, tr.config.Global.TransferSecurity)

	// Render Args before execution
	variables := vs.GetAll()
	binding, _ := ctx.Value(dictionaryLoopSourceKey{}).(*dictionaryBinding)
	renderVars := variables
	if task.Type == "debug" {
		// Redact before substitution, including values copied into register.
		renderVars = vs.GetAllForLogging()
		if binding != nil {
			binding.maskDebugItem(renderVars)
		}
		ctx = context.WithValue(ctx, plugin.ContextKeyLoggingVars, plugin.LoggingVariables(renderVars))
	}
	renderedArgs := tr.applyBecomeLogic(task, renderVars)
	tr.logger.AddSecrets(plugin.SensitiveValues(renderedArgs)...)
	if binding != nil {
		source := map[string]any{binding.key: binding.value}
		// Scan the original dictionary entry instead of treating the generated item.key as a credential.
		variables["item"] = source
		if binding.indexed {
			variables["value"] = source
		}
	}
	tr.logger.AddSecrets(plugin.SensitiveValues(variables)...)

	if tr.checkMode && !plugin.SupportsCheckMode(p) {
		tr.logger.Infof("  [skipped] %s: [check mode] plugin does not support safe prediction", task.Type)
		return actionExecution{result: plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] plugin does not support safe prediction"}}
	}
	if err := ctx.Err(); err != nil {
		return actionExecution{engineError: err}
	}
	taskCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	base := task.SourceDir
	if base == "" {
		base = tr.config.BaseDir
	}
	var conn plugin.ServerConnection
	if taskConnection(ctx, server, task) == "local" {
		if plugin.GetBecomeConfigFromArgs(renderedArgs).Enabled {
			return actionExecution{engineError: fmt.Errorf("connection: local does not support become; set become: false for this task")}
		}
		if !localPluginSupported(task.Type) {
			return actionExecution{engineError: fmt.Errorf("%s requires connection: ssh", task.Type)}
		}
		taskCtx = plugin.WithLocalConnection(taskCtx, base)
		conn = plugin.LocalConnection{Directory: base}
	} else {
		var release func()
		conn, release = taskSSHConnection(taskCtx, sshClient)
		defer release()
	}

	localKey := ""
	switch task.Type {
	case "template":
		localKey = "src"
	case "transfer_file":
		localKey = "local_path"
	case "unarchive":
		if remote, _ := config.GetBoolArg(renderedArgs, "remote_src", false); !remote {
			localKey = "src"
		}
	}
	if value, ok := renderedArgs[localKey].(string); localKey != "" && ok && value != "" {
		localPath, err := util.ResolveLocalPath(value, base)
		if err != nil {
			return actionExecution{engineError: fmt.Errorf("%s.%s: %w", task.Type, localKey, err)}
		}
		renderedArgs[localKey] = localPath
	}
	if err := p.Validate(renderedArgs); err != nil {
		return actionExecution{engineError: fmt.Errorf("invalid %s arguments: %w", task.Type, err)}
	}
	result, err := p.Execute(taskCtx, conn, renderedArgs)
	if taskCtx.Err() != nil {
		return actionExecution{engineError: taskCtx.Err()}
	}

	return actionExecution{result: result, taskError: err}
}

// Retire a canceled transport before another attempt can lease it from the pool.
func taskSSHConnection(ctx context.Context, client *util.SSHClient) (plugin.ServerConnection, func()) {
	conn, release := plugin.ContextConnection(ctx, plugin.NewSSHAdapter(client))
	return conn, func() {
		if ctx.Err() != nil && client != nil {
			_ = client.Close()
		}
		release()
	}
}

// A dictionary loop synthesizes a key/value pair. "key" names the source
// field, while the sensitivity of "value" depends on that original name.
func (binding *dictionaryBinding) maskDebugItem(values map[string]any) {
	restore := func(entry any) {
		pair, ok := entry.(map[string]any)
		if !ok {
			return
		}
		pair["key"] = binding.key
		if plugin.IsSensitiveKey(binding.key) {
			pair["value"] = "***MASKED***"
		}
	}
	if binding.indexed {
		item, _ := values["item"].(map[string]any)
		restore(item["value"])
		restore(values["value"])
	} else {
		restore(values["item"])
	}
}
