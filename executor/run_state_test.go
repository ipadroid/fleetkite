package executor

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type runFixture struct {
	name    string
	calls   *[]string
	version string
}

func (p runFixture) Name() string                { return p.name }
func (runFixture) SupportsLocalMode() bool       { return true }
func (runFixture) Validate(map[string]any) error { return nil }
func (p runFixture) Execute(context.Context, plugin.ServerConnection, map[string]any) (plugin.Result, error) {
	*p.calls = append(*p.calls, p.version)
	return plugin.Result{Status: plugin.StatusOk}, nil
}

func TestRunStateRejectsOverlapAndPinsBuiltin(t *testing.T) {
	var calls []string
	first := runFixture{"run_fixture", &calls, "first"}
	plugin.Register(first)
	no := false
	cfg := &config.Config{
		Servers: []config.Server{{IP: "local", Connection: "local"}},
		Plays: []config.Play{{Hosts: "all", GatherFacts: &no, Tasks: []config.Task{
			{Type: first.name}, {Type: first.name, NoLog: true},
		}}},
	}
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tr.SetProgressEventCallback(func(ev ProgressEvent) {
		if ev.Type == eventPlayStart {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	})
	done := make(chan error, 1)
	go func() { done <- tr.RunWithContext(ctx) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("early return: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second := first
	second.version = "second"
	plugin.Register(second)
	if err := tr.Run(); !errors.Is(err, ErrRunnerBusy) {
		t.Errorf("overlapping run returned %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tr.runState, runState{}) {
		t.Fatal("retained execution state")
	}
	tr.SetProgressEventCallback(nil)
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if err := tr.RunWithContext(canceled); !errors.Is(err, context.Canceled) || !reflect.DeepEqual(tr.runState, runState{}) {
		t.Fatalf("canceled run retained state or returned %v", err)
	}
	if err := tr.Run(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"first", "first", "second", "second"}) {
		t.Fatalf("unexpected plugin bindings: %v", calls)
	}
}
