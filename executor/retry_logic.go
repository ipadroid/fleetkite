package executor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func terminalAttemptError(err error) bool {
	var args *argumentError
	var condition *conditionEvalError
	var write *actionWriteError
	return errors.As(err, &args) || errors.As(err, &condition) || errors.As(err, &write)
}

// runAttempts owns retry timing and until evaluation. The callback must release
// all attempt-scoped resources before returning, including on a retryable error.
func runAttempts(ctx context.Context, task config.Task, vs *plugin.VariableStore, log *logger.Logger, attempt func(*plugin.WriteOutcome) (*plugin.Result, error)) (final *plugin.Result, failure error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if task.Until == "" {
		return attempt(&plugin.WriteOutcome{})
	}
	// Attempts publish a temporary register for condition evaluation. If
	// cancellation interrupts the delay or a later attempt has no result,
	// restore the original binding instead of exposing a prior success.
	if task.Register != "" {
		restore := vs.Preserve(task.Register)
		defer func() {
			if failure != nil && (ctx.Err() != nil || final == nil) {
				restore()
			}
		}()
	}
	retries, delay := task.Retries, task.Delay
	if retries <= 0 {
		retries = 3
	}
	if delay <= 0 {
		delay = 5
	}
	log.Debugf("  Task '%s': until loop enabled (retries=%d, delay=%d)", task.Name, retries, delay)
	for n := 1; ; n++ {
		log.Debugf("  Task '%s': attempt %d/%d", task.Name, n, retries)
		var writes plugin.WriteOutcome
		result, err := attempt(&writes)
		if ctx.Err() != nil && err == nil {
			return result, ctx.Err()
		}
		if err != nil {
			if ctx.Err() != nil || writes.Applied || writes.Unconfirmed || terminalAttemptError(err) || n == retries {
				return result, err
			}
			log.Warnf("  Task '%s' failed (attempt %d/%d), retrying in %d seconds...", task.Name, n, retries, delay)
		} else {
			if result == nil {
				return nil, fmt.Errorf("task %q returned no result", task.Name)
			}
			if result.Status == plugin.StatusSkipped {
				return result, nil
			}
			met, err := evaluateUntil(task, vs, *result)
			if err != nil {
				condErr := &conditionEvalError{kind: "until", err: err}
				result.Status = plugin.StatusFailed
				result.Msg = log.Redact(condErr.Error())
				if task.Register != "" {
					vs.Set(task.Register, resultVariables(*result))
				}
				return result, condErr
			}
			if met {
				log.Debugf("  Task '%s': until condition met, task succeeded", task.Name)
				return result, nil
			}
			// The plugin may have handled a non-2xx response successfully.
			// Honor a satisfied condition, but never replay an uncertain write.
			if writes.Unconfirmed {
				result.Status = plugin.StatusFailed
				result.Msg = log.Redact(fmt.Sprintf("task %q: until condition not met, refusing to retry%s", task.Name, writeWarning(writes)))
				if task.Register != "" {
					vs.Set(task.Register, resultVariables(*result))
				}
				return result, &actionWriteError{errors.New(result.Msg)}
			}
			if n == retries {
				return exhaustedResult(task, vs, log, result, retries)
			}
			log.Warnf("  Task '%s': until condition not met (attempt %d/%d), retrying in %d seconds...", task.Name, n, retries, delay)
		}
		if err := waitContext(ctx, time.Duration(delay)*time.Second); err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
	}
}

func evaluateUntil(task config.Task, vs *plugin.VariableStore, result plugin.Result) (bool, error) {
	// Overlay the attempt without replacing the surrounding loop's bindings.
	vars := vs.VariablesForCEL(task.Until)
	name := task.Register
	if name == "" {
		name = "result"
	}
	values := resultVariables(result)
	for key, value := range values {
		vars[key] = value
		vars[name+"."+key] = value
	}
	vars[name] = values
	return util.EvaluateCondition(task.Until, vars)
}

func exhaustedResult(task config.Task, vs *plugin.VariableStore, log *logger.Logger, result *plugin.Result, attempts int) (*plugin.Result, error) {
	err := fmt.Errorf("task '%s': until condition not met after %d attempts", task.Name, attempts)
	result.Status = plugin.StatusFailed
	result.Msg = err.Error()
	if task.Register != "" {
		vs.Set(task.Register, resultVariables(*result))
	}
	if task.IgnoreErrors {
		log.Warnf("  [warn] %s (ignored)", err)
		return result, nil
	}
	return result, err
}
