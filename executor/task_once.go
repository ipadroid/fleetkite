package executor

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type onceParticipantKey struct{}

type onceParticipant struct {
	stage *onceStage
	index int
	slot  *batchSlot
}

// Entries are scoped to a single top-level task (including its expanded
// children) in one serial batch.
type onceStage struct {
	mu      sync.Mutex
	entries map[string]*onceOutcome
	done    []chan struct{}
}

type onceOutcome struct {
	ready  chan struct{}
	host   string
	writes map[string]any
	facts  map[string]any
	err    error
}

func newOnceStage(size int) *onceStage {
	stage := &onceStage{entries: make(map[string]*onceOutcome), done: make([]chan struct{}, size)}
	for i := range stage.done {
		stage.done[i] = make(chan struct{})
	}
	return stage
}

func (stage *onceStage) entry(taskID string) *onceOutcome {
	stage.mu.Lock()
	defer stage.mu.Unlock()
	entry := stage.entries[taskID]
	if entry == nil {
		entry = &onceOutcome{ready: make(chan struct{})}
		stage.entries[taskID] = entry
	}
	return entry
}

// waitForFirst gives earlier inventory hosts precedence even if a later host
// reaches a nested task first. A host that bypasses the task releases its turn
// when it exits the enclosing stage. Waiters never hold a concurrency slot.
func (participant onceParticipant) waitForFirst(ctx context.Context, entry *onceOutcome) (leader bool, err error) {
	for _, prior := range participant.stage.done[:participant.index] {
		select {
		case <-entry.ready:
			return false, nil
		case <-prior:
			continue
		default:
		}
		participant.slot.release()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-entry.ready:
			return false, participant.slot.acquire(ctx)
		case <-prior:
			if err := participant.slot.acquire(ctx); err != nil {
				return false, err
			}
		}
	}
	select {
	case <-entry.ready:
		return false, nil
	default:
		return true, nil
	}
}

func (tr *TaskRunner) runOnce(ctx context.Context, participant onceParticipant, server config.Server, task config.Task, vars *plugin.VariableStore, run func(context.Context) (*plugin.Result, error)) (*plugin.Result, error) {
	entry := participant.stage.entry(task.ExecutionID)
	leader, err := participant.waitForFirst(ctx, entry)
	if err != nil {
		return nil, err
	}
	if leader {
		captured := vars.CaptureWrites()
		// Composite tasks have no single result describing all their effects.
		// Record successful cache writes separately from transient bindings.
		entry.facts = make(map[string]any)
		result, err := run(context.WithValue(ctx, onceFactsKey{}, entry.facts))
		writes := captured()
		entry.host = server.IP
		entry.writes = cloneRunValues(writes)
		if outer, ok := ctx.Value(onceFactsKey{}).(map[string]any); ok {
			maps.Copy(outer, entry.facts)
		}
		entry.err = err
		close(entry.ready)
		return result, err
	}

	vars.MergeVars(cloneRunValues(entry.writes))
	if entry.err != nil {
		return nil, fmt.Errorf("run_once failed on %s: %v", entry.host, entry.err)
	}
	if quiet, _ := ctx.Value(quietProgressKey{}).(bool); !quiet && len(entry.facts) > 0 {
		tr.publishFacts(ctx, server, entry.facts)
	}
	return &plugin.Result{Status: plugin.StatusSkipped, Msg: "run_once result shared from " + entry.host}, nil
}

func cloneRunValues(values map[string]any) map[string]any {
	copy := maps.Clone(values)
	for k, v := range values {
		copy[k] = cloneRunValue(v)
	}
	return copy
}

func cloneRunValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return cloneRunValues(v)
	case []any:
		copy := slices.Clone(v)
		for i, item := range v {
			copy[i] = cloneRunValue(item)
		}
		return copy
	case []map[string]any:
		copy := slices.Clone(v)
		for i, item := range v {
			copy[i] = cloneRunValues(item)
		}
		return copy
	case map[string]string:
		return maps.Clone(v)
	case []string:
		return slices.Clone(v)
	case plugin.Result:
		v.Data = cloneRunValues(v.Data)
		return v
	case []byte:
		return slices.Clone(v)
	default:
		return value
	}
}
