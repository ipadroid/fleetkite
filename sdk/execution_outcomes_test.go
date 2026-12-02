package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/ipadroid/fleetkite/executor"
)

func TestSDKExecutionOutcomesMatchSharedBaseline(t *testing.T) {
	raw, err := os.ReadFile("../testdata/execution-outcomes.json")
	if err != nil {
		t.Fatal(err)
	}
	var baseline struct {
		Playbook json.RawMessage
		Tasks    executor.TaskCounts
		Events   []Progress
	}
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatal(err)
	}

	client, closeSDK := setupTestSDK(t)
	defer closeSDK()
	projectID, err := client.CreateProject(&Project{Name: "rollout baseline", Config: string(baseline.Playbook)})
	if err != nil {
		t.Fatal(err)
	}
	var liveMu sync.Mutex
	var live []Progress
	err = client.Runner().ExecuteWithOptions(t.Context(), projectID, ExecutionOptions{}, func(p Progress) {
		// The fixture can run concurrently across hosts, even with one action slot.
		liveMu.Lock()
		defer liveMu.Unlock()
		live = append(live, p)
	})
	if err == nil {
		t.Fatal("the rollout should report a task failure")
	}

	executions, err := client.Store().ListExecutions(projectID, 1)
	if err != nil || len(executions) != 1 || executions[0].Status != "failed" {
		t.Fatalf("expected failed execution: %+v, %v", executions, err)
	}
	id := executions[0].ID
	details, err := client.Executions().ReadDetails(id)
	if err != nil || details == nil || details.Report == nil {
		t.Fatalf("expected persisted execution report: %+v, %v", details, err)
	}
	// Compare the sequence within each host. Cross-host interleaving can vary.
	byHost := func(events []Progress) map[string][]Progress {
		result := map[string][]Progress{}
		for _, p := range events {
			if p.Type == "task_end" || (p.Type == "host_end" && p.Status == "stopped") {
				row := Progress{Type: p.Type, Host: p.Host, TaskID: p.TaskID, Task: p.Task, Phase: p.Phase, Status: p.Status}
				if p.Type == "host_end" {
					row.Line = p.Line
				}
				result[p.Host] = append(result[p.Host], row)
			}
		}
		return result
	}
	for name, events := range map[string][]Progress{"live": live, "replay": details.Events} {
		if got, want := byHost(events), byHost(baseline.Events); !reflect.DeepEqual(got, want) {
			t.Errorf("%s events differ from public baseline:\ngot  %+v\nwant %+v", name, got, want)
		}
	}
	var summary ExecutionSummary
	if err := json.Unmarshal([]byte(executions[0].Summary), &summary); err != nil || summary.Result == nil {
		t.Fatalf("invalid SDK summary: %+v, %v", summary, err)
	}
	if details.Report.Tasks != baseline.Tasks || summary.Result.Tasks != baseline.Tasks ||
		summary.OK != baseline.Tasks.OK || summary.Changed != baseline.Tasks.Changed || summary.Failed != baseline.Tasks.Failed ||
		details.Report.StoppedServers != 1 {
		t.Fatalf("unexpected persisted counts: details %+v, summary %+v", details.Report.Tasks, summary)
	}
}

func TestSDKCanceledCompensationRecordedSeparately(t *testing.T) {
	client, closeSDK := setupTestSDK(t)
	defer closeSDK()
	projectID, err := client.CreateProject(&Project{Name: "canceled rollback", Config: `
servers: [{ip: localhost, connection: local}]
plays:
  - hosts: all
    gather_facts: false
    tasks:
      - name: apply
        type: shell
        args: {command: "true"}
        compensate:
          - {name: undo, type: shell, args: {command: "true"}}
      - {name: fail, type: fail}
`})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = client.Runner().ExecuteWithOptions(ctx, projectID, ExecutionOptions{}, func(p Progress) {
		if p.Type == "task_start" && p.Phase == "compensation" {
			cancel()
		}
	})
	if !errors.Is(err, ErrExecutionStopped) {
		t.Fatalf("expected cancellation: %v", err)
	}
	executions, err := client.Store().ListExecutions(projectID, 1)
	if err != nil || len(executions) != 1 || executions[0].Status != "stopped" {
		t.Fatalf("expected stopped execution: %+v, %v", executions, err)
	}
	details, err := client.Executions().ReadDetails(executions[0].ID)
	if err != nil || details == nil || details.Report == nil {
		t.Fatalf("expected persisted execution report: %+v, %v", details, err)
	}
	want := executor.TaskCounts{Changed: 1, Failed: 1, CompensationStopped: 1}
	if details.Report.Tasks != want {
		t.Fatalf("expected cancellation in the compensation phase, got %+v", details.Report.Tasks)
	}
	foundStoppedHost := false
	for _, event := range details.Events {
		if event.Type == "host_end" && event.Status == "stopped" {
			foundStoppedHost = true
		}
	}
	if details.Report.StoppedServers != 1 || !foundStoppedHost {
		t.Fatalf("cancellation during compensation did not produce the same host status in the report and replay: %+v", details)
	}
}
