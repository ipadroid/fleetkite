package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

type faultHost struct {
	isolationHost
	cancel context.CancelFunc
}

func (h *faultHost) Facts(ctx context.Context) (HostFacts, error) {
	if h.cancel != nil {
		h.cancel()
	}
	return h.isolationHost.Facts(ctx)
}

// Run one fault batch by default. For sustained load set
// FLEETKITE_TEST_GOJA_SOAK=5m and allow another minute for idle cleanup.
func TestGojaWorkerSoak(t *testing.T) {
	var duration time.Duration
	if raw := os.Getenv("FLEETKITE_TEST_GOJA_SOAK"); raw != "" {
		var err error
		duration, err = time.ParseDuration(raw)
		if err != nil || duration <= 0 {
			t.Fatalf("invalid soak duration %q", raw)
		}
	}
	selected := isolationFixture(t, isolationProbeScript, FactsRead, ServiceStatusPermission)
	boom := errors.New("injected host failure")
	width := 2 * cap(workers.slots)
	start := time.Now()
	var successes, canceled, failed int
	// Pace calls to avoid turning a multi-hour run into a fork benchmark.
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for batch := 0; batch == 0 || time.Since(start) < duration; batch++ {
		var wg sync.WaitGroup
		for i := range width {
			n := batch*width + i
			var want error
			// Retire two workers every 512 calls, leaving sustained periods of reuse.
			switch n % 512 {
			case 0:
				want = context.Canceled
				canceled++
			case 1:
				want = boom
				failed++
			default:
				successes++
			}
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				tag := fmt.Sprintf("call-%d", n)
				host := &faultHost{isolationHost: isolationHost{osID: tag, subState: tag}}
				if want == context.Canceled {
					host.cancel = cancel
				} else {
					host.err = want
				}
				out, err := selected.Execute(ctx, Invocation{Args: map[string]any{"tag": tag, "count": n}}, host)
				if !errors.Is(err, want) || host.facts != 1 {
					t.Errorf("%s: facts=%d err=%v, want one call and %v", tag, host.facts, err, want)
					return
				}
				if want != nil {
					if host.services != 0 || out.Message != "" || out.Data != nil {
						t.Errorf("%s: continued after failure", tag)
					}
					return
				}
				if host.services != 1 || out.Message != tag || out.Data["hostOS"] != tag ||
					out.Data["hostSub"] != tag || out.Data["clean"] != true || out.Data["closureCount"] != float64(1) {
					t.Errorf("%s: unexpected result %+v, services=%d", tag, out, host.services)
				}
			})
		}
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
		idle := idleWorkers()
		if len(workers.slots) != 0 || idle > cap(workers.slots) {
			t.Fatalf("batch %d: slots=%d idle=%d", batch, len(workers.slots), idle)
		}
		<-tick.C
	}
	t.Logf("load=%s success=%d canceled=%d host failures=%d", time.Since(start), successes, canceled, failed)
	checkIsolatedInvocation(t, selected, 1, &isolationHost{osID: "recovered", subState: "running"})
	if duration == 0 {
		return
	}
	// Let the production idle timer expire without forcing any cleanup.
	deadline := time.Now().Add(45 * time.Second)
	for {
		idle := idleWorkers()
		if idle == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d workers still idle", idle)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func idleWorkers() int {
	workers.mu.Lock()
	defer workers.mu.Unlock()
	return len(workers.idle)
}
