package executor

import (
	"errors"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// conditionEvalError 表示条件表达式求值失败，属于确定性错误：
// 不应被 ignore_errors 忽略，也不应在重试循环中重放可能已产生副作用的动作。
type conditionEvalError struct {
	kind string
	err  error
}

func (e *conditionEvalError) Error() string {
	return fmt.Sprintf("%s: %s", e.kind, e.err.Error())
}

func (e *conditionEvalError) Unwrap() error {
	return e.err
}

// Keep infrastructure failures separate from action failures that a playbook
// may override through failed_when or ignore_errors.
type actionExecution struct {
	result         plugin.Result
	taskError      error
	engineError    error
	changedOnError bool
	writeWarning   string // set by the host, never inferred from guest output
}

func (tr *TaskRunner) evaluateAttempt(task config.Task, vs *plugin.VariableStore, action actionExecution, external bool) (*plugin.Result, error) {
	result := &action.result
	registerResult := func() {
		if task.Register == "" {
			return
		}
		vs.Set(task.Register, resultVariables(*result))
	}
	// An outer retry must not turn an error after a write into another
	// invocation, even if the task normally overrides script failures.
	if task.Until != "" && action.writeWarning != "" && action.taskError != nil {
		action.engineError = fmt.Errorf("plugin %s: %s", task.Type, result.Msg)
	}
	if action.engineError != nil {
		if action.writeWarning != "" {
			action.engineError = &extensionWriteError{action.engineError}
		}
		if result.Status == "" {
			return nil, action.engineError
		}
		result.Status = plugin.StatusFailed
		if result.Msg == "" {
			result.Msg = action.engineError.Error()
		}
		result.Msg = tr.logger.Redact(result.Msg)
		if diff, ok := result.Data["diff"].(string); ok {
			result.Data["diff"] = tr.logger.Redact(diff)
		}
		if task.Until != "" {
			registerResult()
		}
		return result, action.engineError
	}
	if result.Status == plugin.StatusSkipped && (external || tr.checkMode) {
		if external && result.Data["host_operations"] != nil {
			tr.logger.Infof("  [skipped] %s: %s", task.Type, result.Msg)
		}
		registerResult()
		return result, nil
	}

	// Display diff if diff mode is enabled and diff data exists
	if tr.diffMode && (task.Diff == nil || *task.Diff) && result.Data != nil {
		if diffText, ok := result.Data["diff"].(string); ok && diffText != "" {
			tr.logger.Infof("--- %s diff ---\n%s", task.Name, diffText)
		}
	}

	registerResult()
	if err := tr.applyResultConditions(task, vs, &action); err != nil {
		result.Status = plugin.StatusFailed
		result.Msg = tr.logger.Redact(err.Error())
		registerResult()
		if result.Msg != "" {
			tr.logger.Warnf("  [failed] %s: %s", task.Type, result.Msg)
		}
		return result, err
	}
	err := action.taskError
	if err != nil && task.Until != "" && action.writeWarning != "" {
		// A successful call can still be rejected by failed_when.
		result.Msg = tr.logger.Redact(err.Error()) + action.writeWarning
		registerResult()
		return result, &extensionWriteError{errors.New(result.Msg)}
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
			return result, nil
		}
		return result, fmt.Errorf("task %q failed: %s", task.Name, tr.logger.Redact(err.Error()))
	}

	result.Msg = tr.logger.Redact(result.Msg)
	if diff, ok := result.Data["diff"].(string); ok {
		result.Data["diff"] = tr.logger.Redact(diff)
	}

	if result.Status == plugin.StatusOk || result.Status == plugin.StatusChanged {
		tr.logger.Infof("  [%s] %s: %s", result.Status, task.Type, result.Msg)
	}
	return result, nil
}

func resultVariables(result plugin.Result) map[string]any {
	values := map[string]any{"msg": result.Msg}
	for key, value := range result.Data {
		values[key] = value
	}
	// A plugin may also include its original message in Data (e.g. debug).
	// Do not let that hide a later condition failure in the register.
	if result.Status == plugin.StatusFailed && result.Msg != "" {
		values["msg"] = result.Msg
	}
	values["status"] = result.Status
	if result.Status == plugin.StatusSkipped {
		values["skipped"] = true
	}
	return values
}

func (tr *TaskRunner) applyResultConditions(task config.Task, vs *plugin.VariableStore, action *actionExecution) error {
	result := &action.result
	// Apply failed_when logic
	if task.FailedWhen != "" {
		failed, conditionErr := tr.evaluateResultCondition("failed_when", task.FailedWhen, *result, vs)
		if conditionErr != nil {
			return &conditionEvalError{kind: "failed_when", err: conditionErr}
		}
		if failed {
			action.taskError = fmt.Errorf("failed_when condition met: %s", task.FailedWhen)
			result.Status = plugin.StatusFailed
		} else {
			action.taskError = nil
			if result.Status == plugin.StatusFailed {
				result.Status = plugin.StatusOk
				if action.changedOnError {
					result.Status = plugin.StatusChanged
				}
			}
		}
	}

	// Apply changed_when logic (independent of failed_when)
	if task.ChangedWhen != "" && action.taskError == nil {
		changed, conditionErr := tr.evaluateResultCondition("changed_when", task.ChangedWhen, *result, vs)
		if conditionErr != nil {
			return &conditionEvalError{kind: "changed_when", err: conditionErr}
		}
		if changed {
			result.Status = plugin.StatusChanged
			tr.logger.Debugf("    changed_when condition met, status set to changed")
		} else {
			result.Status = plugin.StatusOk
		}
	}

	return nil
}
