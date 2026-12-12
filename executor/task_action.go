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
		return tr.executeAsyncAction(ctx, client, server, task, vs)
	}
	result, err := runAttempts(ctx, task, vs, tr.logger, func() (*plugin.Result, error) {
		return tr.executeAttempt(ctx, client, server, task, vs)
	})
	if err == nil && result != nil && (result.Status == plugin.StatusOk || result.Status == plugin.StatusChanged) {
		tr.commitAction(ctx, server, task, vs, handlers, *result)
	}
	return result, err
}

func (tr *TaskRunner) commitAction(ctx context.Context, server config.Server, task config.Task, vs *plugin.VariableStore, handlers map[string]bool, result plugin.Result) {
	if quiet, _ := ctx.Value(quietProgressKey{}).(bool); !quiet {
		tr.saveFacts(server, task, result, vs)
	}
	if result.Status == plugin.StatusChanged && handlers != nil {
		for _, name := range task.Notify {
			handlers[name] = true
			tr.logger.Debugf("    NOTIFIED handler: %s", name)
		}
	}
}

func (tr *TaskRunner) executeAttempt(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore) (*plugin.Result, error) {
	mode := taskConnection(ctx, server, task)
	if managed, _ := ctx.Value(managedTransportKey{}).(bool); managed && mode == "ssh" && (sshClient == nil || !sshClient.IsAlive()) {
		client, err := tr.connPool.Acquire(ctx, server, tr.config.Global)
		if err != nil {
			return nil, &hostConnectionError{host: server.IP, err: err}
		}
		defer tr.connPool.Release(client)
		sshClient = client
	}
	external := extension.ValidID(task.Type)
	if mode == "local" && external {
		return nil, fmt.Errorf("external plugins require connection: ssh")
	}
	var action actionExecution
	if external {
		action = tr.executeExtension(ctx, sshClient, server, task, vs)
	} else {
		action = tr.executeBuiltinPlugin(ctx, sshClient, server, task, vs)
	}
	return tr.evaluateAttempt(task, vs, action, external)
}
