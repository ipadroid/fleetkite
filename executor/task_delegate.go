package executor

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// executeDelegateTo executes a task on a delegated host instead of the current host
func (tr *TaskRunner) executeDelegateToContext(ctx context.Context, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool) (*plugin.Result, error) {
	// Find the delegate target server
	delegateTarget := tr.findServerByHost(task.DelegateTo)
	if delegateTarget == nil {
		return nil, fmt.Errorf("task '%s': delegate_to '%s' - host not found in inventory", task.Name, task.DelegateTo)
	}
	server := tr.config.GetEffectiveServer(*delegateTarget)

	tr.logger.Debugf("  Task '%s': delegating to %s", task.Name, delegateTarget.IP)

	// Get or create SSH connection for the delegate host
	delegateClient, err := tr.connPool.Acquire(ctx, server, tr.config.Global)
	if err != nil {
		return nil, fmt.Errorf("task '%s': delegate_to - connection failed to %s: %w", task.Name, delegateTarget.IP, err)
	}

	defer tr.connPool.Release(delegateClient)

	// Save original server info and temporarily replace with delegate info for this task
	restore := vs.Preserve("ip", "user")
	vs.Set("ip", server.IP)
	vs.Set("user", server.User)

	if task.Register != "ip" && task.Register != "user" {
		defer restore()
		return tr.executeTaskAction(ctx, delegateClient, server, task, vs, notifiedHandlers)
	}

	// Publish a colliding register only after restoring the transport bindings.
	capture := vs.CaptureWrites()
	result, err := tr.executeTaskAction(ctx, delegateClient, server, task, vs, notifiedHandlers)
	writes := capture()
	restore()
	if value, ok := writes[task.Register]; ok {
		vs.Set(task.Register, value)
	}
	return result, err
}
