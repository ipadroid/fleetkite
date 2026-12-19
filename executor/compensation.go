package executor

import (
	"context"
	"errors"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type compensationKey struct{}
type compensationPhaseKey struct{}
type quietProgressKey struct{}

type compensationEntry struct {
	actions []config.Task
	vars    *plugin.VariableStore
}

type compensationStack []compensationEntry

func (stack *compensationStack) add(ctx context.Context, task config.Task, vs *plugin.VariableStore) {
	quiet, _ := ctx.Value(quietProgressKey{}).(bool)
	actions := append([]config.Task(nil), task.Compensate...)
	for i := range actions {
		actions[i].Name = "Compensate: " + actions[i].Name
		if actions[i].Connection == "" {
			parentMode, _ := ctx.Value(connectionModeKey{}).(string)
			actions[i].Connection = config.ConnectionMode(task.Connection, parentMode)
		}
		actions[i].NoLog = actions[i].NoLog || task.NoLog || quiet
		if actions[i].SourceDir == "" {
			actions[i].SourceDir = task.SourceDir
		}
		if actions[i].RoleDir == "" {
			actions[i].RoleDir = task.RoleDir
		}
		if actions[i].TaskFileDir == "" {
			actions[i].TaskFileDir = task.TaskFileDir
		}
	}
	snapshot := plugin.NewVariableStoreWithPolicy(vs.SensitivePolicy())
	snapshot.MergeVars(cloneRunValues(vs.GetAll()))
	*stack = append(*stack, compensationEntry{actions: actions, vars: snapshot})
}

func (tr *TaskRunner) compensate(ctx context.Context, client *util.SSHClient, server config.Server, stack compensationStack) error {
	ctx = context.WithValue(ctx, compensationPhaseKey{}, "compensation")
	var failures []error
	for i := len(stack) - 1; i >= 0; i-- {
		for _, action := range stack[i].actions {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			if err := tr.executeTaskWithProgress(ctx, client, server, action, stack[i].vars, make(map[string]bool)); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", action.Name, err))
			}
		}
	}
	return errors.Join(failures...)
}
