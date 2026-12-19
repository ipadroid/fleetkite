package executor

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// Each attempt may update register for condition evaluation. Only a final
// successful result can publish facts or schedule handlers.
func (tr *TaskRunner) executeTaskAction(ctx context.Context, client *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, handlers map[string]bool) (*plugin.Result, error) {
	if task.Async > 0 {
		return tr.monitor.attempt(false, func() (*plugin.Result, error) {
			return tr.executeAsyncAction(ctx, client, server, task, vs)
		})
	}
	external := extension.ValidID(task.Type)
	retry := false
	result, err := runAttempts(ctx, task, vs, tr.logger, func(writes *plugin.WriteOutcome) (*plugin.Result, error) {
		return tr.monitor.attempt(retry, func() (*plugin.Result, error) {
			retry = true
			action := tr.dispatchAction(ctx, client, server, task, vs, external)
			*writes = action.writes
			return tr.evaluateAttempt(task, vs, action, external)
		})
	})
	if err == nil && result != nil && (result.Status == plugin.StatusOk || result.Status == plugin.StatusChanged) {
		tr.commitAction(ctx, server, task, vs, handlers, *result)
	}
	return result, err
}

func (tr *TaskRunner) commitAction(ctx context.Context, server config.Server, task config.Task, vs *plugin.VariableStore, handlers map[string]bool, result plugin.Result) {
	if quiet, _ := ctx.Value(quietProgressKey{}).(bool); !quiet {
		tr.saveFacts(ctx, server, task, result, vs)
	}
	if result.Status == plugin.StatusChanged && handlers != nil {
		for _, name := range task.Notify {
			handlers[name] = true
			tr.logger.Debugf("    NOTIFIED handler: %s", name)
		}
	}
}

func (tr *TaskRunner) dispatchAction(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, external bool) actionExecution {
	if external {
		if taskConnection(ctx, server, task) == "local" {
			return actionExecution{engineError: fmt.Errorf("external plugins require connection: ssh")}
		}
		return tr.executeExtension(ctx, sshClient, server, task, vs)
	}
	return tr.executeBuiltinPlugin(ctx, sshClient, server, task, vs)
}
