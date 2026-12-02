package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/sdk/store"
)

// ExecutionManager manages execution records
type ExecutionManager struct {
	store *store.Store
}

// NewExecutionManager creates a new ExecutionManager
func NewExecutionManager(s *store.Store) *ExecutionManager {
	return &ExecutionManager{store: s}
}

// CreateExecution creates a new execution record
func (m *ExecutionManager) CreateExecution(ctx context.Context, ex *Execution) (int64, error) {
	storeExec := &store.Execution{
		ProjectID:         ex.ProjectID,
		Status:            ex.Status,
		Summary:           ex.Summary,
		LogPath:           ex.LogPath,
		StartedAt:         ex.StartedAt,
		TriggerSource:     ex.TriggerSource,
		ScheduledTaskID:   ex.ScheduledTaskID,
		ScheduledTaskName: ex.ScheduledTaskName,
	}
	return m.store.CreateExecution(storeExec)
}

// GetExecution retrieves an execution by ID
func (m *ExecutionManager) GetExecution(ctx context.Context, id int64) (*Execution, error) {
	e, err := m.store.GetExecution(id)
	if err != nil {
		return nil, err
	}
	result := executionRecord(*e)
	return &result, nil
}

// ListExecutions retrieves execution records for a project
func (m *ExecutionManager) ListExecutions(ctx context.Context, projectID int64, limit int) ([]Execution, error) {
	execs, err := m.store.ListExecutions(projectID, limit)
	if err != nil {
		return nil, err
	}
	result := make([]Execution, len(execs))
	for i, e := range execs {
		result[i] = executionRecord(e)
	}
	return result, nil
}

// ListAllExecutions retrieves all execution records
func (m *ExecutionManager) ListAllExecutions(ctx context.Context, limit int) ([]Execution, error) {
	execs, err := m.store.ListAllExecutions(limit)
	if err != nil {
		return nil, err
	}
	result := make([]Execution, len(execs))
	for i, e := range execs {
		result[i] = executionRecord(e)
	}
	return result, nil
}

func executionRecord(e store.Execution) Execution {
	return executionRecordAt(e, time.Now())
}

type ExecutionHistoryPage struct {
	Records      []Execution    `json:"records"`
	StatusCounts map[string]int `json:"status_counts"`
	Page         int            `json:"page"`
	PageSize     int            `json:"page_size"`
}

// PageExecutions filters and pages executions by project and displayed status.
func (m *ExecutionManager) PageExecutions(ctx context.Context, projectID int64, status string, page int) (ExecutionHistoryPage, error) {
	now := time.Now()
	records, counts, actualPage, err := m.store.PageExecutions(ctx, projectID, status, page, now)
	if err != nil {
		return ExecutionHistoryPage{}, err
	}
	result := ExecutionHistoryPage{Records: make([]Execution, len(records)), StatusCounts: counts, Page: actualPage, PageSize: store.ExecutionHistoryPageSize}
	for i, record := range records {
		result.Records[i] = executionRecordAt(record, now)
	}
	return result, nil
}

func executionRecordAt(e store.Execution, now time.Time) Execution {
	status := e.Status
	// Keep the stored state untouched. A suspended worker may resume sending heartbeats.
	if (status == "running" || status == "queued") && e.HeartbeatNS > 0 && now.Sub(time.Unix(0, e.HeartbeatNS)) > store.ExecutionHeartbeatTimeout {
		status = "interrupted"
	}
	return Execution{
		ID:                e.ID,
		ProjectID:         e.ProjectID,
		Status:            status,
		Summary:           e.Summary,
		LogPath:           e.LogPath,
		StartedAt:         e.StartedAt,
		EndedAt:           e.EndedAt,
		CreatedAt:         e.CreatedAt,
		TriggerSource:     e.TriggerSource,
		ScheduledTaskID:   e.ScheduledTaskID,
		ScheduledTaskName: e.ScheduledTaskName,
	}
}

// UpdateExecution updates an execution record
func (m *ExecutionManager) UpdateExecution(ctx context.Context, id int64, status, summary string, endedAt *time.Time) error {
	return m.store.UpdateExecution(id, status, summary, endedAt)
}

