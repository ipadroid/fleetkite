package executor

import (
	"context"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// executeTaskWithRetry executes a task with until/retries/delay retry logic
func (tr *TaskRunner) executeTaskWithRetryContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool) (*plugin.Result, error) {
	// Default values
	retries := task.Retries
	if retries <= 0 {
		retries = 3
	}
	delay := task.Delay
	if delay <= 0 {
		delay = 5
	}

	tr.logger.Debugf("  Task '%s': until loop enabled (retries=%d, delay=%d)", task.Name, retries, delay)

	var lastRes *plugin.Result
	for attempt := 1; attempt <= retries; attempt++ {
		tr.logger.Debugf("  Task '%s': attempt %d/%d", task.Name, attempt, retries)

		// Execute the task body
		res, err := tr.executeTaskBodyContext(ctx, sshClient, server, task, vs, notifiedHandlers)
		lastRes = res
		if err != nil {
			// If task execution failed, check if we should retry
			if attempt < retries {
				tr.logger.Warnf("  Task '%s' failed (attempt %d/%d), retrying in %d seconds...", task.Name, attempt, retries, delay)
				if err := waitContext(ctx, time.Duration(delay)*time.Second); err != nil {
					return lastRes, err
				}
				continue
			}
			return lastRes, err
		}

		if res != nil && res.Status == plugin.StatusSkipped {
			return res, nil
		}

		// Bind the current attempt without changing variables owned by other tasks.
		condVars := vs.GetAll()
		registerName := task.Register
		if registerName == "" {
			registerName = "result"
		}

		if res != nil {
			values := resultVariables(*res)
			for key, value := range values {
				condVars[key] = value
				condVars[registerName+"."+key] = value
			}
			condVars[registerName] = values
		}

		// Evaluate the until condition - it should be true to stop retrying
		untilMet, err := util.EvaluateCondition(task.Until, condVars)
		if err != nil {
			tr.logger.Warnf("  Task '%s': failed to evaluate until condition: %v", task.Name, err)
			return lastRes, fmt.Errorf("until: %w", err)
		}

		if untilMet {
			tr.logger.Debugf("  Task '%s': until condition met, task succeeded", task.Name)
			return lastRes, nil
		}

		// Until condition not met, retry if we have attempts left
		if attempt < retries {
			tr.logger.Warnf("  Task '%s': until condition not met (attempt %d/%d), retrying in %d seconds...", task.Name, attempt, retries, delay)
			if err := waitContext(ctx, time.Duration(delay)*time.Second); err != nil {
				return lastRes, err
			}
		}
	}

	// All retries exhausted
	err := fmt.Errorf("task '%s': until condition not met after %d attempts", task.Name, retries)
	lastRes.Status = plugin.StatusFailed
	lastRes.Msg = err.Error()
	if task.Register != "" {
		vs.Set(task.Register, resultVariables(*lastRes))
	}
	if task.IgnoreErrors {
		tr.logger.Warnf("  [warn] %s (ignored)", err)
		return lastRes, nil
	}
	return lastRes, err
}
