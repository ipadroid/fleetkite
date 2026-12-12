package executor

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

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
