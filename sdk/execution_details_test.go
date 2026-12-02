package sdk

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/sdk/store"
)

type historyDiffPlugin struct{}

func (historyDiffPlugin) Name() string                          { return "history_diff_fixture" }
func (historyDiffPlugin) Validate(map[string]interface{}) error { return nil }

func (historyDiffPlugin) Execute(_ context.Context, _ plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	return plugin.Result{Status: plugin.StatusChanged, Data: map[string]interface{}{
		"diff": "--- a\n+++ b\n@@ -1 +1 @@\n-old\n+" + args["value"].(string) + "\n",
	}}, nil
}

func TestFinishedExecutionReplaysNestedProgressAfterRestart(t *testing.T) {
	plugin.Register(historyDiffPlugin{})
	host, port, _, _ := sdkReviewSSH(t)
	dir := t.TempDir()
	client, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	playbook := fmt.Sprintf(`
global: {strict_host_key_check: false}
vars: {regression_password: fixture-sensitive}
servers: [{ip: %s, user: user, port: %d, password: fixture-auth}]
plays:
- name: Replay
  hosts: all
  tasks:
  - name: Main block
    block:
    - name: Same display name
      type: history_diff_fixture
      args: {value: visible-diff}
    - name: Same display name
      type: debug
      args: {msg: 'plain words {{item.key}} fixture-sensitive'}
      loop: {a: 1, b: 2}
    always:
    - name: Concealed block
      no_log: true
      block:
      - name: concealed-child
        type: history_diff_fixture
        args: {value: concealed-diff}
`, host, port)
	id, err := client.CreateProject(&Project{Name: "replay", Config: playbook})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Runner().ExecuteWithOptions(context.Background(), id, ExecutionOptions{DiffMode: true}, nil); err != nil {
		t.Fatal(err)
	}
	records, err := client.Store().ListExecutions(id, 1)
	if err != nil || len(records) != 1 || records[0].Status != "success" {
		t.Fatalf("run was not saved: %v", err)
	}
	runID := records[0].ID
	old, err := client.Store().CreateExecution(&store.Execution{ProjectID: id, Status: "success", Summary: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	client, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var encrypted string
	if err := client.Store().DB().QueryRow("SELECT payload FROM execution_details WHERE execution_id=?", runID).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "visible-diff") {
		t.Fatal("replay stored an unencrypted diff")
	}
	details, err := client.Executions().ReadDetails(runID)
	if err != nil || details == nil || details.Truncated {
		t.Fatalf("finished run details unavailable: %v", err)
	}
	seen := map[string]bool{}
	foundDiff, foundHostEnd := false, false
	for _, e := range details.Events {
		if e.ExecutionID != runID || e.Timestamp == "" || e.Host != host || e.Line != "" {
			t.Fatalf("incorrect saved progress metadata: %+v", e)
		}
		if e.Task == "concealed-child" || strings.Contains(e.Diff, "concealed-diff") {
			t.Fatal("no_log child data was retained")
		}
		if e.Type == "task_end" && e.Task == "Same display name" {
			seen[e.TaskID] = true
			foundDiff = foundDiff || strings.Contains(e.Diff, "visible-diff")
		}
		foundHostEnd = foundHostEnd || e.Type == "host_end" && e.Status == "ok"
	}
	if len(seen) != 2 || !foundDiff || !foundHostEnd {
		t.Fatalf("incomplete host and nested task history: %+v", details)
	}
	var html bytes.Buffer
	if err := client.Executions().RenderExecutionRecord(context.Background(), &html, runID); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"主机与任务明细", "变更差异", "visible-diff", "执行日志", "plain words a", "plain words b", "***MASKED***"} {
		if !strings.Contains(html.String(), expected) {
			t.Fatalf("execution record did not contain %q", expected)
		}
	}
	for _, hidden := range []string{"concealed-child", "concealed-diff", "fixture-sensitive", "fixture-auth", "***MASKED***ssert"} {
		if strings.Contains(html.String(), hidden) {
			t.Fatalf("execution record leaked or corrupted data: %q", hidden)
		}
	}
	if data, err := client.Executions().ReadDetails(old); err != nil || data != nil {
		t.Fatalf("legacy record reused another execution's details: %v", err)
	}
	if data, err := client.Executions().ReadDetails(old + 99); err == nil || data != nil {
		t.Fatal("missing execution did not report an error")
	}
}

func TestExecutionReplayLimitsOversizedDiffs(t *testing.T) {
	var replay executionReplay
	replay.record(Progress{Type: "task_end", Diff: strings.Repeat("界", 200000)})
	if !replay.details.Truncated || len(replay.details.Events[0].Diff) > 256<<10 {
		t.Fatal("diff exceeded the replay limit")
	}
}

