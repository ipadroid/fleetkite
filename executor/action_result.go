package executor

import (
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// Keep infrastructure failures separate from action failures that a playbook
// may override through failed_when or ignore_errors.
type actionExecution struct {
	result         plugin.Result
	taskError      error
	engineError    error
	changedOnError bool
}

func (tr *TaskRunner) evaluateAttempt(task config.Task, vs *plugin.VariableStore, action actionExecution, external bool) (*plugin.Result, error) {
	result := &action.result
	if action.engineError != nil {
		if result.Status == "" {
			return nil, action.engineError
		}
		if diff, ok := result.Data["diff"].(string); ok {
			result.Data["diff"] = tr.logger.Redact(diff)
		}
		return result, action.engineError
	}
	registerResult := func() {
		if task.Register == "" {
			return
		}
		vs.Set(task.Register, resultVariables(*result))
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
		return result, err
	}
	err := action.taskError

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
			return fmt.Errorf("failed_when: %w", conditionErr)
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
			return fmt.Errorf("changed_when: %w", conditionErr)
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
