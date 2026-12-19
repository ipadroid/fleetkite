package executor

import (
	"context"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// pluginInvocation describes a single validated attempt. Registry entries,
// play-owned transports and compiled modules outlive this scope.
type pluginInvocation struct {
	server  config.Server
	client  *util.SSHClient
	local   *plugin.LocalConnection
	timeout time.Duration
}

func (tr *TaskRunner) invokePlugin(ctx context.Context, call pluginInvocation, run func(context.Context, plugin.ServerConnection) actionExecution) actionExecution {
	if err := ctx.Err(); err != nil {
		return actionExecution{engineError: err}
	}
	// Dialing has its own timeout. Return only leases acquired by this attempt.
	managed, _ := ctx.Value(managedTransportKey{}).(bool)
	if call.local == nil && managed && (call.client == nil || !call.client.IsAlive()) {
		client, err := tr.connPool.Acquire(ctx, call.server, tr.config.Global)
		if err != nil {
			return actionExecution{engineError: &hostConnectionError{host: call.server.IP, err: err}}
		}
		defer tr.connPool.Release(client)
		call.client = client
	}
	ctx, cancel := context.WithTimeout(ctx, call.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return actionExecution{engineError: err}
	}
	ctx = context.WithValue(ctx, plugin.ContextKeyTimeout, call.timeout)
	ctx = context.WithValue(ctx, plugin.ContextKeySSHUser, call.server.User)
	ctx = context.WithValue(ctx, plugin.ContextKeyCheckMode, tr.checkMode)
	var conn plugin.ServerConnection
	if call.local != nil {
		ctx = plugin.WithLocalConnection(ctx, call.local.Directory)
		conn = *call.local
	} else {
		var release func()
		conn, release = taskSSHConnection(ctx, call.client)
		// Detach the cancellation callback before canceling the context on
		// normal return. A healthy play-owned connection must remain usable.
		defer release()
	}
	out := run(ctx, conn)
	if err := ctx.Err(); err != nil && out.engineError == nil {
		if warning := writeWarning(out.writes); warning != "" {
			out.engineError = fmt.Errorf("%w%s", err, warning)
			out.taskError = nil
			out.result.Status, out.result.Msg = plugin.StatusFailed, out.engineError.Error()
			return out
		}
		return actionExecution{engineError: err}
	}
	return out
}

// Retire a canceled transport before another attempt can lease it from the pool.
func taskSSHConnection(ctx context.Context, client *util.SSHClient) (plugin.ServerConnection, func()) {
	conn, release := plugin.ContextConnection(ctx, plugin.NewSSHAdapter(client))
	return conn, func() {
		if ctx.Err() != nil && client != nil {
			_ = client.Close()
		}
		release()
	}
}
