package sdk

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/ipadroid/fleetkite/config"
)

var ErrExecutionQueueFull = errors.New("execution queue is full")

type queuedExecution struct {
	id    int64
	ready chan struct{}
	run   func()
}

func (r *ExecutionRunner) enqueue(ctx context.Context, projectID int64, cfg *config.Config, opts ExecutionOptions,
	timeout time.Duration, onProgress func(Progress)) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(r.queue) >= 32 {
		return 0, ErrExecutionQueueFull
	}
	id, path, err := r.createExecutionRecord(projectID, "queued", opts)
	if err != nil {
		return 0, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	job := &queuedExecution{id: id, ready: make(chan struct{})}
	job.run = func() {
		defer func() {
			r.mu.Lock()
			delete(r.running, id)
			r.mu.Unlock()
			cancel()
		}()
		if runCtx.Err() != nil {
			r.finishCancelledQueued(id, onProgress)
			return
		}
		started, err := r.sdk.store.StartQueuedExecution(id, time.Now())
		if err != nil {
			now := time.Now()
			_ = r.sdk.store.UpdateExecution(id, "failed", "{}", &now)
			if onProgress != nil {
				onProgress(Progress{ExecutionID: id, Type: "execution_failed", Status: "failed", Err: err.Error()})
			}
			return
		}
		if started {
			_ = r.runTaskRunner(runCtx, id, cfg, opts, timeout, path, onProgress)
		}
	}
	r.running[id] = cancel
	r.queue = append(r.queue, job)
	go r.watchQueuedExecution(runCtx, job, onProgress)
	if !r.draining {
		r.draining = true
		go r.drainExecutionQueue()
	}
	return id, nil
}

func (r *ExecutionRunner) finishCancelledQueued(id int64, onProgress func(Progress)) {
	updated, err := r.sdk.store.CancelQueuedExecution(id, time.Now())
	if err != nil {
		log.Printf("cancel queued execution %d: %v", id, err)
		return
	}
	if updated && onProgress != nil {
		onProgress(Progress{ExecutionID: id, Type: "execution_stopped", Status: "stopped"})
	}
}

func (r *ExecutionRunner) watchQueuedExecution(ctx context.Context, job *queuedExecution, onProgress func(Progress)) {
	timer := time.NewTicker(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			if err := r.sdk.store.TouchQueuedExecution(job.id, time.Now()); err != nil {
				log.Printf("update queued execution heartbeat %d: %v", job.id, err)
			}
		case <-job.ready:
			return
		case <-ctx.Done():
			r.mu.Lock()
			for i, queued := range r.queue {
				if queued == job {
					r.queue = append(r.queue[:i], r.queue[i+1:]...)
					delete(r.running, job.id)
					break
				}
			}
			r.mu.Unlock()
			r.finishCancelledQueued(job.id, onProgress)
			return
		}
	}
}

func (r *ExecutionRunner) drainExecutionQueue() {
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.queue = nil
			r.draining = false
			r.mu.Unlock()
			return
		}
		job := r.queue[0]
		r.queue[0] = nil
		r.queue = r.queue[1:]
		close(job.ready)
		r.mu.Unlock()
		job.run()
	}
}
