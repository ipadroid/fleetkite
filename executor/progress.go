package executor

import (
	"context"
	"sync"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

const (
	eventPlayStart = "play_start"
	eventPlayEnd   = "play_end"
	eventHostStart = "host_start"
	eventHostEnd   = "host_end"
	eventTaskStart = "task_start"
	eventTaskEnd   = "task_end"
	eventOutput    = "output"

	statusSuccess   = "success"
	statusStopped   = "stopped"
	statusRunning   = "running"
	statusNoTargets = "no_targets"
)

// ProgressEvent defines a rich progress event including diff and line details
type ProgressEvent struct {
	Phase    string `json:"phase,omitempty"`
	TaskID   string `json:"task_id,omitempty"`
	Type     string `json:"type"`
	Host     string `json:"host,omitempty"`
	AssetID  int64  `json:"asset_id,omitempty"`
	HostName string `json:"host_name,omitempty"`
	HostPort int    `json:"host_port,omitempty"`
	HostUser string `json:"host_user,omitempty"`
	Play     string `json:"play,omitempty"`
	Task     string `json:"task,omitempty"`
	Status   string `json:"status,omitempty"`
	Line     string `json:"line,omitempty"`
	Diff     string `json:"diff,omitempty"`
	Err      string `json:"err,omitempty"`
}

// ProgressEventCallback defines a callback function for structured progress events
type ProgressEventCallback func(event ProgressEvent)

type taskOutcomeAccumulator struct {
	mu     sync.Mutex
	counts TaskCounts
}

func (a *taskOutcomeAccumulator) record(event ProgressEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := &a.counts
	if event.Phase == "compensation" {
		switch event.Status {
		case plugin.StatusOk, plugin.StatusChanged:
			c.CompensationOK++
		case plugin.StatusFailed:
			c.CompensationFailed++
		case plugin.StatusSkipped:
			c.CompensationSkipped++
		case statusStopped:
			c.CompensationStopped++
		}
		return
	}
	switch event.Status {
	case plugin.StatusOk:
		c.OK++
	case plugin.StatusChanged:
		c.Changed++
	case plugin.StatusFailed:
		c.Failed++
	case plugin.StatusSkipped:
		c.Skipped++
	case statusStopped:
		c.Stopped++
	}
}

func (tr *TaskRunner) notifyProgress(eventType, host, play, task, status, line, diffText, errStr string) {
	tr.notifyProgressEvent(ProgressEvent{Type: eventType, Host: host, Play: play, Task: task,
		Status: status, Line: line, Diff: diffText, Err: errStr})
}

func (tr *TaskRunner) notifyHostProgress(server config.Server, event ProgressEvent) {
	event.Host, event.HostPort, event.HostUser = server.IP, server.Port, server.User
	event.AssetID, event.HostName = server.AssetID, server.AssetName
	tr.notifyProgressEvent(event)
}

func (tr *TaskRunner) notifyProgressEvent(event ProgressEvent) {
	if tr.counts != nil && event.Type == eventTaskEnd {
		tr.counts.record(event)
	}
	event.Line = tr.logger.Redact(event.Line)
	event.Diff = tr.logger.Redact(event.Diff)
	event.Err = tr.logger.Redact(event.Err)
	if tr.progressEventCb != nil {
		tr.progressEventCb(event)
	}
}

type playProgressKey struct{}

func (tr *TaskRunner) executeTaskWithProgress(ctx context.Context, sshClient *util.SSHClient, server config.Server, task config.Task, vs *plugin.VariableStore, notifiedHandlers map[string]bool) error {
	play, reporting := ctx.Value(playProgressKey{}).(string)
	if !reporting || (tr.progressEventCb == nil && tr.counts == nil && len(task.Compensate) == 0) {
		_, err := tr.executeTaskContext(ctx, sshClient, server, task, vs, notifiedHandlers)
		return err
	}

	phase, _ := ctx.Value(compensationPhaseKey{}).(string)
	event := ProgressEvent{Phase: phase, TaskID: task.ExecutionID, Type: eventTaskStart, Play: play, Task: task.Name, Status: statusRunning}
	tr.notifyHostProgress(server, event)
	result, err := tr.executeTaskContext(ctx, sshClient, server, task, vs, notifiedHandlers)
	event.Type = eventTaskEnd
	event.Status = plugin.StatusSkipped
	if result != nil {
		event.Status, event.Line = result.Status, result.Msg
		event.Diff, _ = result.Data["diff"].(string)
	}
	if err != nil {
		event.Status, event.Err = plugin.StatusFailed, err.Error()
		if ctx.Err() != nil {
			event.Status = statusStopped
		}
	}
	tr.notifyHostProgress(server, event)
	if phase == "" && err == nil && event.Status == plugin.StatusChanged && !tr.checkMode && len(task.Compensate) > 0 {
		if stack, ok := ctx.Value(compensationKey{}).(*compensationStack); ok {
			stack.add(ctx, task, vs)
		}
	}
	return err
}

// executeBlock handles block/rescue/always structure
