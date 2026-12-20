package securityaudit

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/ipadroid/fleetkite/internal/auditplan"
)

// PlanReadScript selects the fixed collector for one validated, enabled task.
func PlanReadScript(o auditplan.BuiltinOptions) string {
	if !auditplan.IsProductionCheck(o.Check) {
		return PlanScript(o.Check)
	}
	p := o.Production
	if s := productionBusinessScript(o.Check, p.Target, p.Expected, p.Limit); s != "" {
		return s
	}
	return productionSystemScript(o.Check, p.Target, p.Limit)
}

// PlanScript accepts only catalogue IDs. Each read has its own output and
// trailer, so an untrusted line can never create a second finding.
func PlanScript(id string) string {
	for _, s := range builtinAuditSnippets {
		if s.id == id && id != FindingSystemHealth {
			script := strings.TrimPrefix(s.script, "echo \"===FK_AUDIT:"+s.id+"===\"\n")
			if id == FindingPendingUpdates {
				script = cacheAgeScript + script
			}
			return script
		}
	}
	if id == "os_lifecycle" {
		return lifecycleScript
	}
	if s := standardSecurityScript(id); s != "" {
		return s
	}
	return standardHealthScript(id)
}

// Report local metadata freshness separately from package counts. Use the
// newest known metadata file; no package manager update or refresh is run.
const cacheAgeScript = `if [ -r /var/lib/update-notifier/updates-available ]; then
  stamp=$(stat -c %Y /var/lib/update-notifier/updates-available 2>/dev/null)
elif command -v apt-get >/dev/null 2>&1; then
  stamp=$(stat -c %Y /var/lib/apt/lists/*Release 2>/dev/null | sort -nr | head -n 1)
else
  stamp=$(stat -c %Y /var/cache/dnf/*/repodata/repomd.xml /var/cache/yum/*/*/*/repomd.xml 2>/dev/null | sort -nr | head -n 1)
fi
now=$(date +%s)
if [ "$stamp" -gt 0 ] 2>/dev/null && [ "$now" -ge "$stamp" ] 2>/dev/null; then
  if [ "$((now-stamp))" -gt 604800 ]; then echo CACHE=stale; else echo CACHE=recent; fi
else
  echo CACHE=unknown
fi
`

func PlanFinding(o auditplan.BuiltinOptions, raw string) Finding {
	var f Finding
	switch {
	case auditplan.IsProductionCheck(o.Check):
		p := o.Production
		f = productionBusinessFinding(o.Check, raw, p.Expected, p.Limit)
		if f.ID == "" {
			f = productionSystemFinding(o.Check, raw, p.Expected, p.Limit)
		}
	case isValidBuiltinCheckID(o.Check) && o.Check != FindingSystemHealth:
		p := DefaultAuditPolicy()
		p.AllowedPorts = o.AllowedPorts
		if o.SSHMedium > 0 {
			p.SSHBruteforceMedium, p.SSHBruteforceHigh = o.SSHMedium, o.SSHHigh
		}
		if o.CPU > 0 {
			p.HighCPUPercent = o.CPU
		}
		if o.PortCount > 0 {
			p.ExposedPortsMediumCount = o.PortCount
		}
		cache := ""
		if o.Check == FindingPendingUpdates && strings.HasPrefix(raw, "CACHE=") {
			cache, raw, _ = strings.Cut(raw, "\n")
			if strings.HasPrefix(raw, "CACHE=") || strings.Contains(raw, "\nCACHE=") {
				cache = "CACHE=unknown"
			}
		}
		if o.Check == FindingSSHConfig {
			lines := strings.Split(raw, "\n")
			for i, l := range lines {
				lines[i], _, _ = strings.Cut(l, "#")
			}
			raw = strings.Join(lines, "\n")
		}
		f = parseBuiltinFinding(o.Check, strings.TrimSpace(raw), 0, p)
		switch o.Check {
		case FindingFirewallFail2ban:
			f.Evidence = "依据本机防护服务与进程状态，不验证实际流量过滤效果。"
		case FindingExposedPorts:
			if f.Status == CheckIncomplete {
				f.Evidence = "监听表不完整，未保留无法识别的输出。"
			}
		case FindingPendingUpdates:
			f.Evidence = "仅核对本地缓存，不刷新软件源。"
			if cache == "CACHE=recent" {
				f.Evidence += " 最近一份元数据在七天内。"
			}
			if cache != "CACHE=recent" {
				f.Status = CheckIncomplete
				f.Evidence += " 元数据超过七天或无法确认时间。"
				if f.Severity == SeverityPass {
					f.Severity = SeverityInfo
					f.Summary = "无法确认更新缓存仍有效，需复核。"
				}
			}
		}
		// In the legacy evaluator only the high-CPU-only branch is medium.
		// Keep the signal as a health hint without charging a security penalty.
		if o.Check == FindingPersistenceCheck && f.Severity == SeverityMedium {
			f.Severity = SeverityInfo
			f.Summary = "健康提示 · " + f.Summary
		}
		if f.Status == "" {
			f.Status = CheckChecked
		}
	case o.Check == "os_lifecycle":
		f = lifecycleFinding(raw, time.Now().UTC())
	case standardSecurityScript(o.Check) != "":
		f = standardSecurityFinding(o.Check, raw)
	default:
		f = standardHealthFinding(o.Check, raw)
	}
	if strings.TrimSpace(raw) == "" || f.ID != o.Check || f.Severity == "" {
		return Finding{ID: o.Check, Status: CheckIncomplete, Severity: SeverityInfo, Summary: "未获得有效的检查数据"}
	}
	return f
}

