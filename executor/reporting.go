package executor

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// ExecutionSummaryJSON is the shared report for console, JSON, history and HTML.
type ExecutionSummaryJSON struct {
	Version        int                 `json:"schema_version"`
	Timestamp      string              `json:"timestamp"`
	Status         string              `json:"status"`
	CheckMode      bool                `json:"check_mode"`
	TotalServers   int                 `json:"total_servers"`
	SuccessServers int                 `json:"success_servers"`
	FailedServers  int                 `json:"failed_servers"`
	Unreachable    int                 `json:"unreachable_servers"`
	StoppedServers int                 `json:"stopped_servers"`
	Servers        []ServerSummaryJSON `json:"servers"`
	Statistics     ExecutionStatistics `json:"statistics"`
	Tasks          TaskCounts          `json:"tasks"`
}

type ServerSummaryJSON struct {
	AssetID     int64              `json:"asset_id,omitempty"`
	Name        string             `json:"name,omitempty"`
	IP          string             `json:"ip"`
	Port        int                `json:"port,omitempty"`
	User        string             `json:"user"`
	Status      string             `json:"status"`
	Unreachable bool               `json:"unreachable,omitempty"`
	Plays       []PlaySummaryJSON  `json:"plays"`
	Errors      []ErrorSummaryJSON `json:"errors,omitempty"`
}

func (server ServerSummaryJSON) Endpoint() string {
	if server.Port == 0 {
		return server.IP
	}
	return net.JoinHostPort(server.IP, strconv.Itoa(server.Port))
}

func (server ServerSummaryJSON) Label() string {
	if server.Name == "" {
		return server.Endpoint()
	}
	return server.Name + " (" + server.Endpoint() + ")"
}

type PlaySummaryJSON struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type ErrorSummaryJSON struct {
	PlayIndex int    `json:"play_index"`
	Play      string `json:"play"`
	Error     string `json:"error"`
}

type ExecutionStatistics struct {
	TotalPlays int    `json:"total_plays"`
	TotalTasks int    `json:"total_tasks"`
	StartTime  string `json:"start_time"`
	EndTime    string `json:"end_time"`
	Duration   string `json:"duration"`
	DurationMS int64  `json:"duration_ms"`
}

// TaskCounts counts task outcomes, including individual hosts and nested tasks.
type TaskCounts struct {
	OK                  int `json:"ok"`
	Changed             int `json:"changed"`
	Failed              int `json:"failed"`
	Skipped             int `json:"skipped"`
	Stopped             int `json:"stopped"`
	CompensationOK      int `json:"compensation_ok"`
	CompensationFailed  int `json:"compensation_failed"`
	CompensationSkipped int `json:"compensation_skipped"`
	CompensationStopped int `json:"compensation_stopped"`
}

type ExecutionHistory struct {
	Timestamp string               `json:"timestamp"`
	Summary   ExecutionSummaryJSON `json:"summary"`
}

func (tr *TaskRunner) makeSummary(results map[string]*serverExecutionResult, start, end time.Time, status string) ExecutionSummaryJSON {
	duration := end.Sub(start)
	summary := ExecutionSummaryJSON{
		Version: 2, Timestamp: start.UTC().Format(time.RFC3339Nano), Status: status, CheckMode: tr.checkMode,
		TotalServers: len(results), Servers: make([]ServerSummaryJSON, 0, len(results)), Tasks: tr.counts.counts,
		Statistics: ExecutionStatistics{
			TotalPlays: len(tr.config.Plays), StartTime: start.UTC().Format(time.RFC3339Nano),
			EndTime: end.UTC().Format(time.RFC3339Nano), Duration: duration.String(), DurationMS: duration.Milliseconds(),
		},
	}
	for _, play := range tr.config.Plays {
		summary.Statistics.TotalTasks += len(play.Tasks)
	}
	keys := make([]string, 0, len(results))
	for key := range results {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		result := results[key]
		server := result.target
		server.Status = statusSuccess
		if result.failed {
			server.Status = plugin.StatusFailed
			summary.FailedServers++
		} else if result.stopped {
			server.Status = statusStopped
			summary.StoppedServers++
		} else {
			summary.SuccessServers++
		}
		server.Unreachable = result.unreachable
		if server.Unreachable {
			summary.Unreachable++
		}
		server.Plays = result.plays
		server.Errors = result.errors
		summary.Servers = append(summary.Servers, server)
	}
	return summary
}

// Summary returns the retained report after Run or RunWithContext returns.
func (tr *TaskRunner) Summary() ExecutionSummaryJSON {
	return tr.summary
}

