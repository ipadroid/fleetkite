package executor

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type reportFixturePlugin struct{ actions *[]string }

func (p reportFixturePlugin) Name() string                  { return "report_fixture" }
func (p reportFixturePlugin) Validate(map[string]any) error { return nil }
func (p reportFixturePlugin) Execute(_ context.Context, _ plugin.ServerConnection, args map[string]any) (plugin.Result, error) {
	action, _ := args["action"].(string)
	*p.actions = append(*p.actions, action)
	if action == "fail" {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("<script>test-secret</script>")
	}
	return plugin.Result{Status: plugin.StatusChanged}, nil
}

func TestReportsShareRedactedResultsAndCompensation(t *testing.T) {
	var actions []string
	plugin.Register(reportFixturePlugin{actions: &actions})
	shell, global, _ := reviewSSH(t, false)
	leaf := func(action string) config.Task {
		return config.Task{Name: action, Type: "report_fixture", Args: map[string]any{"action": action}}
	}
	first, second := leaf("first"), leaf("second")
	first.Compensate = []config.Task{leaf("undo first")}
	second.Compensate = []config.Task{leaf("undo second")}
	cfg := &config.Config{Servers: []config.Server{shell}, Global: global, Plays: []config.Play{
		{Name: "Repeated", Hosts: "all", Tasks: []config.Task{first, second, leaf("fail")}},
		{Name: "Repeated", Hosts: "all", Tasks: []config.Task{leaf("later")}},
	}}
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "summary.json")
	historyPath := filepath.Join(dir, "history.jsonl")
	reportPath := filepath.Join(dir, "report.html")
	for round := 0; round < 2; round++ {
		actions = nil
		tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
		tr.SetJSONSummaryPath(jsonPath)
		tr.SetHistoryFile(historyPath)
		tr.SetHTMLReportPath(reportPath)
		if err := tr.Run(); err == nil {
			t.Fatal("expected failure")
		}
		want := []string{"first", "second", "fail", "undo second", "undo first"}
		if !slices.Equal(actions, want) {
			t.Fatalf("compensation order = %v", actions)
		}
		r := tr.Summary()
		if r.FailedServers != 1 || r.Tasks.Changed != 2 || r.Tasks.Failed != 1 || r.Tasks.CompensationOK != 2 ||
			len(r.Servers[0].Plays) != 1 || r.Servers[0].Plays[0].Status != "failed" || r.Servers[0].Plays[0].Index != 1 {
			t.Fatalf("unexpected report: %+v", r)
		}
	}
	for _, path := range []string{jsonPath, historyPath, reportPath} {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "test-secret") {
			t.Fatalf("invalid or unredacted output in %s: %v", filepath.Base(path), err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("expected private report permissions for %s", path)
		}
	}
	summaryJSON, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var wireReport struct {
		Tasks map[string]json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal(summaryJSON, &wireReport); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"ok", "changed", "failed", "skipped"} {
		if _, ok := wireReport.Tasks[field]; !ok {
			t.Fatalf("execution report omitted tasks.%s", field)
		}
	}
	html, _ := os.ReadFile(reportPath)
	if strings.Contains(string(html), "<script>") || !strings.Contains(string(html), "&lt;script&gt;") {
		t.Fatal("report did not escape the failure message")
	}
	history, err := os.Open(historyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	lines := bufio.NewScanner(history)
	var count int
	for lines.Scan() {
		var record ExecutionHistory
		if err := json.Unmarshal(lines.Bytes(), &record); err != nil || record.Summary.Version != 2 ||
			strings.Contains(lines.Text(), `"config"`) || strings.Contains(lines.Text(), `"environment"`) {
			t.Fatalf("invalid history line: %v", err)
		}
		count++
	}
	if count != 2 || lines.Err() != nil {
		t.Fatalf("expected two JSONL records, got %d: %v", count, lines.Err())
	}

	actions = nil
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	tr := NewTaskRunner(cfg, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.RunWithContext(canceled); err == nil || tr.Summary().Status != "stopped" || len(actions) != 0 {
		t.Fatal("cancellation should leave a stopped report")
	}
	tr = NewTaskRunner(&config.Config{Plays: []config.Play{{Name: "Empty", Hosts: "all"}}}, time.Second, logger.NewDiscardLogger(), 1, nil)
	if err := tr.Run(); err == nil || tr.Summary().Status != "no_targets" {
		t.Fatal("no targets should leave a distinct unsuccessful report")
	}
}
