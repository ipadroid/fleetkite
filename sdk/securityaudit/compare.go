package securityaudit

import (
	"maps"
	"sort"
)

// 对比状态常量，与持久化 JSON 中的 state 值一致。
const (
	AuditChangeNew        = "new"
	AuditChangePersistent = "persistent"
	AuditChangeResolved   = "resolved"
	AuditChangeIncomplete = "incomplete"
	AuditChangeDisabled   = "disabled"
	AuditChangeChanged    = "changed"
)

// CompareAuditReports 比较两份同一方案发布版本的 audit_plan 报告。
// 首次扫描（previous 为 nil）、旧报告、非 audit_plan 报告或方案/发布版信息
// 不完整、方案 ID 不同时返回 nil。结果按资产 ID 和稳定 finding.ID 配对，
// 不按 IP、主机名或 finding.CheckID 猜测归属。
func CompareAuditReports(previous, current *Report) *AuditComparison {
	if previous == nil || current == nil || !isVersionedAuditPlanReport(previous) || !isVersionedAuditPlanReport(current) {
		if current != nil {
			current.Comparison = nil
		}
		return nil
	}
	if previous.PlaybookID != current.PlaybookID {
		current.Comparison = nil
		return nil
	}

	snapshotChanged := auditSnapshotChanged(previous, current)
	prevHosts := indexHostReports(previous.Hosts)
	currHosts := indexHostReports(current.Hosts)
	hostIDs := make([]int64, 0, len(prevHosts)+len(currHosts))
	seen := make(map[int64]bool, len(prevHosts)+len(currHosts))
	for id := range prevHosts {
		seen[id] = true
		hostIDs = append(hostIDs, id)
	}
	for id := range currHosts {
		if !seen[id] {
			hostIDs = append(hostIDs, id)
		}
	}
	sort.Slice(hostIDs, func(i, j int) bool { return hostIDs[i] < hostIDs[j] })

	changes := make([]AuditChange, 0)
	for _, hostID := range hostIDs {
		prevHost, hasPrevHost := prevHosts[hostID]
		currHost, hasCurrHost := currHosts[hostID]
		prevAvailable := hasPrevHost && hostReportAvailable(prevHost)
		currAvailable := hasCurrHost && hostReportAvailable(currHost)
		prevFindings := indexFindings(prevHost.Findings, prevAvailable)
		currFindings := indexFindings(currHost.Findings, currAvailable)

		ids := make([]string, 0, len(prevFindings)+len(currFindings))
		idSeen := make(map[string]bool, len(prevFindings)+len(currFindings))
		for id := range prevFindings {
			idSeen[id] = true
			ids = append(ids, id)
		}
		for id := range currFindings {
			if !idSeen[id] {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)

		for _, findingID := range ids {
			prevFinding, hasPrevFinding := prevFindings[findingID]
			currFinding, hasCurrFinding := currFindings[findingID]
			state := compareFindingState(prevFinding, hasPrevFinding, currFinding, hasCurrFinding, hasCurrHost, currAvailable)
			if state == "" {
				continue
			}
			if snapshotChanged {
				state = AuditChangeChanged
			}
			changes = append(changes, AuditChange{HostID: hostID, ID: findingID, State: state})
		}
	}

	sort.Slice(changes, func(i, j int) bool {
		if changes[i].HostID != changes[j].HostID {
			return changes[i].HostID < changes[j].HostID
		}
		return changes[i].ID < changes[j].ID
	})

	comparison := &AuditComparison{PreviousID: previous.ID, Changes: changes}
	current.Comparison = comparison
	return comparison
}

func isVersionedAuditPlanReport(report *Report) bool {
	return report != nil &&
		report.SourceType == SourceTypeAuditPlan &&
		report.PlaybookID > 0 &&
		report.ReleaseID > 0 &&
		report.ReleaseDigest != ""
}

func auditSnapshotChanged(previous, current *Report) bool {
	if previous.ReleaseID != current.ReleaseID ||
		previous.ReleaseDigest != current.ReleaseDigest ||
		previous.PlanSHA256 != current.PlanSHA256 ||
		previous.AuditProtocol != current.AuditProtocol {
		return true
	}
	if !maps.Equal(previous.PluginDigests, current.PluginDigests) {
		return true
	}
	prevVersions, currVersions := scoreVersionSet(previous), scoreVersionSet(current)
	if len(prevVersions) > 0 && len(currVersions) > 0 && !maps.Equal(prevVersions, currVersions) {
		return true
	}
	return false
}

func scoreVersionSet(report *Report) map[string]bool {
	versions := make(map[string]bool)
	for _, host := range report.Hosts {
		if !hostReportAvailable(host) {
			continue
		}
		versions[host.ScoreVersion] = true
	}
	return versions
}

func indexHostReports(hosts []HostReport) map[int64]HostReport {
	indexed := make(map[int64]HostReport, len(hosts))
	for _, host := range hosts {
		if _, exists := indexed[host.HostID]; !exists {
			indexed[host.HostID] = host
		}
	}
	return indexed
}

// Empty status is retained for legacy report fixtures and means the host was
// scanned. Only explicit transport/collection failures are unavailable.
func hostReportAvailable(host HostReport) bool {
	return host.Status != HostStatusUnreachable && host.Status != HostStatusError
}

func indexFindings(findings []Finding, hostAvailable bool) map[string]Finding {
	indexed := make(map[string]Finding, len(findings))
	if !hostAvailable {
		return indexed
	}
	for _, finding := range findings {
		if _, exists := indexed[finding.ID]; !exists {
			indexed[finding.ID] = finding
		}
	}
	return indexed
}

func isRiskSeverity(severity string) bool {
	return severity == SeverityHigh || severity == SeverityMedium || severity == SeverityLow
}

func effectiveFindingStatus(status string) string {
	if status == "" {
		return CheckChecked
	}
	return status
}

func compareFindingState(prev Finding, hasPrev bool, curr Finding, hasCurr, currHostPresent, currHostAvailable bool) string {
	if !currHostAvailable {
		if !hasPrev || !isRiskSeverity(prev.Severity) {
			return ""
		}
		if currHostPresent {
			// The asset is present but unreachable/error: the check is missing,
			// never resolved by absence of a current finding.
			return AuditChangeIncomplete
		}
		// The host disappeared from the report scope: keep the prior risk
		// visible as a rule/scope change instead of silently dropping it.
		return AuditChangeChanged
	}
	if !hasCurr {
		if hasPrev && isRiskSeverity(prev.Severity) {
			return AuditChangeChanged
		}
		return ""
	}
	status := effectiveFindingStatus(curr.Status)
	switch status {
	case CheckDisabled:
		return AuditChangeDisabled
	case CheckIncomplete:
		return AuditChangeIncomplete
	}
	if isRiskSeverity(curr.Severity) {
		if hasPrev && isRiskSeverity(prev.Severity) {
			return AuditChangePersistent
		}
		return AuditChangeNew
	}
	if curr.Severity == SeverityPass {
		if hasPrev && isRiskSeverity(prev.Severity) {
			return AuditChangeResolved
		}
		return ""
	}
	// Info (and any unknown non-risk level) never proves a prior risk resolved.
	if hasPrev && isRiskSeverity(prev.Severity) {
		return AuditChangePersistent
	}
	return ""
}