func (tr *TaskRunner) report(summary ExecutionSummaryJSON) error {
	tr.logger.Infof("RECAP [%s] hosts=%d ok=%d failed=%d unreachable=%d stopped=%d duration=%s",
		summary.Status, summary.TotalServers, summary.SuccessServers, summary.FailedServers,
		summary.Unreachable, summary.StoppedServers, summary.Statistics.Duration)
	counts := summary.Tasks
	tr.logger.Infof("TASKS ok=%d changed=%d failed=%d skipped=%d stopped=%d", counts.OK, counts.Changed, counts.Failed, counts.Skipped, counts.Stopped)
	if counts.CompensationOK+counts.CompensationFailed+counts.CompensationSkipped+counts.CompensationStopped > 0 {
		tr.logger.Infof("COMPENSATION ok=%d failed=%d skipped=%d stopped=%d", counts.CompensationOK, counts.CompensationFailed, counts.CompensationSkipped, counts.CompensationStopped)
	}
	for _, server := range summary.Servers {
		tr.logger.Infof("  %s · %s · %d play(s)", server.Label(), server.Status, len(server.Plays))
		for _, failure := range server.Errors {
			tr.logger.Errorf("    [%d] %s: %s", failure.PlayIndex, failure.Play, failure.Error)
		}
	}

	var reportErrors []error
	if tr.jsonSummaryPath != "" {
		if err := writeReportFile(tr.jsonSummaryPath, func(w io.Writer) error {
			encoder := json.NewEncoder(w)
			encoder.SetIndent("", "  ")
			return encoder.Encode(summary)
		}); err != nil {
			reportErrors = append(reportErrors, fmt.Errorf("write JSON summary: %w", err))
		}
	}
	if tr.historyFile != "" {
		if err := appendHistory(tr.historyFile, summary); err != nil {
			reportErrors = append(reportErrors, fmt.Errorf("append execution history: %w", err))
		}
	}
	if tr.htmlReportPath != "" {
		if err := WriteHTMLReport(tr.htmlReportPath, "FleetKite execution report", summary); err != nil {
			reportErrors = append(reportErrors, fmt.Errorf("write HTML report: %w", err))
		}
	}
	return errors.Join(reportErrors...)
}

func appendHistory(path string, summary ExecutionSummaryJSON) error {
	payload, err := json.Marshal(ExecutionHistory{Timestamp: summary.Timestamp, Summary: summary})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return err
	}
	_, err = file.Write(append(payload, '\n'))
	return errors.Join(err, file.Close())
}

func writeReportFile(path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".fleetkite-report-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := write(file); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// WriteHTMLReport writes a standalone report using escaped execution data.
func WriteHTMLReport(path, title string, summary ExecutionSummaryJSON) error {
	return writeReportFile(path, func(w io.Writer) error { return RenderHTMLReport(w, title, summary) })
}

func RenderHTMLReport(w io.Writer, title string, summary ExecutionSummaryJSON) error {
	return reportTemplate.Execute(w, struct {
		Title string
		ExecutionSummaryJSON
	}{title, summary})
}

var reportTemplate = template.Must(template.New("report").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<title>{{.Title}}</title><style>
body{font:15px system-ui,sans-serif;max-width:1040px;margin:36px auto;padding:0 20px;background:#f6f8fb;color:#162235}
h1{font-size:28px;margin:0 0 8px} h2{font-size:19px} small,p{color:#475569} .summary{display:flex;flex-wrap:wrap;gap:12px}
.metric{padding:12px 16px;border:1px solid #d8e1ee;border-radius:8px;background:white}.metric strong{display:block;font-size:23px}
article{background:white;padding:12px 16px;border:1px solid #d8e1ee;border-radius:8px;margin:8px 0}
summary{cursor:pointer} table{border-collapse:collapse;width:100%;margin:10px 0}td,th{text-align:left;padding:6px;border-bottom:1px solid #e2e8f0}
.badge{font-weight:700}.error{overflow-wrap:anywhere;white-space:pre-wrap;color:#991b1b}
@media print{body{margin:0;background:white}article{break-inside:avoid}}
</style></head><body>
<h1>{{.Title}}</h1>
<p><strong>{{.Status}}</strong> · {{.Statistics.StartTime}} · {{.Statistics.Duration}}{{if .CheckMode}} · Check mode{{end}}</p>
<div class="summary">
<div class="metric"><strong>{{.TotalServers}}</strong>Target hosts</div><div class="metric"><strong>{{.SuccessServers}}</strong>Succeeded</div>
<div class="metric"><strong>{{.FailedServers}}</strong>Failed</div><div class="metric"><strong>{{.Unreachable}}</strong>Connection failures</div>
<div class="metric"><strong>{{.StoppedServers}}</strong>Stopped</div>
</div>
<h2>Task outcomes</h2><p>OK {{.Tasks.OK}} · Changed {{.Tasks.Changed}} · Failed {{.Tasks.Failed}} · Skipped {{.Tasks.Skipped}} · Stopped {{.Tasks.Stopped}}</p>
{{if or .Tasks.CompensationOK .Tasks.CompensationFailed .Tasks.CompensationSkipped .Tasks.CompensationStopped}}<p>Compensation: OK {{.Tasks.CompensationOK}} · Failed {{.Tasks.CompensationFailed}} · Skipped {{.Tasks.CompensationSkipped}} · Stopped {{.Tasks.CompensationStopped}}</p>{{end}}
<h2>Host results</h2>
{{range .Servers}}<article><details{{if eq .Status "failed"}} open{{end}}><summary><strong>{{.Label}}</strong> · <span class="badge">{{.Status}}</span>{{if .Unreachable}} · connection failed{{end}}</summary>
<table><thead><tr><th>Play</th><th>Result</th></tr></thead><tbody>{{range .Plays}}<tr><td>{{.Index}}. {{.Name}}</td><td>{{.Status}}</td></tr>{{end}}</tbody></table>
{{range .Errors}}<p class="error">{{.PlayIndex}}. {{.Play}} · {{.Error}}</p>{{end}}
</details></article>{{else}}<p>No per-host results recorded.</p>{{end}}
</body></html>`))