// Bound even trusted, locally generated verdict text before it reaches a report.
func PlanVerdict(f Finding) auditplan.Verdict {
	clean := func(s string, n int) string {
		s = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, s)
		return truncateEvidence(s, n)
	}
	return auditplan.Verdict{Version: 1, Severity: f.Severity, Summary: clean(f.Summary, 256), Evidence: clean(f.Evidence, 1024), Recommendation: clean(f.Recommendation, 1024)}
}

const lifecycleScript = `test -r /etc/os-release || exit 1
grep -E '^(ID|VERSION_ID)=' /etc/os-release`

// Ubuntu publishes months, not days. Defer during the boundary month.
// Rocky dates refer to the major release; we cannot infer minor patch status.
func lifecycleFinding(raw string, now time.Time) Finding {
	f := Finding{ID: "os_lifecycle", Category: CategorySystem, Title: "系统支持周期", Status: CheckIncomplete, Severity: SeverityInfo, Summary: "发行版未知或离线支持周期数据已过期"}
	const revision = "2026-12-20"
	const through = "2027-06-30"
	date := now.UTC().Format("2006-01-02")
	f.Evidence = "离线数据 " + revision + "，有效至 " + through
	if date < revision || date > through {
		return f
	}
	fields := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || (k != "ID" && k != "VERSION_ID") {
			return f
		}
		if _, dup := fields[k]; dup {
			return f
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == 39) && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		fields[k] = v
	}
	version := fields["VERSION_ID"]
	var source, scope, end string
	switch fields["ID"] {
	case "ubuntu":
		source = "https://ubuntu.com/about/release-cycle"
		scope = "Ubuntu 标准安全维护（不含 Pro/ESM）"
		end = map[string]string{"18.04": "2023-05", "20.04": "2025-05", "22.04": "2027-05", "24.04": "2029-05", "26.04": "2031-05", "26.10": "2027-07"}[version]
	case "rocky":
		source = "https://docs.rockylinux.org/releases/"
		scope = "Rocky Linux 主版本维护（不代表小版本已更新）"
		major, minor, hasMinor := strings.Cut(version, ".")
		if hasMinor && (minor == "" || len(minor) > 2 || strings.Trim(minor, "0123456789") != "") {
			return f
		}
		end = map[string]string{"8": "2029-05-31", "9": "2032-05-31", "10": "2035-05-31"}[major]
	}
	if end == "" {
		return f
	}
	f.Evidence += fmt.Sprintf(" · %s %s · 截止 %s · %s", scope, version, end, source)
	if len(end) == 7 {
		date = date[:7]
		if date == end {
			f.Summary = "处于维护截止月份，需复核具体日期"
			return f
		}
	}
	f.Status = CheckChecked
	f.Severity, f.Summary = SeverityPass, "仍在所核对的发行版维护周期内"
	if date > end {
		f.Severity, f.Summary = SeverityMedium, "已超出所核对的发行版维护周期"
		f.Recommendation = "核对延长维护合同或规划升级。"
	}
	return f
}

const BaselineScoreVersion = "baseline-v1"

// FinalizePlanFindings partitions by trusted catalogue ID, never by the
// user-editable audit ID. External checks default to the security dimension.
func FinalizePlanFindings(h *HostReport, findings []Finding) {
	h.ScoreVersion = BaselineScoreVersion
	var health, security []Finding
	for i := range findings {
		f := &findings[i]
		f.Dimension = "security"
		group := &security
		switch f.CheckID {
		case FindingSystemHealth, "filesystem_health", "time_sync", "reboot_required", "critical_services", "backup_freshness", "log_anomalies":
			f.Dimension = "health"
			group = &health
		}
		if f.Status != CheckDisabled {
			*group = append(*group, *f)
		}
	}
	h.HealthScore, h.SecurityScore = dimensionScore(health), dimensionScore(security)
	FinalizeHostFindings(h, findings)
}

func dimensionScore(items []Finding) *int {
	if len(items) == 0 {
		return nil
	}
	for _, f := range items {
		if f.Status != CheckChecked {
			return nil
		}
	}
	score, _ := ComputeScoreAndGrade(items)
	return &score
}
