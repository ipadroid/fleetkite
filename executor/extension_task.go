package executor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func (tr *TaskRunner) executeExtension(ctx context.Context, client *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) actionExecution {
	if tr.extensions == nil {
		return actionExecution{engineError: fmt.Errorf("task %q: plugin resolver is not initialized", task.Name)}
	}
	selected, err := tr.extensions.Resolve(task.Type)
	if err != nil {
		failure := fmt.Errorf("task %q: %w", task.Name, err)
		tr.logger.Error(failure.Error())
		return actionExecution{engineError: failure}
	}
	variables, _ := vs.ActionVariables(tr.needsHostVars(task), false)
	args, err := renderExtensionValue(task.Args, variables)
	if err != nil {
		return actionExecution{engineError: err}
	}
	rendered, _ := args.(map[string]any)
	tr.logger.AddSecrets(tr.policy.SensitiveValues(rendered)...)
	tr.logger.AddSecrets(selected.Bundle.SensitiveArgs(rendered)...)
	input := extension.Invocation{Args: rendered, Check: tr.checkMode, Diff: tr.diffMode && (task.Diff == nil || *task.Diff)}
	prepared, err := selected.Prepare(input)
	if err != nil {
		return actionExecution{engineError: fmt.Errorf("invalid %s arguments: %s", task.Type, tr.logger.Redact(err.Error()))}
	}

	host, err := tr.prepareExtensionHost(ctx, server, task, variables, selected.Approval)
	if err != nil {
		return actionExecution{engineError: err}
	}
	host.check, host.diff = input.Check, input.Diff
	call := pluginInvocation{server: server, client: client, timeout: min(tr.actionTimeout(task), extension.MaxInvocationDuration)}
	return tr.invokePlugin(ctx, call, func(ctx context.Context, conn plugin.ServerConnection) actionExecution {
		host.conn = conn
		output, err := prepared.Execute(ctx, host)
		return tr.extensionResult(task.Type, selected.Bundle.Manifest.APIVersion, host, output, err)
	})
}

func (tr *TaskRunner) prepareExtensionHost(ctx context.Context, server config.Server, task config.Task, variables map[string]any, approval extension.Approval) (*extensionHost, error) {
	privilegeTask := task
	privilegeTask.Args = nil
	host := &extensionHost{
		become:        plugin.GetBecomeConfigFromArgs(tr.applyBecomeLogic(privilegeTask, variables)),
		security:      tr.config.Global.TransferSecurity,
		httpEndpoints: approval.HTTPEndpoints, commands: approval.CommandProfiles,
		redact:    tr.logger.Redact,
		resources: approval.ResourceScopes, grants: approval.Grants,
		log: func(level, message string) {
			if quiet, _ := ctx.Value(quietProgressKey{}).(bool); quiet {
				return
			}
			message = tr.logger.Redact(message)
			message = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) && r != '\t' {
					return ' '
				}
				return r
			}, message)
			switch level {
			case "debug":
				tr.logger.Debugf("  [%s] %s", task.Type, message)
			case "info":
				tr.logger.Infof("  [%s] %s", task.Type, message)
			case "warn":
				tr.logger.Warnf("  [%s] %s", task.Type, message)
			}
			tr.notifyHostProgress(server, ProgressEvent{TaskID: task.ExecutionID, Task: task.Name, Type: eventOutput, Status: level, Line: message})
		},
	}
	tr.logger.AddSecrets(host.become.Password)
	var effective *extension.BecomeIdentity
	if host.become.Enabled {
		effective = &extension.BecomeIdentity{Method: host.become.Method, User: host.become.User}
		password, err := util.Decrypt(host.become.Password, util.VaultPassword())
		if err != nil || strings.ContainsAny(password, "\x00\r\n") {
			return nil, fmt.Errorf("invalid plugin become password")
		}
		host.become.Password = password
		tr.logger.AddSecrets(password)
	}
	for _, endpoint := range host.httpEndpoints {
		tr.logger.AddSecrets(endpoint.URL)
	}
	for _, source := range host.resources.ArtifactSources {
		tr.logger.AddSecrets(source.URL)
	}
	for _, grant := range approval.TextRoots {
		if grant.Target == (extension.Target{Address: server.IP, Port: server.Port, User: server.User}) &&
			((grant.Become == nil && effective == nil) || (grant.Become != nil && effective != nil && *grant.Become == *effective)) {
			host.roots = grant.Roots
			break
		}
	}

	return host, nil
}