type checkpointFixturePlugin struct {
	ready   chan struct{}
	release chan struct{}
}

func (checkpointFixturePlugin) Name() string                          { return "checkpoint_fixture" }
func (checkpointFixturePlugin) Validate(map[string]interface{}) error { return nil }

func (p checkpointFixturePlugin) Execute(ctx context.Context, _ plugin.ServerConnection, _ map[string]interface{}) (plugin.Result, error) {
	close(p.ready)
	select {
	case <-p.release:
		return plugin.Result{Status: plugin.StatusOk}, nil
	case <-ctx.Done():
		return plugin.Result{}, ctx.Err()
	}
}

func TestExecutionCheckpointsSurviveReopenAndBecomeFinalReplay(t *testing.T) {
	block := checkpointFixturePlugin{ready: make(chan struct{}), release: make(chan struct{})}
	plugin.Register(block)
	host, port, _, _ := sdkReviewSSH(t)
	dir := t.TempDir()
	client, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	project, err := client.CreateProject(&Project{Name: "checkpoint", Config: fmt.Sprintf(`
global: {strict_host_key_check: false}
servers: [{ip: %s, port: %d, user: user, password: fixture-auth}]
plays:
- name: Save and resume review
  hosts: all
  gather_facts: false
  tasks:
  - name: Finished before checkpoint
    type: history_diff_fixture
    args: {value: checkpoint-diff-fixture}
  - name: Still running at checkpoint
    type: checkpoint_fixture
`, host, port)})
	if err != nil {
		t.Fatal(err)
	}
	plugin.Register(historyDiffPlugin{})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	finished := make(chan struct{})
	id, err := client.Runner().StartWithOptions(ctx, project, ExecutionOptions{DiffMode: true}, func(progress Progress) {
		if strings.HasPrefix(progress.Type, "execution_") {
			close(finished)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		<-finished
	}()
	select {
	case <-block.ready:
	case <-ctx.Done():
		t.Fatal("fixture did not reach the waiting task")
	}
	// Use a separate reader as History would after restarting.
	reader, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var partial *ExecutionDetails
	for partial == nil {
		if ctx.Err() != nil {
			t.Fatal("timed out waiting for saved progress")
		}
		partial, err = reader.Executions().ReadDetails(id)
		if err != nil {
			t.Fatal(err)
		}
		if partial == nil {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !partial.Partial || partial.SavedAt == "" || len(partial.Events) != 4 ||
		!strings.Contains(partial.Events[2].Diff, "checkpoint-diff-fixture") ||
		partial.Events[3].Type != "task_start" {
		t.Fatalf("incomplete checkpoint: %+v", partial)
	}
	view, err := reader.Executions().ReadExecutionView(ctx, id)
	if err != nil || !view.Partial || view.Report.Status != "running" || view.Project != "checkpoint" ||
		len(view.Hosts) != 1 || view.Hosts[0].Summary.Status != "running" || len(view.Hosts[0].Tasks) != 2 ||
		view.Hosts[0].Tasks[1].Task != "Still running at checkpoint" {
		t.Fatalf("live execution details did not match checkpoint: %+v %v", view, err)
	}
	var encrypted string
	if err := reader.Store().DB().QueryRow("SELECT payload FROM execution_checkpoints WHERE execution_id=?", id).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "checkpoint-diff-fixture") {
		t.Fatal("checkpoint stored an unencrypted diff")
	}
	if err := client.Store().SaveExecutionCheckpoint(id, time.Now().Add(-time.Minute), ""); err != nil {
		t.Fatal(err)
	}
	record, err := reader.Executions().GetExecution(ctx, id)
	if err != nil || record.Status != "interrupted" || record.EndedAt != nil {
		t.Fatalf("stale run appeared to be active or finished: %+v %v", record, err)
	}
	close(block.release)
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("fixture did not finish")
	}
	final, err := reader.Executions().ReadDetails(id)
	if err != nil || final == nil || final.Partial || len(final.Events) != 6 || final.Report == nil {
		t.Fatalf("checkpoint was not replaced by a complete replay: %+v %v", final, err)
	}
	var batches int
	if err := reader.Store().DB().QueryRow("SELECT COUNT(*) FROM execution_checkpoints WHERE execution_id=?", id).Scan(&batches); err != nil || batches != 0 {
		t.Fatalf("checkpoint batches remaining after finish: %d %v", batches, err)
	}
}
