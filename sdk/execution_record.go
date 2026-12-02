package sdk

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ipadroid/fleetkite/executor"
)

// ExecutionView is the display data retained for one execution.
type ExecutionView struct {
	ID             int64
	Project        string
	Started        string
	Ended          string
	Mode           string
	Duration       string
	Report         executor.ExecutionSummaryJSON
	Hosts          []*recordHost
	Failures       []recordFailure
	TaskCount      int
	HasDiff        bool
	Truncated      bool
	Partial        bool
	Log            string
	LogUnavailable bool
}

type recordHost struct {
	Summary executor.ServerSummaryJSON
	Tasks   []*recordTask
}

type recordTask struct {
	Progress
	Anchor  string
	Started string
	Ended   string
}

type recordFailure struct {
	Host string
	Task *recordTask
}

type recordHostKey struct {
	id             int64
	endpoint, user string
}

func hostRecordKey(host executor.ServerSummaryJSON) recordHostKey {
	if host.AssetID != 0 {
		return recordHostKey{id: host.AssetID}
	}
	return recordHostKey{endpoint: host.Endpoint(), user: host.User}
}

// RenderExecutionRecord writes a standalone replay from the stored report, events and log.
func (m *ExecutionManager) RenderExecutionRecord(ctx context.Context, w io.Writer, id int64) error {
	doc, err := m.buildExecutionView(ctx, id, false)
	if err != nil {
		return err
	}
	return executionRecordTemplate.Execute(w, doc)
}

// ReadExecutionView returns the same sanitized execution data as the standalone report,
// including saved checkpoints and the current log tail while a run is in progress.
func (m *ExecutionManager) ReadExecutionView(ctx context.Context, id int64) (ExecutionView, error) {
	return m.buildExecutionView(ctx, id, true)
}

func (m *ExecutionManager) buildExecutionView(ctx context.Context, id int64, partial bool) (ExecutionView, error) {
	var doc ExecutionView
	execution, err := m.GetExecution(ctx, id)
	if err != nil {
		return doc, err
	}
	if execution.EndedAt == nil && !partial {
		return doc, fmt.Errorf("execution %d is not finished", id)
	}
	details, err := m.ReadDetails(id)
	if err != nil {
		return doc, err
	}
	doc = ExecutionView{
		ID: id, Project: fmt.Sprintf("项目 #%d", execution.ProjectID),
		Started: execution.StartedAt.Local().Format("2006-01-02 15:04:05 MST"),
		Mode:    "未记录", Partial: execution.EndedAt == nil,
	}
	report := executor.ExecutionSummaryJSON{Status: execution.Status}
	if execution.EndedAt != nil {
		report, err = executionReport(execution, details)
		if err != nil {
			return doc, err
		}
		doc.Ended = execution.EndedAt.Local().Format("2006-01-02 15:04:05 MST")
		doc.Duration = execution.EndedAt.Sub(execution.StartedAt).Round(time.Millisecond).String()
	}
	doc.Report = report
	if execution.ProjectID == 0 {
		doc.Project = "即席命令"
	} else if project, err := m.store.GetProject(execution.ProjectID); err == nil {
		doc.Project = project.Name
	}
	if report.Timestamp != "" && report.Version >= 2 {
		doc.Mode = "正式执行"
		if report.CheckMode {
			doc.Mode = "预演（Check mode）"
		}
	}
	doc.addProgress(details)
	doc.Log, err = m.readLog(execution)
	doc.LogUnavailable = err != nil || doc.Log == ""
	return doc, nil
}

// WriteExecutionRecord renders to a private temporary file and replaces the destination on success.
func (m *ExecutionManager) WriteExecutionRecord(ctx context.Context, path string, id int64) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".fleetkite-execution-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := m.RenderExecutionRecord(ctx, file, id); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (doc *ExecutionView) addProgress(details *ExecutionDetails) {
	hostByKey := make(map[recordHostKey]*recordHost)
	addHost := func(summary executor.ServerSummaryJSON) *recordHost {
		host := &recordHost{Summary: summary}
		hostByKey[hostRecordKey(summary)] = host
		doc.Hosts = append(doc.Hosts, host)
		return host
	}
	for _, summary := range doc.Report.Servers {
		addHost(summary)
	}
	if details == nil {
		return
	}
	doc.Truncated = details.Truncated
	doc.Partial = doc.Partial || details.Partial

	type taskKey struct {
		host           *recordHost
		id, play, name string
	}
	waiting := make(map[taskKey][]*recordTask)
	for _, event := range details.Events {
		summary := executor.ServerSummaryJSON{
			AssetID: event.AssetID, Name: event.HostName, IP: event.Host, Port: event.HostPort, User: event.HostUser,
		}
		host := hostByKey[hostRecordKey(summary)]
		if host == nil {
			host = addHost(summary)
		}
		switch event.Type {
		case "host_start":
			if doc.Partial && host.Summary.Status != "failed" {
				host.Summary.Status = "running"
			}
		case "host_end":
			if host.Summary.Status == "" || (doc.Partial && host.Summary.Status != "failed") {
				host.Summary.Status = event.Status
			}
		}
		if event.Type != "task_start" && event.Type != "task_end" {
			continue
		}

		key := taskKey{host: host, id: event.TaskID, play: event.Play, name: event.Task}
		pending := waiting[key]
		var task *recordTask
		if event.Type == "task_end" && len(pending) > 0 {
			task = pending[0]
			waiting[key] = pending[1:]
		} else {
			doc.TaskCount++
			task = &recordTask{Anchor: fmt.Sprintf("task-%d", doc.TaskCount)}
			host.Tasks = append(host.Tasks, task)
		}
		task.Progress = event
		doc.HasDiff = doc.HasDiff || event.Diff != ""
		if event.Type == "task_start" {
			task.Started = recordTime(event.Timestamp)
			waiting[key] = append(pending, task)
		} else {
			task.Ended = recordTime(event.Timestamp)
			if event.Status == "failed" {
				doc.Failures = append(doc.Failures, recordFailure{Host: host.Summary.Label(), Task: task})
			}
		}
	}
}

func recordTime(value string) string {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	return parsed.Local().Format("15:04:05")
}

func recordStatus(status string) string {
	switch status {
	case "success", "ok":
		return "成功"
	case "changed":
		return "已变更"
	case "failed":
		return "失败"
	case "skipped":
		return "已跳过"
	case "stopped":
		return "已中止"
	case "running":
		return "进行中"
	case "interrupted":
		return "已中断"
	default:
		return "未记录"
	}
}

//go:embed execution_record.html
var executionRecordHTML string

var executionRecordTemplate = template.Must(template.New("execution-record").
	Funcs(template.FuncMap{"status": recordStatus}).Parse(executionRecordHTML))