// ReadDetails returns the final replay or the retained progress of an unfinished run.
func (m *ExecutionManager) ReadDetails(id int64) (*ExecutionDetails, error) {
	payload, checkpoints, err := m.store.ReadExecutionProgress(id)
	if err != nil || (payload == "" && len(checkpoints) == 0) {
		return nil, err
	}
	var details ExecutionDetails
	if payload != "" {
		if err := json.Unmarshal([]byte(payload), &details); err != nil {
			return nil, err
		}
	} else {
		details.Partial = true
		for _, payload := range checkpoints {
			var batch ExecutionDetails
			if err := json.Unmarshal([]byte(payload), &batch); err != nil {
				return nil, err
			}
			details.Events = append(details.Events, batch.Events...)
			details.Truncated = details.Truncated || batch.Truncated
			details.SavedAt = batch.SavedAt
		}
	}
	return &details, nil
}

// checkpoint copies only the events added since the last committed batch.
func (r *executionReplay) checkpoint(offset int, wasTruncated bool, at time.Time) (ExecutionDetails, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	batch := ExecutionDetails{
		Events:    slices.Clone(r.details.Events[offset:]),
		Truncated: r.details.Truncated,
		SavedAt:   at.UTC().Format(time.RFC3339Nano),
	}
	return batch, len(batch.Events) > 0 || batch.Truncated != wasTruncated
}

type executionReplay struct {
	mu          sync.Mutex
	details     ExecutionDetails
	diffBytes   int
	outputBytes int
	keepOutput  bool
}

func (r *executionReplay) record(p Progress) {
	switch p.Type {
	case "host_start", "host_end", "task_start", "task_end":
	default:
		return
	}
	const eventLimit = 8000
	const totalDiffLimit = 4 << 20
	const singleDiffLimit = 256 << 10
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.details.Events) >= eventLimit {
		r.details.Truncated = true
		return
	}
	limit := func(value string, count int) string {
		if len(value) <= count {
			return value
		}
		r.details.Truncated = true
		return strings.ToValidUTF8(value[:count], "")
	}
	// Plain console output is stored separately. Replay retains statuses, errors and diffs.
	if (p.Type == "task_end" && (r.keepOutput || p.Status == "failed")) || (p.Type == "host_end" && p.Status == "stopped") {
		p.Line = limit(p.Line, min(8<<10, (256<<10)-r.outputBytes))
		r.outputBytes += len(p.Line)
	} else {
		p.Line = ""
	}
	p.Host = limit(p.Host, 256)
	p.HostName, p.HostUser = limit(p.HostName, 256), limit(p.HostUser, 256)
	p.Task, p.Play, p.TaskID = limit(p.Task, 512), limit(p.Play, 512), limit(p.TaskID, 2048)
	p.Err = limit(p.Err, 2048)
	p.Diff = limit(p.Diff, min(singleDiffLimit, totalDiffLimit-r.diffBytes))
	r.diffBytes += len(p.Diff)
	r.details.Events = append(r.details.Events, p)
}

// Report reads the shared Core report from a completed execution.
func (m *ExecutionManager) Report(ctx context.Context, id int64) (executor.ExecutionSummaryJSON, error) {
	execution, err := m.GetExecution(ctx, id)
	if err != nil {
		return executor.ExecutionSummaryJSON{}, err
	}
	if execution.Status == "running" || execution.EndedAt == nil {
		return executor.ExecutionSummaryJSON{}, fmt.Errorf("execution %d is not finished", id)
	}
	details, err := m.ReadDetails(id)
	if err != nil {
		return executor.ExecutionSummaryJSON{}, err
	}
	return executionReport(execution, details)
}

func executionReport(execution *Execution, details *ExecutionDetails) (executor.ExecutionSummaryJSON, error) {
	if details != nil && details.Report != nil {
		return *details.Report, nil
	}
	var summary ExecutionSummary
	if err := json.Unmarshal([]byte(execution.Summary), &summary); err != nil {
		return executor.ExecutionSummaryJSON{}, err
	}
	if summary.Result != nil {
		return *summary.Result, nil
	}
	duration := execution.EndedAt.Sub(execution.StartedAt)
	return executor.ExecutionSummaryJSON{
		Version: 2, Status: execution.Status,
		Tasks: executor.TaskCounts{OK: summary.OK, Changed: summary.Changed, Failed: summary.Failed},
		Statistics: executor.ExecutionStatistics{
			StartTime: execution.StartedAt.UTC().Format(time.RFC3339),
			EndTime:   execution.EndedAt.UTC().Format(time.RFC3339),
			Duration:  duration.String(), DurationMS: duration.Milliseconds(),
		},
	}, nil
}
