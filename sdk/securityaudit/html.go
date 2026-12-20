package securityaudit

import (
	"bytes"
	"html/template"
)

func hostHasAuditDetail(h HostReport) bool {
	if h.ScoreUnavailable || h.CompletedChecks > 0 || h.ApplicableChecks > 0 {
		return true
	}
	for _, f := range h.Findings {
		if f.Status != "" {
			return true
		}
	}
	return false
}

func reportScoreUnavailable(r Report) bool {
	if r.ScoreUnavailable {
		return true
	}
	if r.ScoredHosts > 0 || len(r.Hosts) == 0 {
		return false
	}
	for _, h := range r.Hosts {
		if !h.ScoreUnavailable {
			return false
		}
	}
	return true
}

func reportHasAuditDetail(r Report) bool {
	if r.ScoreUnavailable || r.ScoredHosts > 0 {
		return true
	}
	for _, h := range r.Hosts {
		if hostHasAuditDetail(h) {
			return true
		}
	}
	return false
}

func countHostFindingsByStatus(h HostReport, status string) int {
	n := 0
	for _, f := range h.Findings {
		if f.Status == status {
			n++
		}
	}
	return n
}

func countReportFindingsByStatus(r Report, status string) int {
	n := 0
	for _, h := range r.Hosts {
		n += countHostFindingsByStatus(h, status)
	}
	return n
}

func reportCompletedChecks(r Report) int {
	n := 0
	for _, h := range r.Hosts {
		n += h.CompletedChecks
	}
	return n
}

func reportApplicableChecks(r Report) int {
	n := 0
	for _, h := range r.Hosts {
		n += h.ApplicableChecks
	}
	return n
}