// extensionWriteError keeps cancellation identity across retry handling.
// Never derive this decision from a plugin-controlled message or Data field.
type extensionWriteError struct{ cause error }

func (e *extensionWriteError) Error() string { return e.cause.Error() }
func (e *extensionWriteError) Unwrap() error { return e.cause }

func (h *extensionHost) writeWarning() string {
	switch {
	case h.applied && h.writeUnconfirmed:
		return " (changes were applied before the error; another write outcome is unknown)"
	case h.applied:
		return " (changes were applied before the error)"
	case h.writeUnconfirmed:
		return " (write outcome is unknown)"
	default:
		return ""
	}
}

func (tr *TaskRunner) extensionResult(name, apiVersion string, host *extensionHost, output extension.Output, err error) actionExecution {
	result := plugin.Result{Status: plugin.StatusOk, Msg: tr.logger.Redact(output.Message), Data: output.Data}
	if result.Data == nil {
		result.Data = make(map[string]any)
	}
	if host.changed {
		result.Status = plugin.StatusChanged
		if host.check {
			result.Msg = "[check mode] " + result.Msg
		}
	} else if host.skipped {
		result.Status = plugin.StatusSkipped
		result.Msg = "[check mode] plugin write operation skipped: " + result.Msg
	}
	if apiVersion != extension.APIVersion && len(host.operations) > 0 {
		operations := make([]any, 0, len(host.operations))
		var skipped []string
		for _, operation := range host.operations {
			details := map[string]any{"capability": operation.Capability, "status": string(operation.Status)}
			if operation.Reason != "" {
				details["reason"] = operation.Reason
				if operation.Status == extension.OperationSkipped && len(skipped) < 6 {
					summary := operation.Capability + " (" + operation.Reason + ")"
					if !slices.Contains(skipped, summary) {
						skipped = append(skipped, summary)
					}
				}
			}
			operations = append(operations, details)
		}
		result.Data["host_operations"] = operations
		if host.check && host.changed && host.skipped {
			result.Msg += " (some operations were skipped in check mode)"
		}
		if h := strings.Join(skipped, ", "); h != "" {
			result.Msg += " [skipped: " + h + "]"
		}
	}
	if host.diffs.Len() != 0 {
		result.Data["diff"] = tr.logger.Redact(host.diffs.String())
	}
	out := actionExecution{result: result, writeWarning: host.writeWarning()}
	if err == nil {
		return out
	}
	out.result.Status = plugin.StatusFailed
	out.result.Msg = tr.logger.Redact(err.Error()) + out.writeWarning
	if errors.Is(err, extension.ErrUnsupported) && out.writeWarning == "" {
		out.result.Status = plugin.StatusSkipped
		return out
	}
	// Preserve cancellation identity without wrapping potentially sensitive
	// guest errors, and retain evidence of writes completed before cancellation.
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, cause) {
			out.engineError = fmt.Errorf("plugin %s: %w%s", name, cause, out.writeWarning)
			return out
		}
	}
	var scriptError *extension.ScriptError
	if errors.As(err, &scriptError) {
		out.taskError, out.changedOnError = err, host.changed
	} else {
		out.engineError = fmt.Errorf("plugin %s: %s", name, out.result.Msg)
	}
	return out
}

func renderExtensionValue(value any, variables map[string]any) (any, error) {
	switch v := value.(type) {
	case string:
		return util.RenderTypedTemplate(v, variables)
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			rendered, err := renderExtensionValue(item, variables)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			result[key] = rendered
		}
		return result, nil
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			rendered, err := renderExtensionValue(item, variables)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			result[i] = rendered
		}
		return result, nil
	default:
		return v, nil
	}
}
