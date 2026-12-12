package executor

import (
	"context"
	"fmt"
	"maps"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type dictionaryBinding struct {
	key     string
	value   any
	indexed bool
}

func (tr *TaskRunner) executeLoop(ctx context.Context, client *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, handlers map[string]bool) (*plugin.Result, map[string]any, error) {
	defer vs.Preserve("item", "index", "value")()
	items, dictionary := tr.resolveLoopItems(task.Loop, vs)
	indexed := task.LoopControl != nil && task.LoopControl.IndexedItems
	var state loopOutcome
	if task.Register != "" {
		state.results = make([]any, 0, len(items))
	}
	for index, item := range items {
		if err := ctx.Err(); err != nil {
			return state.finish(err)
		}
		itemCtx := ctx
		if dictionary {
			entry := item.(map[string]any)
			itemCtx = context.WithValue(ctx, dictionaryLoopSourceKey{}, &dictionaryBinding{key: entry["key"].(string), value: entry["value"], indexed: indexed})
		} else if ctx.Value(dictionaryLoopSourceKey{}) != nil {
			// A nested list replaces the outer dictionary's item binding.
			itemCtx = context.WithValue(ctx, dictionaryLoopSourceKey{}, (*dictionaryBinding)(nil))
		}
		if indexed {
			vs.Set("item", map[string]any{"index": index, "value": item})
			vs.Set("index", index)
			vs.Set("value", item)
		} else {
			vs.Set("item", item)
		}
		run, err := tr.evaluateWhenConditions(task.When, vs)
		if err != nil {
			err = fmt.Errorf("when: %w", err)
			state.add(item, nil, nil, err)
			return state.finish(err)
		}
		if !run {
			state.add(item, &plugin.Result{Status: plugin.StatusSkipped}, nil, nil)
			continue
		}
		var finishCapture func() map[string]any
		if task.Register != "" {
			finishCapture = vs.CaptureWrites()
		}
		result, err := tr.executeTaskUnit(itemCtx, client, server, task, vs, handlers, index)
		var registered map[string]any
		if finishCapture != nil {
			registered, _ = finishCapture()[task.Register].(map[string]any)
		}
		state.add(item, result, registered, err)
		if err != nil {
			return state.finish(err)
		}
	}
	return state.finish(nil)
}

type loopOutcome struct {
	results    []any
	last       *plugin.Result
	registered map[string]any
	status     string
	changed    bool
	failed     bool
}

func (outcome *loopOutcome) add(item any, result *plugin.Result, registered map[string]any, err error) {
	if result == nil {
		result = &plugin.Result{Status: plugin.StatusOk}
	}
	if err != nil {
		copy := *result
		copy.Status = plugin.StatusFailed
		if copy.Msg == "" {
			copy.Msg = err.Error()
		}
		result = &copy
	}
	if result.Status != plugin.StatusSkipped || registered != nil || err != nil {
		outcome.last = result
		outcome.registered = registered
	}
	outcome.changed = outcome.changed || result.Status == plugin.StatusChanged
	switch {
	case err != nil || result.Status == plugin.StatusFailed:
		outcome.failed = true
	case result.Status == plugin.StatusOk:
		outcome.status = plugin.StatusOk
	}
	if outcome.results != nil {
		values := resultVariables(*result)
		maps.Copy(values, registered)
		values["item"] = item
		if err != nil {
			values["status"] = plugin.StatusFailed
		}
		outcome.results = append(outcome.results, values)
	}
}

func (outcome *loopOutcome) finish(err error) (*plugin.Result, map[string]any, error) {
	status := outcome.status
	switch {
	case outcome.failed:
		status = plugin.StatusFailed
	case outcome.changed:
		status = plugin.StatusChanged
	case status == "":
		status = plugin.StatusSkipped
	}
	result := &plugin.Result{Status: status}
	if outcome.last != nil {
		result.Msg = outcome.last.Msg
		result.Data = outcome.last.Data
	}
	if outcome.results == nil {
		return result, nil, err
	}
	values := resultVariables(*result)
	if outcome.last != nil {
		values = resultVariables(*outcome.last)
		maps.Copy(values, outcome.registered)
	}
	values["status"] = status
	values["results"] = outcome.results
	values["changed"] = outcome.changed
	values["failed"] = outcome.failed
	return result, values, err
}
