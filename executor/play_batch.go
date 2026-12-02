package executor

import (
	"context"
	"sync"

	"github.com/ipadroid/fleetkite/config"
)

// All active hosts finish the preceding segment before a coordinated task
// starts. Ordinary tasks within a segment advance independently on each host.
func (tr *TaskRunner) runBatch(ctx context.Context, playIndex int, batch []config.Server, play config.Play) []hostPlayOutcome {
	outcomes := make([]hostPlayOutcome, len(batch))
	stopBeforeStart := func(index int, err error) {
		outcomes[index] = hostPlayOutcome{err: err, stopped: true}
		tr.notifyHostProgress(batch[index], ProgressEvent{
			Type: eventHostEnd, Play: play.Name, Status: statusStopped, Err: err.Error(),
		})
	}
	if !needsRunOnceCoordination(play.Tasks) && !needsRunOnceCoordination(play.Handlers) {
		var workers sync.WaitGroup
		next := 0
		var queue sync.Mutex
		for range min(len(batch), tr.maxConcurrency) {
			workers.Go(func() {
				for {
					queue.Lock()
					index := next
					next++
					queue.Unlock()
					if index >= len(batch) {
						return
					}
					if err := ctx.Err(); err != nil {
						stopBeforeStart(index, err)
						continue
					}
					outcomes[index] = tr.runPlayOnServerWithContext(ctx, playIndex, batch[index], play)
				}
			})
		}
		workers.Wait()
		return outcomes
	}

	runs := make([]*hostPlayRun, len(batch))
	tr.parallelBatch(ctx, len(batch), func(index int, _ *batchSlot, err error) {
		if err != nil {
			stopBeforeStart(index, err)
			return
		}
		runs[index], err = tr.startHostPlay(ctx, batch[index], play, false)
		if err == nil {
			err = tr.gatherPlayFacts(runs[index], playIndex, play)
		}
		if err != nil {
			outcomes[index] = tr.finishHostPlay(runs[index], play.Name, err)
		}
	})
	runStage := func(run func(context.Context, *hostPlayRun) error, coordinated, finish bool) {
		var stage *onceStage
		if coordinated {
			stage = newOnceStage(len(batch))
		}
		tr.parallelBatch(ctx, len(batch), func(index int, slot *batchSlot, err error) {
			if stage != nil {
				defer close(stage.done[index])
			}
			if outcomes[index].err != nil {
				return
			}
			host := runs[index]
			if err == nil {
				taskCtx := host.ctx
				if stage != nil {
					participant := onceParticipant{stage: stage, index: index, slot: slot}
					taskCtx = context.WithValue(taskCtx, onceParticipantKey{}, participant)
				}
				err = run(taskCtx, host)
			}
			if err != nil || finish {
				outcomes[index] = tr.finishHostPlay(host, play.Name, err)
			}
		})
	}
	var ordinary []config.Task
	flushOrdinary := func() {
		if len(ordinary) == 0 {
			return
		}
		runStage(func(taskCtx context.Context, host *hostPlayRun) error {
			for _, task := range ordinary {
				if err := taskCtx.Err(); err != nil {
					return err
				}
				if err := tr.runPlayTask(taskCtx, host, task); err != nil {
					return err
				}
			}
			return nil
		}, false, false)
		ordinary = ordinary[:0]
	}
	for _, task := range play.Tasks {
		if !tr.taskTags.Visit(task) {
			continue
		}
		if !taskNeedsRunOnceCoordination(task) {
			ordinary = append(ordinary, task)
			continue
		}
		flushOrdinary()
		if ctx.Err() != nil {
			break
		}
		runStage(func(taskCtx context.Context, host *hostPlayRun) error {
			return tr.runPlayTask(taskCtx, host, task)
		}, true, false)
	}
	flushOrdinary()
	runStage(tr.runPlayHandlers, true, true)
	return outcomes
}

func needsRunOnceCoordination(tasks []config.Task) bool {
	for _, task := range tasks {
		if taskNeedsRunOnceCoordination(task) {
			return true
		}
	}
	return false
}

func taskNeedsRunOnceCoordination(task config.Task) bool {
	// The task list inside a dynamic include can vary by host.
	return task.RunOnce || task.Type == "include_tasks" || task.Type == "include_role" ||
		needsRunOnceCoordination(task.Block) || needsRunOnceCoordination(task.Rescue) ||
		needsRunOnceCoordination(task.Always)
}

type batchSlot struct {
	semaphore chan struct{}
	held      bool
}

func (slot *batchSlot) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case slot.semaphore <- struct{}{}:
		slot.held = true
		return ctx.Err()
	}
}

func (slot *batchSlot) release() {
	if slot.held {
		<-slot.semaphore
		slot.held = false
	}
}

func (tr *TaskRunner) parallelBatch(ctx context.Context, size int, run func(int, *batchSlot, error)) {
	var workers sync.WaitGroup
	for index := range size {
		workers.Go(func() {
			slot := &batchSlot{semaphore: tr.semaphore}
			defer slot.release()
			run(index, slot, slot.acquire(ctx))
		})
	}
	workers.Wait()
}
