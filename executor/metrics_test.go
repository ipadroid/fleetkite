package executor

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type metricsBarrier struct {
	entered chan struct{}
	release chan struct{}
}

func (metricsBarrier) Name() string                  { return "test_metrics_barrier" }
func (metricsBarrier) SupportsLocalMode() bool       { return true }
func (metricsBarrier) Validate(map[string]any) error { return nil }
func (p metricsBarrier) Execute(ctx context.Context, _ plugin.ServerConnection, _ map[string]any) (plugin.Result, error) {
	p.entered <- struct{}{}
	select {
	case <-p.release:
		return plugin.Result{Status: plugin.StatusOk}, nil
	case <-ctx.Done():
		return plugin.Result{}, ctx.Err()
	}
}

func TestRunnerMetricsDuringAndAfterRun(t *testing.T) {
	p := metricsBarrier{make(chan struct{}, 2), make(chan struct{})}
	plugin.Register(p)
	no := false
	cfg := &config.Config{Servers: []config.Server{{IP: "one", Connection: "local"}, {IP: "two", Connection: "local"}},
		Plays: []config.Play{{Hosts: "all", GatherFacts: &no, Tasks: []config.Task{{Type: p.Name(), NoLog: true}, {Type: "debug", When: false}}}}}
	tr := NewTaskRunner(cfg, 10*time.Second, logger.NewDiscardLogger(), 2, nil)
	if got := tr.Metrics(); got != (RunMetrics{}) {
		t.Fatalf("before run: %+v", got)
	}
	tr.SetProgressEventCallback(func(ev ProgressEvent) {
		if !tr.Metrics().Running {
			t.Error("metrics unavailable from progress callback")
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- tr.RunWithContext(ctx) }()
	for range 2 {
		select {
		case <-p.entered:
		case err := <-done:
			t.Fatalf("unexpected return: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := tr.Run(); !errors.Is(err, ErrRunnerBusy) {
		t.Fatal(err)
	}
	if m := tr.Metrics(); !m.Running || m.InFlight != 2 || m.PeakInFlight != 2 || m.Attempts != 2 || m.Pool.Capacity == 0 {
		t.Fatalf("live metrics: %+v", m)
	}
	close(p.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m := tr.Metrics()
	if m.Running || m.InFlight != 0 || m.PeakInFlight != 2 || m.Attempts != 2 || m.Tasks.OK != 2 || m.Tasks.Skipped != 2 || m.Tasks != tr.Summary().Tasks || m.Elapsed <= 0 || m.AttemptDuration <= 0 || m != tr.Metrics() {
		t.Fatalf("final metrics: %+v", m)
	}
	cancel()
	if err := tr.RunWithContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := tr.Metrics(); got.Running || got.Attempts != 0 || got.PeakInFlight != 0 || got.Tasks != (TaskCounts{}) {
		t.Fatalf("stale metrics: %+v", got)
	}
}

func TestRunnerMetricsExcludeRetryDelays(t *testing.T) {
	cfg, err := config.LoadConfigWithBase(`
servers: [{ip: local, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - {type: debug, args: {msg: probe}, until: false, retries: 3, delay: 2}
`, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
		if err := tr.Run(); err == nil {
			t.Fatal("expected exhaustion")
		}
		if m := tr.Metrics(); m.Attempts != 3 || m.Retries != 2 || m.Tasks.Failed != 1 || m.Elapsed != 4*time.Second || m.AttemptDuration != 0 {
			t.Fatalf("retry metrics: %+v", m)
		}
	})
}
