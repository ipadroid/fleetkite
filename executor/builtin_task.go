package executor

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func (tr *TaskRunner) executeBuiltinPlugin(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) actionExecution {
	p, ok := tr.builtins[task.Type]
	if tr.builtins == nil {
		// Standalone actions have no enclosing Run.
		p, ok = plugin.GetPlugin(task.Type)
	}
	if !ok {
		return actionExecution{engineError: fmt.Errorf("task '%s': plugin '%s' not found", task.Name, task.Type)}
	}

	ctx, renderedArgs := tr.prepareBuiltinArgs(ctx, task, vs)
	if tr.checkMode && !plugin.SupportsCheckMode(p) {
		tr.logger.Infof("  [skipped] %s: [check mode] plugin does not support safe prediction", task.Type)
		return actionExecution{result: plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] plugin does not support safe prediction"}}
	}
	if err := ctx.Err(); err != nil {
		return actionExecution{engineError: err}
	}
	base := task.SourceDir
	if base == "" {
		base = tr.config.BaseDir
	}
	call := pluginInvocation{server: server, client: sshClient, timeout: tr.actionTimeout(task)}
	if taskConnection(ctx, server, task) == "local" {
		if plugin.GetBecomeConfigFromArgs(renderedArgs).Enabled {
			return actionExecution{engineError: fmt.Errorf("connection: local does not support become; set become: false for this task")}
		}
		if !plugin.SupportsLocalMode(p) {
			return actionExecution{engineError: fmt.Errorf("%s requires connection: ssh", task.Type)}
		}
		call.local = &plugin.LocalConnection{Directory: base}
	}
	if err := resolveBuiltinSource(task.Type, renderedArgs, base); err != nil {
		return actionExecution{engineError: err}
	}
	if err := p.Validate(renderedArgs); err != nil {
		return actionExecution{engineError: fmt.Errorf("invalid %s arguments: %w", task.Type, err)}
	}
	return tr.invokePlugin(ctx, call, func(ctx context.Context, conn plugin.ServerConnection) actionExecution {
		if aware, ok := p.(plugin.WriteAwarePlugin); ok {
			result, writes, err := aware.ExecuteWithWriteOutcome(ctx, conn, renderedArgs)
			return actionExecution{result: result, taskError: err, writes: writes}
		}
		result, err := p.Execute(ctx, conn, renderedArgs)
		return actionExecution{result: result, taskError: err}
	})
}

func (tr *TaskRunner) prepareBuiltinArgs(ctx context.Context, task config.Task, vs *plugin.VariableStore) (context.Context, map[string]any) {
	ctx = context.WithValue(ctx, plugin.ContextKeyVars, vs)
	ctx = context.WithValue(ctx, plugin.ContextKeyWorkspace, tr.config.BaseDir)
	ctx = context.WithValue(ctx, plugin.ContextKeyDiffMode, tr.diffMode && (task.Diff == nil || *task.Diff))
	ctx = context.WithValue(ctx, plugin.ContextKeyTransferSecurity, tr.config.Global.TransferSecurity)

	// Render Args before execution
	variables, logging := tr.actionVariables(task, vs, task.Type == "debug")
	binding, _ := ctx.Value(dictionaryLoopSourceKey{}).(*dictionaryBinding)
	renderVars := variables
	if task.Type == "debug" {
		// Redact before substitution, including values copied into register.
		renderVars = logging
		if binding != nil {
			binding.maskDebugItem(renderVars, tr.policy)
		}
	}
	renderedArgs := tr.applyBecomeLogic(task, renderVars)
	if logging != nil {
		// debug does a second lookup after interpolation. A rendered name or
		// message can introduce hostvars, or request a dump of the whole store.
		msg, _ := renderedArgs["msg"].(string)
		name, _ := renderedArgs["var"].(string)
		if (msg == "" && name == "") || strings.Contains(msg, "hostvars") || strings.Contains(name, "hostvars") {
			if _, included := logging["hostvars"]; !included || vs.HostVarsPlanIsSubset(tr.actionHostVarsInputs(task)...) {
				logging = vs.GetAllForLogging()
				if binding != nil {
					binding.maskDebugItem(logging, tr.policy)
				}
			}
		}
		ctx = context.WithValue(ctx, plugin.ContextKeyLoggingVars, plugin.LoggingVariables(logging))
	}
	tr.logger.AddSecrets(tr.policy.SensitiveValues(renderedArgs)...)
	if binding != nil {
		source := map[string]any{binding.key: binding.value}
		// Scan the original dictionary entry instead of treating the generated item.key as a credential.
		variables["item"] = source
		if binding.indexed {
			variables["value"] = source
		}
	}
	tr.logger.AddSecrets(tr.policy.SensitiveValues(variables)...)

	return ctx, renderedArgs
}

// This only controls argument preparation. A plugin reading its store
// directly still gets the complete inventory, as do conditions and templates.
func (tr *TaskRunner) needsHostVars(task config.Task) bool {
	if referencesHostVars(task.Args) {
		return true
	}
	global := tr.config.Global
	for _, value := range []string{task.BecomeMethod, task.BecomeUser, task.BecomePassword, global.BecomeMethod, global.BecomeUser, global.BecomePassword} {
		if strings.Contains(value, "hostvars") {
			return true
		}
	}
	return false
}

func referencesHostVars(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, "hostvars")
	case map[string]any:
		for _, item := range v {
			if referencesHostVars(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if referencesHostVars(item) {
				return true
			}
		}
	}
	return false
}

func resolveBuiltinSource(name string, renderedArgs map[string]any, base string) error {
	localKey := ""
	switch name {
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
			return fmt.Errorf("%s.%s: %w", name, localKey, err)
		}
		renderedArgs[localKey] = localPath
	}
	return nil
}

// A dictionary loop synthesizes a key/value pair. "key" names the source
// field, while the sensitivity of "value" depends on that original name.
func (binding *dictionaryBinding) maskDebugItem(values map[string]any, policy *plugin.SensitivePolicy) {
	restore := func(entry any) {
		pair, ok := entry.(map[string]any)
		if !ok {
			return
		}
		pair["key"] = binding.key
		if policy.IsSensitiveKey(binding.key) {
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
