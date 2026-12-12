package executor

import (
	"context"
	"sync"

	"github.com/ipadroid/fleetkite/config"
)

func (tr *TaskRunner) runPlayBatches(playCtx context.Context, pIdx int, play config.Play, matchedServers []config.Server, executionResults map[string]*serverExecutionResult) ([]*serverError, error) {
	batches := config.CalculateBatches(matchedServers, play.Serial)
	var playErrors []*serverError

	for bIdx, batch := range batches {
		if err := playCtx.Err(); err != nil {
			return nil, err
		}

		if len(batches) > 1 {
			tr.logger.Infof("PLAY [%d/%d] BATCH [%d/%d]: %s (%d hosts)", pIdx+1, len(tr.config.Plays), bIdx+1, len(batches), play.Name, len(batch))
		}

		batchOutcomes := tr.runBatch(playCtx, pIdx, batch, play)
		hasBatchError := false
		for i, server := range batch {
			outcome := batchOutcomes[i]
			res := tr.recordPlayResult(pIdx, play.Name, server, executionResults, outcome)
			err := outcome.err
			if err != nil {
				hasBatchError = true
				playErrors = append(playErrors, &serverError{host: res.target.Label(), err: err})
			}
		}
		if hasBatchError && playCtx.Err() == nil && bIdx < len(batches)-1 {
			tr.logger.Warnf("Batch %d/%d failed; aborting remaining batches in play '%s'", bIdx+1, len(batches), play.Name)
			for _, remaining := range batches[bIdx+1:] {
				for _, server := range remaining {
					tr.recordHaltedHost(pIdx, play.Name, server, executionResults)
				}
			}
			break
		}
	}

	return playErrors, nil
}

func (tr *TaskRunner) runBatch(ctx context.Context, playIndex int, batch []config.Server, play config.Play) []hostPlayOutcome {
	if needsRunOnceCoordination(play.Tasks) || needsRunOnceCoordination(play.Handlers) {
		return tr.runCoordinatedBatch(ctx, playIndex, batch, play)
	}
	// Independent hosts can keep their SSH lease across tasks.
	outcomes := make([]hostPlayOutcome, len(batch))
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
					outcomes[index] = tr.stoppedHost(batch[index], play.Name, err)
					continue
				}
				outcomes[index] = tr.runPlayOnServerWithContext(ctx, playIndex, batch[index], play)
			}
		})
	}
	workers.Wait()
	return outcomes
}

func (tr *TaskRunner) stoppedHost(server config.Server, play string, err error) hostPlayOutcome {
	tr.notifyHostProgress(server, ProgressEvent{
		Type: eventHostEnd, Play: play, Status: statusStopped, Err: err.Error(),
	})
	return hostPlayOutcome{err: err, stopped: true}
}

type coordinatedBatch struct {
	runner   *TaskRunner
	playName string
	hosts    []*hostPlayRun
	outcomes []hostPlayOutcome
}

type batchStage int

const (
	ordinaryStage batchStage = iota
	coordinatedStage
	handlerStage
)

func (b *coordinatedBatch) stage(ctx context.Context, kind batchStage, run func(context.Context, *hostPlayRun) error) {
	var stage *onceStage
	if kind != ordinaryStage {
		stage = newOnceStage(len(b.hosts))
	}
	b.runner.parallelBatch(ctx, len(b.hosts), func(index int, slot *batchSlot, err error) {
		if stage != nil {
			defer close(stage.done[index])
		}
		if b.outcomes[index].err != nil {
			return
		}
		host := b.hosts[index]
		if err == nil {
			taskCtx := host.ctx
			if stage != nil {
				participant := onceParticipant{stage: stage, index: index, slot: slot}
				taskCtx = context.WithValue(taskCtx, onceParticipantKey{}, participant)
			}
			err = run(taskCtx, host)
		}
		if err != nil || kind == handlerStage {
			b.outcomes[index] = b.runner.finishHostPlay(host, b.playName, err)
		}
	})
}

// All active hosts finish the preceding segment before a coordinated task
// starts. Ordinary tasks within a segment advance independently on each host.
func (tr *TaskRunner) runCoordinatedBatch(ctx context.Context, playIndex int, batch []config.Server, play config.Play) []hostPlayOutcome {
	outcomes := make([]hostPlayOutcome, len(batch))
	runs := make([]*hostPlayRun, len(batch))
	tr.parallelBatch(ctx, len(batch), func(index int, _ *batchSlot, err error) {
		if err != nil {
			outcomes[index] = tr.stoppedHost(batch[index], play.Name, err)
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
	b := coordinatedBatch{runner: tr, playName: play.Name, hosts: runs, outcomes: outcomes}
	var ordinary []config.Task
	flushOrdinary := func() {
		if len(ordinary) == 0 {
			return
		}
		b.stage(ctx, ordinaryStage, func(taskCtx context.Context, host *hostPlayRun) error {
			for _, task := range ordinary {
				if err := taskCtx.Err(); err != nil {
					return err
				}
				if err := tr.runPlayTask(taskCtx, host, task); err != nil {
					return err
				}
			}
			return nil
		})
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
		b.stage(ctx, coordinatedStage, func(taskCtx context.Context, host *hostPlayRun) error {
			return tr.runPlayTask(taskCtx, host, task)
		})
	}
	flushOrdinary()
	b.stage(ctx, handlerStage, tr.runPlayHandlers)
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