var htmlReportTmpl = template.Must(template.New("security_audit_report").Funcs(template.FuncMap{
	"hasHostAuditDetail":     hostHasAuditDetail,
	"reportScoreUnavailable": reportScoreUnavailable,
	"hasReportAuditDetail":   reportHasAuditDetail,
	"reportCompletedChecks":  reportCompletedChecks,
	"reportApplicableChecks": reportApplicableChecks,
	"hostIncompleteCount":    func(h HostReport) int { return countHostFindingsByStatus(h, CheckIncomplete) },
	"hostDisabledCount":      func(h HostReport) int { return countHostFindingsByStatus(h, CheckDisabled) },
	"reportIncompleteCount":  func(r Report) int { return countReportFindingsByStatus(r, CheckIncomplete) },
	"reportDisabledCount":    func(r Report) int { return countReportFindingsByStatus(r, CheckDisabled) },
	"statusBadgeClass": func(status string) string {
		switch status {
		case CheckChecked:
			return "badge-status-checked"
		case CheckIncomplete:
			return "badge-status-incomplete"
		case CheckDisabled:
			return "badge-status-disabled"
		default:
			return "badge-info"
		}
	},
	"statusLabel": func(status string) string {
		switch status {
		case CheckChecked:
			return "已判定"
		case CheckIncomplete:
			return "未完成"
		case CheckDisabled:
			return "已禁用"
		default:
			return status
		}
	},
	"severityLabel": func(sev string) string {
		switch sev {
		case SeverityHigh:
			return "高危"
		case SeverityMedium:
			return "中危"
		case SeverityLow:
			return "低危"
		case SeverityInfo:
			return "信息"
		case SeverityPass:
			return "安全"
		default:
			return sev
		}
	},
	"gradeLabel": func(g string) string {
		switch g {
		case GradeExcellent:
			return "优秀"
		case GradeGood:
			return "良好"
		case GradeWarning:
			return "需关注"
		case GradeCritical:
			return "高危"
		case GradeUnreachable:
			return "不可达"
		default:
			return g
		}
	},
}).Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>FleetKite 安全体检报告 #{{.ID}}</title>
<style>
  :root {
    --bg: #f6f8fb;
    --card: #ffffff;
    --border: #e2e8f0;
    --text: #0f172a;
    --muted: #64748b;
    --high: #dc2626;
    --high-bg: #fef2f2;
    --medium: #d97706;
    --medium-bg: #fffbeb;
    --low: #2563eb;
    --low-bg: #eff6ff;
    --pass: #16a34a;
    --pass-bg: #f0fdf4;
    --info: #475569;
    --info-bg: #f1f5f9;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 28px 20px 48px;
    background: var(--bg);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "PingFang SC", "Microsoft YaHei", sans-serif;
    line-height: 1.5;
  }
  .container { max-width: 1080px; margin: 0 auto; }
  .header {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 14px;
    padding: 22px 24px;
    margin-bottom: 18px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 16px;
    flex-wrap: wrap;
  }
  .header h1 { margin: 0 0 6px; font-size: 22px; }
  .meta { color: var(--muted); font-size: 13px; }
  .score-box {
    text-align: center;
    padding: 12px 22px;
    border-radius: 12px;
    background: #eff6ff;
    border: 1px solid #dbeafe;
  }
  .score-num { font-size: 32px; font-weight: 800; color: #1d4ed8; line-height: 1.1; }
  .score-lbl { font-size: 12px; color: var(--muted); }
  .score-box-unavailable { background: #f1f5f9; border-color: #e2e8f0; }
  .score-box-unavailable .score-num { color: var(--muted); }
  .stats {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: 12px;
    margin-bottom: 18px;
  }
  .stat {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 14px 16px;
  }
  .stat-val { font-size: 22px; font-weight: 700; }
  .stat-lbl { font-size: 12px; color: var(--muted); }
  .card {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 14px;
    padding: 18px 20px;
    margin-bottom: 16px;
  }
  .host-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    border-bottom: 1px solid var(--border);
    padding-bottom: 12px;
    margin-bottom: 14px;
    flex-wrap: wrap;
  }
  .host-title { font-size: 16px; font-weight: 700; }
  .host-sub { font-size: 12.5px; color: var(--muted); }
  .finding {
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 12px 14px;
    margin-bottom: 10px;
  }
  .finding-top { display: flex; align-items: center; gap: 8px; margin-bottom: 6px; flex-wrap: wrap; }
  .badge {
    display: inline-block;
    padding: 2px 8px;
    border-radius: 999px;
    font-size: 11.5px;
    font-weight: 600;
  }
  .badge-high { color: var(--high); background: var(--high-bg); }
  .badge-medium { color: var(--medium); background: var(--medium-bg); }
  .badge-low { color: var(--low); background: var(--low-bg); }
  .badge-pass { color: var(--pass); background: var(--pass-bg); }
  .badge-info { color: var(--info); background: var(--info-bg); }
  .badge-status-checked { color: var(--pass); background: var(--pass-bg); }
  .badge-status-incomplete { color: var(--medium); background: var(--medium-bg); }
  .badge-status-disabled { color: var(--info); background: var(--info-bg); }
  .finding-summary { font-size: 13.5px; margin-bottom: 6px; }
  .finding-rec { font-size: 12.5px; color: #334155; margin-bottom: 6px; }
  pre {
    margin: 6px 0 0;
    padding: 10px 12px;
    background: #f8fafc;
    border: 1px solid var(--border);
    border-radius: 8px;
    font-size: 12px;
    white-space: pre-wrap;
    word-break: break-word;
    overflow-x: auto;
  }
</style>
</head>
<body>
<div class="container">
  {{$report := .}}
  <div class="header">
    <div>
      <h1>FleetKite 服务器安全体检报告 #{{.ID}}</h1>
      <div class="meta">
        目标范围：{{.TargetSummary}} · 触发来源：{{.TriggerSource}}{{if .ScheduledTaskName}}（{{.ScheduledTaskName}}）{{end}} · 体检方式：{{if eq .SourceType "playbook"}}自定义巡检剧本{{if .PlaybookName}}（{{.PlaybookName}}）{{end}}{{else}}内置 8 项基线{{end}} · 状态：{{.Status}} · 耗时：{{.DurationMS}} ms
      </div>
      <div class="meta">
        开始时间：{{.StartedAt.Format "2006-01-02 15:04:05"}} · 结束时间：{{.EndedAt.Format "2006-01-02 15:04:05"}}
      </div>
    </div>
    {{if reportScoreUnavailable .}}
    <div class="score-box score-box-unavailable">
      <div class="score-num">—</div>
      <div class="score-lbl">暂无正式评分</div>
    </div>
    {{else}}
    <div class="score-box">
      <div class="score-num">{{.AverageScore}}</div>
      <div class="score-lbl">平均健康分 (0-100)</div>
    </div>
    {{end}}
  </div>

  <div class="stats">
    <div class="stat"><div class="stat-val">{{.ScannedHosts}} / {{.TotalHosts}}</div><div class="stat-lbl">已扫描 / 总主机</div></div>
    <div class="stat"><div class="stat-val" style="color:var(--high)">{{.HighCount}}</div><div class="stat-lbl">高危风险</div></div>
    <div class="stat"><div class="stat-val" style="color:var(--medium)">{{.MediumCount}}</div><div class="stat-lbl">中危风险</div></div>
    <div class="stat"><div class="stat-val" style="color:var(--low)">{{.LowCount}}</div><div class="stat-lbl">低危提示</div></div>
    <div class="stat"><div class="stat-val" style="color:var(--pass)">{{.PassCount}}</div><div class="stat-lbl">安全通过</div></div>
  </div>

  {{if hasReportAuditDetail .}}
  <div class="stats">
    <div class="stat"><div class="stat-val">{{.ScoredHosts}} / {{.TotalHosts}}</div><div class="stat-lbl">参与评分主机 / 总主机</div></div>
    <div class="stat"><div class="stat-val">{{reportCompletedChecks .}} / {{reportApplicableChecks .}}</div><div class="stat-lbl">检查覆盖（完成 / 应检）</div></div>
    <div class="stat"><div class="stat-val" style="color:var(--medium)">{{reportIncompleteCount .}}</div><div class="stat-lbl">未完成检查</div></div>
    <div class="stat"><div class="stat-val" style="color:var(--info)">{{reportDisabledCount .}}</div><div class="stat-lbl">已禁用检查</div></div>
  </div>
  {{end}}

  {{if .TopRisks}}
  <div class="card">
    <h2 style="margin:0 0 10px;font-size:15px;">重点风险摘要</h2>
    <ul style="margin:0;padding-left:18px;font-size:13px;">
      {{range .TopRisks}}<li>{{.}}</li>{{end}}
    </ul>
  </div>
  {{end}}

  {{range .Hosts}}
  <div class="card">
    <div class="host-head">
      <div>
        <div class="host-title">{{if .Name}}{{.Name}} ({{.IP}}:{{.Port}}){{else}}{{.IP}}:{{.Port}}{{end}}</div>
        <div class="host-sub">用户：{{.User}}{{if .Hostname}} · 主机名：{{.Hostname}}{{end}}{{if .OS}} · 系统：{{.OS}}{{end}} · 状态：{{.Status}}{{if hasHostAuditDetail .}} · 检查覆盖：{{.CompletedChecks}} / {{.ApplicableChecks}}{{if eq .ApplicableChecks 0}}（无适用项）{{end}}{{if gt (hostIncompleteCount .) 0}} · 未完成检查：{{hostIncompleteCount .}} 项{{end}}{{if gt (hostDisabledCount .) 0}} · 已禁用检查：{{hostDisabledCount .}} 项{{end}}{{end}}</div>
      </div>
      <div style="text-align:right;">
        {{if or .ScoreUnavailable (reportScoreUnavailable $report)}}
        <span style="font-size:20px;font-weight:700;">—</span>
        <span class="badge badge-info">未评分</span>
        {{else}}
        <span style="font-size:20px;font-weight:700;">{{.Score}} 分</span>
        <span class="badge badge-info">{{gradeLabel .Grade}}</span>
        {{end}}
      </div>
    </div>
    {{if .Error}}
      <div class="finding" style="border-color:#fecaca;background:#fef2f2;color:#991b1b;">
        扫描失败：{{.Error}}
      </div>
    {{end}}
    {{range .Findings}}
    <div class="finding">
      <div class="finding-top">
        <span class="badge badge-{{.Severity}}">{{severityLabel .Severity}}</span>
        {{if .Status}}<span class="badge {{statusBadgeClass .Status}}">{{statusLabel .Status}}</span>{{end}}
        <strong>{{.Title}}</strong>
        {{if .RemediationTemplate}}<span class="badge badge-info">支持防锁死加固模板: {{.RemediationTemplate}}</span>{{end}}
      </div>
      <div class="finding-summary">{{.Summary}}</div>
      {{if .Recommendation}}<div class="finding-rec"><strong>修复建议：</strong>{{.Recommendation}}</div>{{end}}
      {{if .Evidence}}<pre>{{.Evidence}}</pre>{{end}}
    </div>
    {{end}}
  </div>
  {{end}}
</div>
</body>
</html>
`))

// RenderHTMLReport 生成自包含离线 HTML 安全体检报告（html/template 自动转义防 XSS）。
func RenderHTMLReport(report Report) ([]byte, error) {
	var buf bytes.Buffer
	if err := htmlReportTmpl.Execute(&buf, report); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
