package executor

import (
	"fmt"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// Conditions fail closed: malformed expressions must never authorize a task.
func (tr *TaskRunner) evaluateWhenConditions(when interface{}, vs *plugin.VariableStore) (bool, error) {
	switch value := when.(type) {
	case nil:
		return true, nil
	case bool:
		return value, nil
	case string:
		return util.EvaluateCondition(value, vs.VariablesForCEL(value))
	case []string:
		for _, condition := range value {
			ok, err := util.EvaluateCondition(condition, vs.VariablesForCEL(condition))
			if err != nil || !ok {
				return ok, err
			}
		}
		return true, nil
	case []interface{}:
		for _, condition := range value {
			ok, err := tr.evaluateWhenConditions(condition, vs)
			if err != nil || !ok {
				return ok, err
			}
		}
		return true, nil
	default:
		return false, fmt.Errorf("unsupported when condition type %T", when)
	}
}

func (tr *TaskRunner) evaluateResultCondition(kind, condition string, result plugin.Result, vs *plugin.VariableStore) (bool, error) {
	// Make result available in variables for evaluation
	vars := vs.VariablesForCEL(condition)

	// Create result map with status, msg, data
	resultMap := map[string]interface{}{
		"status": result.Status,
		"msg":    result.Msg,
		"data":   result.Data,
	}

	// Add result fields as top-level variables for CEL expressions
	// CEL doesn't support map field access like result.rc, so we flatten
	// This allows expressions like: rc != 0, stdout != '', etc.
	for k, v := range result.Data {
		// Use prefix "result_" to avoid conflicts with existing variable names
		vars["result_"+k] = v
		resultMap[k] = v
	}
	// Also add status and msg
	vars["result_status"] = result.Status
	vars["result_msg"] = result.Msg

	// Keep the full result map as well for expressions that use result directly
	vars["result"] = resultMap

	// Evaluate the condition
	matched, err := util.EvaluateCondition(condition, vars)
	if err != nil {
		tr.logger.Warnf("  %s evaluation error: %v", kind, err)
		return false, err
	}

	return matched, nil
}
