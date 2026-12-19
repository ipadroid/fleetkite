package executor

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
)

func TestOrdinarySegmentAdvancesBeforeRunOnceBarrier(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers:
  - {ip: slow, connection: local}
  - {ip: fast, connection: local}
plays:
  - name: coordinated
    hosts: all
    gather_facts: false
    tasks:
      - {name: first, type: debug, args: {msg: first}}
      - {name: second, type: debug, args: {msg: second}}
      - name: coordinate
        type: debug
        run_once: true
        args: {msg: '{{ inventory_hostname }}'}
        register: selected
      - name: verify
        type: assert
        args: {that: ['selected.msg == "slow"']}
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	slowStarted := make(chan struct{})
	fastFinished := make(chan struct{})
	slowFinished := make(chan struct{})
	releaseSlow := make(chan struct{})
	earlyCoordination := make(chan struct{}, 2)
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 2, nil)
	tr.SetProgressEventCallback(func(event ProgressEvent) {
		switch {
		case event.Host == "slow" && event.Type == eventTaskStart && event.Task == "first":
			close(slowStarted)
			<-releaseSlow
		case event.Host == "fast" && event.Type == eventTaskEnd && event.Task == "second":
			close(fastFinished)
		case event.Host == "slow" && event.Type == eventTaskEnd && event.Task == "second":
			close(slowFinished)
		case event.Type == eventTaskStart && event.Task == "coordinate":
			select {
			case <-slowFinished:
			default:
				earlyCoordination <- struct{}{}
			}
		}
	})
	done := make(chan error, 1)
	go func() { done <- tr.RunWithContext(ctx) }()
	defer func() {
		close(releaseSlow)
		if err := <-done; err != nil {
			t.Errorf("coordinated play failed: %v", err)
		}
		select {
		case <-earlyCoordination:
			t.Error("run_once started while the slow host was still in the preceding segment")
		default:
		}
	}()
	for _, reached := range []chan struct{}{slowStarted, fastFinished} {
		select {
		case <-reached:
		case <-ctx.Done():
			t.Fatal("fast host did not finish its segment while the slow host was blocked")
		}
	}
}

func TestBoundedHostWorkersAndDynamicHandlers(t *testing.T) {
	const size, limit = 512, 4
	tr := &TaskRunner{maxConcurrency: limit}
	var active, peak atomic.Int64
	visits := make([]int, size)
	tr.forEachHost(size, func(i int) {
		n := active.Add(1)
		defer active.Add(-1)
		for prev := peak.Load(); n > prev; prev = peak.Load() {
			if peak.CompareAndSwap(prev, n) {
				break
			}
		}
		visits[i]++
		runtime.Gosched()
	})
	if peak.Load() > limit {
		t.Fatalf("peak concurrent host work: %d", peak.Load())
	}
	for i, n := range visits {
		if n != 1 {
			t.Fatalf("host %d visited %d times", i, n)
		}
	}

	handlers := &runtimeHandlers{list: []config.Task{{Name: "ordinary", Type: "debug"}}}
	batch := coordinatedBatch{
		hosts:    []*hostPlayRun{nil, {handlers: handlers}},
		outcomes: []hostPlayOutcome{{err: context.Canceled}, {}},
	}
	if batch.handlersNeedCoordination() {
		t.Fatal("ordinary handlers should use bounded workers")
	}
	handlers.add([]config.Task{{Name: "late handler", Block: []config.Task{{Type: "debug", RunOnce: true}}}})
	if !batch.handlersNeedCoordination() {
		t.Fatal("late nested handler must coordinate")
	}
}
