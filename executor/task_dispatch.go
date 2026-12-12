package executor

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func (tr *TaskRunner) selectedChild(ctx context.Context, child config.Task, parent []string) (config.Task, bool) {
	if phase, _ := ctx.Value(compensationPhaseKey{}).(string); phase != "" {
		return child, true
	}
	child = config.InheritTags(child, parent)
	return child, tr.taskTags.Visit(child)
}

type connectionModeKey struct{}
type managedTransportKey struct{}

func taskConnection(ctx context.Context, server config.Server, task config.Task) string {
	parent, _ := ctx.Value(connectionModeKey{}).(string)
	return config.ConnectionMode(task.Connection, config.ConnectionMode(parent, server.Connection))
}

type dictionaryLoopSourceKey struct{}

// Returns the error from block execution, or nil if rescue succeeded
func (tr *TaskRunner) executeBlockContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool) error {
	tr.logger.Debugf("  Block '%s': starting block execution", task.Name)

	var blockErr error
	runChild := func(child config.Task) error {
		inheritTaskDefaults(&child, task)
		return tr.executeTaskWithProgress(ctx, sshClient, server, child, vs, notifiedHandlers)
	}

	// 1. Execute tasks in the block
	if len(task.Block) > 0 {
		tr.logger.Debugf("  Block '%s': executing main block (%d tasks)", task.Name, len(task.Block))
		for _, blockTask := range task.Block {
			blockTask, selected := tr.selectedChild(ctx, blockTask, task.Tags)
			if !selected {
				continue
			}
			if err := runChild(blockTask); err != nil {
				blockErr = err
				tr.logger.Warnf("  Block '%s': task '%s' failed: %v", task.Name, blockTask.Name, err)
				break
			}
		}
	}

	// 2. If block failed and rescue is defined, execute rescue
	if blockErr != nil && len(task.Rescue) > 0 {
		tr.logger.Debugf("  Block '%s': main block failed, executing rescue (%d tasks)", task.Name, len(task.Rescue))
		rescued := false
		for _, rescueTask := range task.Rescue {
			rescueTask, selected := tr.selectedChild(ctx, rescueTask, task.Tags)
			if !selected {
				continue
			}
			if err := runChild(rescueTask); err != nil {
				tr.logger.Warnf("  Block '%s': rescue task '%s' failed: %v", task.Name, rescueTask.Name, err)
				blockErr = fmt.Errorf("block failed: %v; rescue task '%s' also failed: %w", blockErr, rescueTask.Name, err)
				rescued = false
				break
			}
			rescued = true
		}
		if rescued {
			blockErr = nil
		}
	}

	// 3. Always execute always block (regardless of success or failure)
	if len(task.Always) > 0 {
		tr.logger.Debugf("  Block '%s': executing always block (%d tasks)", task.Name, len(task.Always))
		for _, alwaysTask := range task.Always {
			alwaysTask, selected := tr.selectedChild(ctx, alwaysTask, task.Tags)
			if !selected {
				continue
			}
			if err := runChild(alwaysTask); err != nil {
				tr.logger.Warnf("  Block '%s': always task '%s' failed: %v", task.Name, alwaysTask.Name, err)
				// Always tasks failing doesn't override block error unless block succeeded
				if blockErr == nil {
					blockErr = fmt.Errorf("always task '%s' failed: %w", alwaysTask.Name, err)
				}
			}
		}
	}

	if blockErr == nil {
		tr.logger.Debugf("  Block '%s': completed successfully", task.Name)
	} else {
		tr.logger.Debugf("  Block '%s': completed with error: %v", task.Name, blockErr)
	}

	return blockErr
}

// executeTask executes a single task on a server
func (tr *TaskRunner) executeTaskContext(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool) (*plugin.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := task.ValidateExecutionControls(); err != nil {
		return nil, err
	}
	if err := config.ValidateConnection(task.Connection); err != nil {
		return nil, fmt.Errorf("task %q: %w", task.Name, err)
	}
	mode := taskConnection(ctx, server, task)
	ctx = context.WithValue(ctx, connectionModeKey{}, mode)
	if task.NoLog {
		// Suppress all nested execution logs, not just the final result.
		child := *tr
		child.logger = tr.logger.WithoutOutput()
		child.diffMode = false
		child.progressEventCb = nil
		child.counts = nil
		ctx = context.WithValue(ctx, quietProgressKey{}, true)
		task.NoLog = false
		hideDiff := false
		task.Diff = &hideDiff
		res, err := child.executeTaskContext(ctx, sshClient, server, task, vs, notifiedHandlers)
		if err != nil {
			return nil, fmt.Errorf("task failed (output hidden by no_log)")
		}
		if res != nil {
			return &plugin.Result{Status: res.Status, Msg: "output hidden by no_log"}, nil
		}
		return res, nil
	}
	if participant, ok := ctx.Value(onceParticipantKey{}).(onceParticipant); task.RunOnce && ok {
		return tr.runOnce(ctx, participant, server, task, vs, func() (*plugin.Result, error) {
			return tr.executeTaskControls(ctx, sshClient, server, task, vs, notifiedHandlers)
		})
	}
	return tr.executeTaskControls(ctx, sshClient, server, task, vs, notifiedHandlers)
}

