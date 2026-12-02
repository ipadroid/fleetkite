package sdk

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestDesktopExecutionQueueAndExtraVars(t *testing.T) {
	sdk, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.Close()
	projectID, err := sdk.Store().CreateProject(&store.Project{Name: "queue fixture", Config: `
servers:
  - ip: localhost
    connection: local
vars:
  message: base-fixture
plays:
  - hosts: all
    tasks:
      - type: debug
        args:
          msg: "{{ message }}"
`})
	if err != nil {
		t.Fatal(err)
	}
	runner := sdk.Runner()
	// Hold submissions in the queue until the fixture cancels the first item.
	runner.mu.Lock()
	runner.draining = true
	runner.mu.Unlock()
	first, err := runner.StartWithOptions(t.Context(), projectID, ExecutionOptions{Queue: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan Progress, 1)
	second, err := runner.StartWithOptions(t.Context(), projectID, ExecutionOptions{Queue: true, ExtraVars: map[string]any{"message": "desktop-override-fixture"}}, func(p Progress) {
		if p.Type == "execution_success" || p.Type == "execution_failed" {
			finished <- p
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{first, second} {
		record, err := sdk.Store().GetExecution(id)
		if err != nil || record.Status != "queued" {
			t.Fatalf("expected queued execution: %v, %v", record, err)
		}
	}
	if err := runner.Stop(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	go runner.drainExecutionQueue()
	select {
	case result := <-finished:
		if result.Type != "execution_success" {
			t.Fatalf("execution failed: %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queued execution did not finish")
	}
	cancelled, err := sdk.Store().GetExecution(first)
	if err != nil || cancelled.Status != "stopped" {
		t.Fatalf("queued cancellation: %v %v", cancelled, err)
	}
	record, err := sdk.Store().GetExecution(second)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record.LogPath)
	if err != nil || !strings.Contains(string(data), "desktop-override-fixture") || strings.Contains(string(data), "base-fixture") {
		t.Fatalf("runtime variable did not override playbook: %s (%v)", data, err)
	}
}