func (tr *TaskRunner) executeTaskControls(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool) (*plugin.Result, error) {
	if task.Loop != nil {
		result, registered, err := tr.executeLoop(ctx, sshClient, server, task, vs, notifiedHandlers)
		if registered != nil {
			vs.Set(task.Register, registered)
		}
		return result, err
	}
	run, err := tr.evaluateWhenConditions(task.When, vs)
	if err != nil {
		return nil, fmt.Errorf("when: %w", err)
	}
	if !run {
		result := &plugin.Result{Status: plugin.StatusSkipped}
		if task.Register != "" {
			vs.Set(task.Register, resultVariables(*result))
		}
		return result, nil
	}
	return tr.executeTaskUnit(ctx, sshClient, server, task, vs, notifiedHandlers, -1)
}

func (tr *TaskRunner) executeTaskUnit(ctx context.Context, client *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, handlers map[string]bool, loopIndex int) (*plugin.Result, error) {
	switch {
	case len(task.Block) > 0:
		return nil, tr.executeBlockContext(ctx, client, server, task, vs, handlers)
	case task.Type == "include_vars":
		return nil, tr.executeIncludeVars(task, vs)
	case task.Type == "include_tasks":
		return nil, tr.executeIncludeTasksContext(ctx, client, server, task, vs, handlers, loopIndex)
	case task.Type == "include_role" && task.Async > 0:
		return nil, fmt.Errorf("include_role does not support async")
	case task.Type == "include_role":
		err := tr.executeIncludeRoleContext(ctx, client, server, task, vs, handlers, loopIndex)
		if err != nil && task.IgnoreErrors && ctx.Err() == nil {
			tr.logger.Warnf("  [warn] %s: %s (ignored)", task.Type, err.Error())
			return nil, nil
		}
		return nil, err
	}
	if task.DelegateTo != "" {
		task.DelegateTo = plugin.RenderString(task.DelegateTo, vs.GetAll())
		if task.Connection != "local" {
			ctx = context.WithValue(ctx, connectionModeKey{}, "ssh")
			return tr.executeDelegateToContext(ctx, task, vs, handlers)
		}
		if task.DelegateTo != "localhost" {
			return nil, fmt.Errorf("connection: local may only delegate to localhost")
		}
	}
	return tr.executeTaskAction(ctx, client, server, task, vs, handlers)
}

func (tr *TaskRunner) executeTaskAction(ctx context.Context, client *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, handlers map[string]bool) (*plugin.Result, error) {
	if task.Async > 0 {
		return tr.executeAsyncAction(ctx, client, server, task, vs)
	}
	execute := tr.executeTaskBodyContext
	if task.Until != "" {
		execute = tr.executeTaskWithRetryContext
	}
	result, err := execute(ctx, client, server, task, vs)
	// Attempts expose their register to until, but only the final successful
	// outcome can publish facts and notify handlers.
	if err != nil || result == nil || result.Status == plugin.StatusFailed {
		return result, err
	}
	if quiet, _ := ctx.Value(quietProgressKey{}).(bool); !quiet {
		tr.saveFacts(server, task, *result, vs)
	}
	if result.Status == plugin.StatusChanged && handlers != nil {
		for _, name := range task.Notify {
			handlers[name] = true
			tr.logger.Debugf("    NOTIFIED handler: %s", name)
		}
	}
	return result, nil
}

func identifyTasks(tasks []config.Task, prefix string) []config.Task {
	out := append([]config.Task(nil), tasks...)
	for i := range out {
		out[i].ExecutionID = fmt.Sprintf("%s/%d", prefix, i)
		out[i].Block = identifyTasks(out[i].Block, out[i].ExecutionID+"/block")
		out[i].Rescue = identifyTasks(out[i].Rescue, out[i].ExecutionID+"/rescue")
		out[i].Always = identifyTasks(out[i].Always, out[i].ExecutionID+"/always")
		out[i].Compensate = identifyTasks(out[i].Compensate, out[i].ExecutionID+"/compensate")
	}
	return out
}
