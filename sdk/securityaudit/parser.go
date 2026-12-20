package securityaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxEvidenceRunes = 1024

var (
	highRiskPorts = map[int]string{
		23:    "Telnet",
		2375:  "Docker API",
		3306:  "MySQL",
		5432:  "PostgreSQL",
		6379:  "Redis",
		9200:  "Elasticsearch",
		9300:  "Elasticsearch",
		11211: "Memcached",
		27017: "MongoDB",
	}
	mediumRiskPorts = map[int]string{
		21:   "FTP",
		3389: "RDP",
	}
	suspiciousCronPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(curl|wget)\b[^|\n]*\|\s*(sh|bash|dash|zsh)\b`),
		regexp.MustCompile(`(?i)\bbase64\s+(-d|--decode)\b[^|\n]*\|`),
		regexp.MustCompile(`(?i)(/tmp/|/var/tmp/|/dev/shm/)[^\s;]+\.(sh|elf|bin|py|pl)\b`),
		regexp.MustCompile(`(?i)\b(nc|ncat|socat)\b[^\n]*\s-e\s`),
	}
	commonSystemProcs = map[string]bool{
		"systemd": true, "kthreadd": true, "ksoftirqd": true,
		"apt": true, "apt-get": true, "dpkg": true,
		"dnf": true, "yum": true, "rpm": true,
	}
	bruteforceIPRegex = regexp.MustCompile(`\bfrom\s+([0-9a-fA-F:.]+)\b`)
	updateNotifTotal  = regexp.MustCompile(`(?i)(\d+)\s+updates?\s+can\s+be\s+applied`)
	updateNotifSec    = regexp.MustCompile(`(?i)(\d+)\s+(?:of\s+these\s+updates\s+are|updates?\s+are)\s+(?:standard\s+)?security`)
)

// ParseHostOutput 使用默认基线规则解析固定采集脚本的输出并生成单机体检评分与检查明细。
func ParseHostOutput(meta HostMeta, rawOutput string) HostReport {
	return ParseHostOutputWithPolicy(meta, rawOutput, DefaultAuditPolicy())
}

// ParseHostOutputWithPolicy 按指定基线规则解析采集输出（支持内置 8 项与自定义分段协议）并生成单机体检报告。
func ParseHostOutputWithPolicy(meta HostMeta, rawOutput string, policy AuditPolicy) HostReport {
	return parseHostOutput(meta, rawOutput, policy, false, false)
}

// ParseBuiltinHostOutput requires the entire configured collection plan, even
// when SSH disconnects before the end marker. Only playbooks may omit sections.
func ParseBuiltinHostOutput(meta HostMeta, rawOutput string, policy AuditPolicy, interrupted bool) HostReport {
	return parseHostOutput(meta, rawOutput, policy, true, interrupted)
}

func parseHostOutput(meta HostMeta, rawOutput string, policy AuditPolicy, builtin, interrupted bool) HostReport {
	if norm, err := NormalizeAuditPolicy(policy); err == nil {
		policy = norm
	} else {
		policy = DefaultAuditPolicy()
	}

	parsed := parseAuditSections(rawOutput)
	report := HostReport{
		HostID: meta.HostID,
		Name:   meta.Name,
		IP:     meta.IP,
		Port:   meta.Port,
		User:   meta.User,
		Status: HostStatusScanned,
	}

	nproc := 1
	if metaSec, ok := parsed.sections["meta"]; ok {
		report.Hostname, report.OS, nproc = parseMetaSection(metaSec)
	}

	disabled := make(map[string]bool, len(policy.DisabledChecks))
	for _, id := range policy.DisabledChecks {
		disabled[id] = true
	}

	// 若未输出 ===FK_AUDIT:end=== 但包含任意内置检查分段或自定义分段，视为局部自定义巡检剧本，仅输出出现的分段。
	partialMode := !builtin && !parsed.hasEnd && (parsed.hasBuiltinCheck || len(parsed.customSections) > 0)

	var findings []Finding
	builtinOrder := BuiltinCheckIDs()
	for _, id := range builtinOrder {
		sec, present := parsed.sections[id]
		if partialMode && !present {
			continue
		}
		if disabled[id] {
			findings = append(findings, disabledFinding(id))
			continue
		}
		f := parseBuiltinFinding(id, sec, nproc, policy)
		if sec == "" || sec == "UNAVAILABLE" || sec == "UNREADABLE" || strings.Contains(sec, "SSHD_UNREADABLE") {
			f.Status = CheckIncomplete
		}
		if sec == "" {
			f.Summary = "未收到该项检查的采集结果。"
			f.Severity = SeverityInfo
			f.Recommendation = ""
			f.RemediationTemplate = ""
		}
		findings = append(findings, f)
	}

	if builtin {
		// A transport error, truncation or missing trailer leaves the final
		// section unconfirmed. Retain any risks already found there.
		if interrupted || !parsed.hasEnd {
			for i := len(findings) - 1; i >= 0; i-- {
				f := &findings[i]
				if _, present := parsed.sections[f.ID]; f.Status == CheckDisabled || !present {
					continue
				}
				f.Status = CheckIncomplete
				if f.Severity == SeverityPass || f.Severity == SeverityInfo {
					f.Summary = "采集过程未正常结束，无法确认该项结果。"
					f.Severity = SeverityInfo
				}
				break
			}
		}
		FinalizeHostFindings(&report, findings)
		return report
	}

	usedIDs := make(map[string]bool, len(findings)+len(parsed.customSections))
	for _, f := range findings {
		usedIDs[f.ID] = true
	}
	for i, csec := range parsed.customSections {
		findings = append(findings, parseCustomFinding(csec, i, usedIDs))
	}

	FinalizeHostFindings(&report, findings)
	return report
}

func parseBuiltinFinding(id, sec string, nproc int, policy AuditPolicy) Finding {
	switch id {
	case FindingSSHConfig:
		return parseSSHConfig(sec)
	case FindingSSHBruteforce:
		return parseSSHBruteforce(sec, policy)
	case FindingExposedPorts:
		return parseExposedPorts(sec, policy)
	case FindingFirewallFail2ban:
		return parseFirewallFail2ban(sec)
	case FindingPrivilegedAccounts:
		return parsePrivilegedAccounts(sec)
	case FindingPersistenceCheck:
		return parsePersistenceCheck(sec, policy)
	case FindingSystemHealth:
		return parseSystemHealth(sec, nproc, policy)
	case FindingPendingUpdates:
		return parsePendingUpdates(sec)
	}

	return Finding{ID: id, Status: CheckIncomplete, Severity: SeverityInfo}
}

// FinalizeHostFindings 对检查项排序、统计各等级数量并计算单机健康分与评级。
func FinalizeHostFindings(report *HostReport, findings []Finding) {
	if report == nil {
		return
	}
	report.CompletedChecks, report.ApplicableChecks = 0, 0
	for i := range findings {
		f := &findings[i]
		if f.Status == CheckDisabled {
			continue
		}
		report.ApplicableChecks++
		if f.Status == "" {
			f.Status = CheckChecked
		}
		if f.Status == CheckChecked {
			report.CompletedChecks++
		} else if f.Severity == SeverityPass {
			f.Severity = SeverityInfo
			f.Summary = "检查未完成，无法确认结果。"
		}
	}
	SortFindings(findings)
	if findings == nil {
		findings = []Finding{}
	}
	report.Findings = findings
	report.HighCount = 0
	report.MediumCount = 0
	report.LowCount = 0
	report.InfoCount = 0
	report.PassCount = 0
	for _, f := range findings {
		switch f.Severity {
		case SeverityHigh:
			report.HighCount++
		case SeverityMedium:
			report.MediumCount++
		case SeverityLow:
			report.LowCount++
		case SeverityInfo:
			report.InfoCount++
		case SeverityPass:
			report.PassCount++
		}
	}
	report.ScoreUnavailable = report.ApplicableChecks == 0 || report.CompletedChecks != report.ApplicableChecks
	if report.ScoreUnavailable {
		report.Score, report.Grade = 0, ""
		return
	}
	report.Score, report.Grade = ComputeScoreAndGrade(findings)
}

// ComputeScoreAndGrade 根据扣分规则计算 0..100 健康分和评级。
func ComputeScoreAndGrade(findings []Finding) (int, string) {
	score := 100
	for _, f := range findings {
		switch f.Severity {
		case SeverityHigh:
			score -= 20
		case SeverityMedium:
			score -= 10
		case SeverityLow:
			score -= 3
		}
	}
	if score < 0 {
		score = 0
	}
	switch {
	case score >= 90:
		return score, GradeExcellent
	case score >= 75:
		return score, GradeGood
	case score >= 50:
		return score, GradeWarning
	default:
		return score, GradeCritical
	}
}

// SortFindings 按严重度（high -> medium -> low -> info -> pass）稳定排序检查项。
func SortFindings(findings []Finding) {
	rank := func(sev string) int {
		switch sev {
		case SeverityHigh:
			return 0
		case SeverityMedium:
			return 1
		case SeverityLow:
			return 2
		case SeverityInfo:
			return 3
		case SeverityPass:
			return 4
		default:
			return 5
		}
	}
	slices.SortStableFunc(findings, func(a, b Finding) int {
		return rank(a.Severity) - rank(b.Severity)
	})
}

// BuildTopRisks 提取全量主机中最具代表性的高/中危风险简述（去重且不超过 limit 条）。
func BuildTopRisks(hosts []HostReport, limit int) []string {
	if limit <= 0 {
		limit = 5
	}
	type candidate struct {
		sevRank int
		text    string
	}
	var all []candidate
	seen := make(map[string]bool)
	for _, h := range hosts {
		hostLabel := h.Name
		if hostLabel == "" {
			hostLabel = h.IP
		}
		if h.Status != HostStatusScanned {
			txt := fmt.Sprintf("[%s] 主机不可达或扫描失败: %s", hostLabel, truncateEvidence(h.Error, 120))
			if !seen[txt] {
				seen[txt] = true
				all = append(all, candidate{sevRank: 0, text: txt})
			}
			continue
		}
		for _, f := range h.Findings {
			if f.Severity != SeverityHigh && f.Severity != SeverityMedium {
				continue
			}
			tag := "高危"
			rank := 1
			if f.Severity == SeverityMedium {
				tag = "中危"
				rank = 2
			}
			txt := fmt.Sprintf("[%s][%s] %s: %s", hostLabel, tag, f.Title, f.Summary)
			if !seen[txt] {
				seen[txt] = true
				all = append(all, candidate{sevRank: rank, text: txt})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b candidate) int {
		return a.sevRank - b.sevRank
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]string, 0, len(all))
	for _, c := range all {
		out = append(out, c.text)
	}
	return out
}

type customAuditSection struct {
	header string
	body   string
}

type parsedAuditSections struct {
	sections        map[string]string
	customSections  []customAuditSection
	hasEnd          bool
	hasBuiltinCheck bool
}

func parseAuditSections(raw string) parsedAuditSections {
	res := parsedAuditSections{
		sections: make(map[string]string),
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	var currentKind string // "builtin" | "custom" | ""
	var currentName string
	var currentCustomHeader string
	var buf strings.Builder
	flush := func() {
		body := strings.TrimSpace(buf.String())
		switch currentKind {
		case "builtin":
			if currentName != "" {
				if existing, ok := res.sections[currentName]; ok && existing != "" && body != "" {
					res.sections[currentName] = existing + "\n" + body
				} else if !ok || body != "" {
					res.sections[currentName] = body
				}
			}
		case "custom":
			res.customSections = append(res.customSections, customAuditSection{
				header: currentCustomHeader,
				body:   body,
			})
		}
		buf.Reset()
	}
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "===FK_AUDIT:") && strings.HasSuffix(trimmed, "===") {
			flush()
			name := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "===FK_AUDIT:"), "==="))
			if name == "end" {
				currentKind = ""
				currentName = ""
				res.hasEnd = true
			} else {
				currentKind = "builtin"
				currentName = name
				if isValidBuiltinCheckID(name) {
					res.hasBuiltinCheck = true
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, "===FK_AUDIT_CUSTOM:") && strings.HasSuffix(trimmed, "===") {
			flush()
			currentKind = "custom"
			currentName = ""
			currentCustomHeader = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "===FK_AUDIT_CUSTOM:"), "==="))
			continue
		}
		if currentKind != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	flush()
	return res
}

func disabledFinding(id string) Finding {
	meta := map[string]struct {
		category string
		titleKey string
		title    string
	}{
		FindingSSHConfig:          {CategorySSH, "security.finding.ssh_config", "SSH 服务安全配置"},
		FindingSSHBruteforce:      {CategorySSH, "security.finding.ssh_bruteforce", "SSH 暴力破解与异常登录"},
		FindingExposedPorts:       {CategoryNetwork, "security.finding.exposed_ports", "公网/全网卡监听端口暴露"},
		FindingFirewallFail2ban:   {CategoryNetwork, "security.finding.firewall_fail2ban", "主机防火墙与防爆破防护"},
		FindingPrivilegedAccounts: {CategoryAccess, "security.finding.privileged_accounts", "特权账号与无密码 Sudo 权限"},
		FindingPersistenceCheck:   {CategoryAccess, "security.finding.persistence_check", "定时任务持久化与异常高耗进程"},
		FindingSystemHealth:       {CategorySystem, "security.finding.system_health", "磁盘容量、内存与系统负载"},
		FindingPendingUpdates:     {CategorySystem, "security.finding.pending_updates", "系统待修复安全更新"},
	}
	info := meta[id]
	return Finding{
		ID:       id,
		Status:   CheckDisabled,
		Category: info.category,
		Severity: SeverityInfo,
		TitleKey: info.titleKey,
		Title:    info.title,
		Summary:  "已按基线规则跳过该项检查（不计入扣分）。",
	}
}

func parseCustomFinding(sec customAuditSection, index int, usedIDs map[string]bool) Finding {
	parts := strings.SplitN(sec.header, "|", 3)
	var rawID, rawSev, title string
	switch len(parts) {
	case 3:
		rawID = strings.TrimSpace(parts[0])
		rawSev = strings.TrimSpace(parts[1])
		title = strings.TrimSpace(parts[2])
	case 2:
		rawSev = strings.TrimSpace(parts[0])
		title = strings.TrimSpace(parts[1])
	default:
		title = strings.TrimSpace(sec.header)
	}

	sev := normalizeCustomSeverity(rawSev)
	if title == "" {
		if rawID != "" {
			title = rawID
		} else {
			title = fmt.Sprintf("自定义检查 #%d", index+1)
		}
	}

	id := rawID
	if id == "" {
		id = fmt.Sprintf("custom_%d", index+1)
	}
	baseID := id
	for suffix := 2; usedIDs[id]; suffix++ {
		id = fmt.Sprintf("%s_%d", baseID, suffix)
	}
	usedIDs[id] = true

	var summaryParts []string
	var recParts []string
	var evLines []string
	for _, line := range strings.Split(sec.body, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "SUMMARY:"):
			if val := strings.TrimSpace(strings.TrimPrefix(trimmed, "SUMMARY:")); val != "" {
				summaryParts = append(summaryParts, val)
			}
		case strings.HasPrefix(trimmed, "RECOMMENDATION:"):
			if val := strings.TrimSpace(strings.TrimPrefix(trimmed, "RECOMMENDATION:")); val != "" {
				recParts = append(recParts, val)
			}
		case trimmed != "":
			evLines = append(evLines, line)
		}
	}

	evidence := truncateEvidence(strings.Join(evLines, "\n"), maxEvidenceRunes)
	summary := strings.Join(summaryParts, "；")
	if summary == "" {
		if evidence != "" {
			summary = truncateEvidence(evidence, 160)
		} else {
			summary = fmt.Sprintf("自定义检查「%s」执行完成（等级：%s）。", title, sev)
		}
	}

	return Finding{
		ID:             id,
		Category:       CategoryCustom,
		Severity:       sev,
		Title:          title,
		Summary:        summary,
		Evidence:       evidence,
		Recommendation: strings.Join(recParts, "；"),
	}
}

func normalizeCustomSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SeverityHigh:
		return SeverityHigh
	case SeverityMedium:
		return SeverityMedium
	case SeverityLow:
		return SeverityLow
	case SeverityPass:
		return SeverityPass
	case SeverityInfo:
		return SeverityInfo
	default:
		return SeverityInfo
	}
}

func parseMetaSection(section string) (hostname, osName string, nproc int) {
	nproc = 1
	var nameVal, versionVal, prettyVal string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "HOSTNAME="):
			hostname = strings.TrimSpace(strings.TrimPrefix(line, "HOSTNAME="))
		case strings.HasPrefix(line, "PRETTY_NAME="):
			prettyVal = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		case strings.HasPrefix(line, "NAME="):
			nameVal = strings.Trim(strings.TrimPrefix(line, "NAME="), `"`)
		case strings.HasPrefix(line, "VERSION_ID="):
			versionVal = strings.Trim(strings.TrimPrefix(line, "VERSION_ID="), `"`)
		case strings.HasPrefix(line, "NPROC="):
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "NPROC="))); err == nil && n > 0 {
				nproc = n
			}
		}
	}
	osName = prettyVal
	if osName == "" {
		osName = strings.TrimSpace(nameVal + " " + versionVal)
	}
	return hostname, osName, nproc
}

func parseSSHConfig(section string) Finding {
	f := Finding{
		ID:       FindingSSHConfig,
		Category: CategorySSH,
		TitleKey: "security.finding.ssh_config",
		Title:    "SSH 服务安全配置",
	}
	if section == "" || strings.Contains(section, "SSHD_UNREADABLE") {
		f.Severity = SeverityInfo
		f.Summary = "当前账号无权读取 /etc/ssh/sshd_config，未能完成 SSH 配置核查。"
		f.Evidence = truncateEvidence(section, maxEvidenceRunes)
		f.Recommendation = "使用具有读取 /etc/ssh/sshd_config 权限的账号或配置 sudo 后复检。"
		return f
	}

	var permitRoot, passwordAuth, permitEmpty, portVal string
	var akUser, akRoot string
	var evLines []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "AUTHORIZED_KEYS_USER=") {
			akUser = strings.TrimPrefix(line, "AUTHORIZED_KEYS_USER=")
			evLines = append(evLines, line)
			continue
		}
		if strings.HasPrefix(line, "AUTHORIZED_KEYS_ROOT=") {
			akRoot = strings.TrimPrefix(line, "AUTHORIZED_KEYS_ROOT=")
			evLines = append(evLines, line)
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.ToLower(fields[0])
		val := strings.ToLower(fields[1])
		switch key {
		case "permitrootlogin":
			if permitRoot == "" {
				permitRoot = val
			}
			evLines = append(evLines, line)
		case "passwordauthentication":
			if passwordAuth == "" {
				passwordAuth = val
			}
			evLines = append(evLines, line)
		case "permitemptypasswords":
			if permitEmpty == "" {
				permitEmpty = val
			}
			evLines = append(evLines, line)
		case "port":
			if portVal == "" {
				portVal = fields[1]
			}
			evLines = append(evLines, line)
		}
	}

	f.Evidence = truncateEvidence(strings.Join(evLines, "\n"), maxEvidenceRunes)

	var issues []string
	if permitEmpty == "yes" {
		issues = append(issues, "允许空密码登录 (PermitEmptyPasswords yes)")
	}
	if permitRoot == "yes" {
		issues = append(issues, "允许 root 密码登录 (PermitRootLogin yes)")
	}
	if passwordAuth == "yes" {
		issues = append(issues, "允许密码登录 (PasswordAuthentication yes)")
	} else if passwordAuth == "" {
		issues = append(issues, "未显式禁用密码登录 (PasswordAuthentication 默认可能为 yes)")
	}

	if permitEmpty == "yes" || permitRoot == "yes" {
		f.Severity = SeverityHigh
		f.Summary = strings.Join(issues, "；")
		f.Recommendation = "确认已部署可用 SSH 公钥后，禁用空密码与 root 密码登录并关闭密码认证。"
		f.RemediationTemplate = TemplateHardenSSH
		return f
	}
	if passwordAuth == "yes" {
		f.Severity = SeverityMedium
		f.Summary = fmt.Sprintf("SSH 仍开启密码认证（当前用户公钥数: %s，root 公钥数: %s）。", defaultZero(akUser), defaultZero(akRoot))
		f.Recommendation = "建议生成防锁死 SSH 加固剧本（先校验 authorized_keys 再关闭密码登录）。"
		f.RemediationTemplate = TemplateHardenSSH
		return f
	}
	if passwordAuth == "" {
		f.Severity = SeverityLow
		f.Summary = "未在 sshd_config 中显式设置 PasswordAuthentication no。"
		f.Recommendation = "建议显式配置 PasswordAuthentication no 与 PermitRootLogin prohibit-password。"
		return f
	}
	f.Severity = SeverityPass
	f.Summary = fmt.Sprintf("SSH 已禁用密码与空密码登录（Port=%s，当前用户公钥=%s）。", defaultStr(portVal, "22"), defaultZero(akUser))
	f.Recommendation = "保持现有密钥登录策略，定期轮换运维密钥。"
	return f
}

func parseSSHBruteforce(section string, policy AuditPolicy) Finding {
	f := Finding{
		ID:       FindingSSHBruteforce,
		Category: CategorySSH,
		TitleKey: "security.finding.ssh_bruteforce",
		Title:    "SSH 暴力破解与异常登录",
	}
	if section == "" || strings.TrimSpace(section) == "UNREADABLE" {
		f.Severity = SeverityInfo
		f.Summary = "当前账号无权读取认证日志（journalctl / auth.log / secure）。"
		f.Evidence = "UNREADABLE"
		f.Recommendation = "将运维账号加入 adm/systemd-journal 组或使用具备日志只读权限的账号复检。"
		return f
	}

	var source string
	totalFailed := 0
	ipCounts := make(map[string]int)
	for _, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "SOURCE=") {
			source = strings.TrimPrefix(trimmed, "SOURCE=")
			continue
		}
		if strings.HasPrefix(trimmed, "TOTAL_FAILED=") {
			if n, err := strconv.Atoi(strings.TrimPrefix(trimmed, "TOTAL_FAILED=")); err == nil {
				totalFailed = n
			}
			continue
		}
		if matches := bruteforceIPRegex.FindStringSubmatch(trimmed); len(matches) == 2 {
			ipCounts[matches[1]]++
		}
	}

	type ipStat struct {
		ip    string
		count int
	}
	var top []ipStat
	for ip, c := range ipCounts {
		top = append(top, ipStat{ip: ip, count: c})
	}
	slices.SortFunc(top, func(a, b ipStat) int {
		if b.count != a.count {
			return b.count - a.count
		}
		return strings.Compare(a.ip, b.ip)
	})
	if len(top) > 5 {
		top = top[:5]
	}

	var topParts []string
	for _, item := range top {
		topParts = append(topParts, fmt.Sprintf("%s (%d次)", item.ip, item.count))
	}
	evidence := fmt.Sprintf("日志源: %s\n近24小时失败/无效用户次数: %d", defaultStr(source, "auth"), totalFailed)
	if len(topParts) > 0 {
		evidence += "\nTop 来源 IP: " + strings.Join(topParts, ", ")
	}
	f.Evidence = truncateEvidence(evidence, maxEvidenceRunes)

	switch {
	case totalFailed >= policy.SSHBruteforceHigh:
		f.Severity = SeverityHigh
		f.Summary = fmt.Sprintf("检测到高频 SSH 爆破尝试（%d 次失败，高危阈值 %d），需立即封禁恶意来源 IP。", totalFailed, policy.SSHBruteforceHigh)
		f.Recommendation = "建议安装并启用 Fail2Ban 自动封禁恶意 IP，同时关闭 SSH 密码认证。"
		f.RemediationTemplate = TemplateInstallFail2ban
	case totalFailed >= policy.SSHBruteforceMedium:
		f.Severity = SeverityMedium
		f.Summary = fmt.Sprintf("检测到持续 SSH 暴力破解尝试（%d 次失败，中危阈值 %d）。", totalFailed, policy.SSHBruteforceMedium)
		f.Recommendation = "建议启用 Fail2Ban 并配置防火墙限制 SSH 访问来源。"
		f.RemediationTemplate = TemplateInstallFail2ban
	case totalFailed > 0:
		f.Severity = SeverityLow
		f.Summary = fmt.Sprintf("存在少量 SSH 认证失败记录（%d 次）。", totalFailed)
		f.Recommendation = "持续观察异常来源 IP，确保仅开放密钥认证。"
	default:
		f.Severity = SeverityPass
		f.Summary = "未在最近日志中发现 SSH 暴力破解或异常失败记录。"
		f.Recommendation = "保持安全日志留存与告警观察。"
	}
	return f
}

func parseExposedPorts(section string, policy AuditPolicy) Finding {
	f := Finding{
		ID:       FindingExposedPorts,
		Category: CategoryNetwork,
		TitleKey: "security.finding.exposed_ports",
		Title:    "公网/全网卡监听端口暴露",
	}
	trimmed := strings.TrimSpace(strings.ReplaceAll(section, "\r\n", "\n"))
	if trimmed == "" || trimmed == "UNAVAILABLE" {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未能获取监听端口数据（缺少 ss/netstat 或未执行采集），无法判断端口暴露情况。"
		if trimmed != "" {
			f.Evidence = truncateEvidence(trimmed, maxEvidenceRunes)
		}
		f.Recommendation = "安装 iproute2 (ss) 或 net-tools (netstat) 后重新体检。"
		return f
	}

	allowedSet := make(map[int]bool, len(policy.AllowedPorts))
	for _, p := range policy.AllowedPorts {
		allowedSet[p] = true
	}

	type exposedEntry struct {
		proto   string
		port    int
		proc    string
		addr    string
		allowed bool
	}
	seen := make(map[string]bool)
	var entries []exposedEntry
	var highFound, medFound []string
	unwhitelistedCount := 0
	whitelistedCount := 0
	validListeners := 0
	hasHeader := false
	malformedLines := 0
	var malformedSamples []string
	commandFailed := false
	unavailable := false

	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if line == "UNAVAILABLE" {
			unavailable = true
			continue
		}
		if strings.HasPrefix(line, "SOURCE=") {
			continue
		}
		if strings.HasPrefix(line, "COMMAND_FAILED=") || strings.HasPrefix(line, "ERROR=") {
			commandFailed = true
			continue
		}
		if isSocketHeaderLine(line) {
			hasHeader = true
			continue
		}
		fields := strings.Fields(line)
		proto := ""
		if len(fields) > 0 {
			proto = normalizeListenProto(fields[0])
		}
		if proto == "" {
			malformedLines++
			if len(malformedSamples) < 3 {
				malformedSamples = append(malformedSamples, line)
			}
			continue
		}
		localAddr, proc, ok := parseListenerFields(fields, line)
		if !ok {
			malformedLines++
			if len(malformedSamples) < 3 {
				malformedSamples = append(malformedSamples, line)
			}
			continue
		}
		port, host, ok := parseListenAddrPort(localAddr)
		if !ok {
			malformedLines++
			if len(malformedSamples) < 3 {
				malformedSamples = append(malformedSamples, line)
			}
			continue
		}
		validListeners++
		// 仅全网卡监听（0.0.0.0 / [::] / *）纳入暴露判定；公网可达性需结合防火墙与网络路径另行判断。
		if classifyListenScope(host) != "all" {
			continue
		}
		key := fmt.Sprintf("%s:%d", proto, port)
		if seen[key] {
			continue
		}
		seen[key] = true
		isAllowed := allowedSet[port]
		entries = append(entries, exposedEntry{proto: proto, port: port, proc: proc, addr: localAddr, allowed: isAllowed})
		if isAllowed {
			whitelistedCount++
			continue
		}
		unwhitelistedCount++
		if svc, ok := highRiskPorts[port]; ok {
			highFound = append(highFound, fmt.Sprintf("%s/%d (%s)", proto, port, svc))
		} else if svc, ok := mediumRiskPorts[port]; ok {
			medFound = append(medFound, fmt.Sprintf("%s/%d (%s)", proto, port, svc))
		}
	}

	if commandFailed || unavailable {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "监听端口采集命令执行失败或未返回有效数据，无法判断端口暴露情况。"
		f.Evidence = truncateEvidence(trimmed, maxEvidenceRunes)
		f.Recommendation = "使用具备相应权限的账号确认 ss 或 netstat 可正常执行后重新体检。"
		return f
	}
	if !hasHeader && validListeners == 0 && malformedLines == 0 {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获取到可解析的监听端口输出，无法判断端口暴露情况。"
		f.Evidence = truncateEvidence(trimmed, maxEvidenceRunes)
		f.Recommendation = "使用具备相应权限的账号确认 ss 或 netstat 输出正常后重新体检。"
		return f
	}
	if !hasHeader && validListeners == 0 && malformedLines > 0 {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "监听端口输出无法识别或已损坏，未能完成端口暴露判定。"
		f.Evidence = truncateEvidence(strings.Join(append([]string{trimmed, "无效输出示例:"}, malformedSamples...), "\n"), maxEvidenceRunes)
		f.Recommendation = "检查远端 ss/netstat 版本与输出格式后重新体检。"
		return f
	}

	slices.SortFunc(entries, func(a, b exposedEntry) int {
		if a.port != b.port {
			return a.port - b.port
		}
		return strings.Compare(a.proto, b.proto)
	})

	var evLines []string
	for _, e := range entries {
		line := fmt.Sprintf("%s %s", e.proto, e.addr)
		if e.proc != "" {
			line += fmt.Sprintf(" (%s)", e.proc)
		}
		if e.allowed {
			line += " [白名单放行]"
		}
		evLines = append(evLines, line)
	}
	evidence := "未发现绑定在 0.0.0.0 / [::] / * 的全网卡监听端口。"
	if len(evLines) > 0 {
		evidence = strings.Join(evLines, "\n")
	}
	evidence += "\n说明: 以上为全网卡监听范围（0.0.0.0 / [::] / *），仅凭本机监听表无法确认公网可达性，需结合防火墙与网络路径判断。"
	if malformedLines > 0 {
		evidence += fmt.Sprintf("\n无法识别的输出行数: %d（%s）", malformedLines, strings.Join(malformedSamples, " | "))
	}
	f.Evidence = truncateEvidence(evidence, maxEvidenceRunes)

	if malformedLines > 0 {
		f.Status = CheckIncomplete
		if len(highFound) > 0 {
			f.Severity = SeverityHigh
			f.Summary = fmt.Sprintf("发现高危管理/数据库端口在全网卡监听: %s；输出存在无法识别的行，结果可能不完整。", strings.Join(highFound, "、"))
			f.Recommendation = "立即将数据库或管理端口绑定至 127.0.0.1/内网，并通过防火墙仅放行受信任来源；同时核查采集输出格式。"
			return f
		}
		if len(medFound) > 0 || unwhitelistedCount > policy.ExposedPortsMediumCount {
			f.Severity = SeverityMedium
			if len(medFound) > 0 {
				f.Summary = fmt.Sprintf("发现明文/高风险远程端口在全网卡监听 (%s)，共 %d 个全网卡监听端口；输出存在无法识别的行，结果可能不完整。", strings.Join(medFound, "、"), len(entries))
			} else {
				f.Summary = fmt.Sprintf("全网卡监听端口过多（未放行 %d 个，超过阈值 %d）；输出存在无法识别的行，结果可能不完整。", unwhitelistedCount, policy.ExposedPortsMediumCount)
			}
			f.Recommendation = "收紧不必要的监听端口并开启主机防火墙策略；同时核查采集输出格式。"
			return f
		}
		f.Severity = SeverityInfo
		f.Summary = "监听端口输出包含无法识别的行，未能完成端口暴露判定。"
		f.Recommendation = "检查远端 ss/netstat 输出格式后重新体检。"
		return f
	}

	if len(highFound) > 0 {
		f.Severity = SeverityHigh
		f.Summary = fmt.Sprintf("发现高危管理/数据库端口在全网卡监听: %s。", strings.Join(highFound, "、"))
		f.Recommendation = "立即将数据库或管理端口绑定至 127.0.0.1/内网，并通过防火墙仅放行受信任来源。"
		f.RemediationTemplate = TemplateEnableFirewall
		return f
	}
	if len(medFound) > 0 || unwhitelistedCount > policy.ExposedPortsMediumCount {
		f.Severity = SeverityMedium
		if len(medFound) > 0 {
			f.Summary = fmt.Sprintf("发现明文/高风险远程端口在全网卡监听 (%s)，共 %d 个全网卡监听端口。", strings.Join(medFound, "、"), len(entries))
		} else {
			f.Summary = fmt.Sprintf("全网卡监听端口过多（未放行 %d 个，超过阈值 %d）。", unwhitelistedCount, policy.ExposedPortsMediumCount)
		}
		f.Recommendation = "收紧不必要的监听端口并开启主机防火墙策略。"
		f.RemediationTemplate = TemplateEnableFirewall
		return f
	}
	f.Severity = SeverityPass
	if whitelistedCount > 0 {
		f.Summary = fmt.Sprintf("全网卡监听端口可控（共 %d 个，其中白名单放行 %d 个），未发现非白名单高危暴露。", len(entries), whitelistedCount)
	} else {
		f.Summary = fmt.Sprintf("全网卡监听端口可控（共 %d 个），未发现高危数据库或管理接口暴露。", len(entries))
	}
	f.Recommendation = "继续坚持最小化端口暴露原则。"
	return f
}

func extractWildcardPort(addr string) (int, bool) {
	port, host, ok := parseListenAddrPort(addr)
	if !ok || classifyListenScope(host) != "all" {
		return 0, false
	}
	return port, true
}

func extractProcessName(line string) string {
	idx := strings.Index(line, `users:(("`)
	if idx < 0 {
		return ""
	}
	rest := line[idx+9:]
	end := strings.Index(rest, `"`)
	if end <= 0 {
		return ""
	}
	return rest[:end]
}

func parseFirewallFail2ban(section string) Finding {
	f := Finding{
		ID:       FindingFirewallFail2ban,
		Category: CategoryNetwork,
		TitleKey: "security.finding.firewall_fail2ban",
		Title:    "主机防火墙与防爆破防护",
	}
	trimmed := strings.TrimSpace(strings.ReplaceAll(section, "\r\n", "\n"))
	markIncomplete := func(summary, recommendation string) Finding {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = summary
		f.Recommendation = recommendation
		f.RemediationTemplate = ""
		return f
	}
	if trimmed == "" || trimmed == "UNAVAILABLE" {
		if trimmed != "" {
			f.Evidence = truncateEvidence(trimmed, maxEvidenceRunes)
		}
		return markIncomplete("未能获取防火墙与 Fail2Ban 状态，无法判断防护是否启用。", "使用具备相应权限的账号重新采集 ufw/firewalld/nftables 与 Fail2Ban 状态后再评估。")
	}

	recognizedKeys := map[string]bool{
		"UFW_OUT": true, "UFW_RC": true,
		"FIREWALLD_OUT": true, "FIREWALLD_RC": true,
		"SVC_ufw": true, "SVC_firewalld": true, "SVC_nftables": true, "SVC_fail2ban": true,
		"FAIL2BAN_PROC": true,
	}
	kv := make(map[string]string)
	hasRecognized := false
	malformedLines := 0
	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			malformedLines++
			continue
		}
		k = strings.TrimSpace(k)
		if !recognizedKeys[k] {
			malformedLines++
			continue
		}
		kv[k] = strings.TrimSpace(v)
		hasRecognized = true
	}
	f.Evidence = truncateEvidence(trimmed, maxEvidenceRunes)
	if !hasRecognized || malformedLines > 0 {
		return markIncomplete("防火墙与 Fail2Ban 输出无法识别或已损坏，无法判断防护是否启用。", "检查远端采集脚本与命令执行状态后重新体检。")
	}

	ufwState := protectionUnknown
	ufwSvc := strings.ToLower(strings.TrimSpace(kv["SVC_ufw"]))
	ufwOut := strings.ToLower(strings.TrimSpace(kv["UFW_OUT"]))
	switch {
	case ufwSvc == "active" || (rcAllowsSuccess(kv["UFW_RC"]) && strings.Contains(ufwOut, "status: active")):
		ufwState = protectionActive
	case strings.Trim(ufwOut, "; ") == "not_installed" || strings.Contains(ufwOut, "status: inactive") || isInactiveServiceState(ufwSvc):
		ufwState = protectionInactive
	}

	firewalldState := protectionUnknown
	firewalldSvc := strings.ToLower(strings.TrimSpace(kv["SVC_firewalld"]))
	firewalldOut := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(kv["FIREWALLD_OUT"]), ";")))
	switch {
	case firewalldSvc == "active" || firewalldOut == "running":
		firewalldState = protectionActive
	case firewalldOut == "not running" || firewalldOut == "not_installed" || isInactiveServiceState(firewalldSvc):
		firewalldState = protectionInactive
	}

	nftState := protectionUnknown
	nftSvc := strings.ToLower(strings.TrimSpace(kv["SVC_nftables"]))
	switch {
	case nftSvc == "active":
		nftState = protectionActive
	case isInactiveServiceState(nftSvc):
		nftState = protectionInactive
	}

	firewallState := protectionUnknown
	switch {
	case ufwState == protectionActive || firewalldState == protectionActive || nftState == protectionActive:
		firewallState = protectionActive
	case ufwState == protectionInactive && firewalldState == protectionInactive && nftState == protectionInactive:
		firewallState = protectionInactive
	}

	fail2banState := protectionUnknown
	f2bSvc := strings.ToLower(strings.TrimSpace(kv["SVC_fail2ban"]))
	f2bProc := strings.ToLower(strings.TrimSpace(kv["FAIL2BAN_PROC"]))
	switch {
	case f2bSvc == "active" || f2bProc == "running":
		fail2banState = protectionActive
	case isInactiveServiceState(f2bSvc) || f2bProc == "stopped":
		fail2banState = protectionInactive
	}

	fwStatus := "未启用"
	switch {
	case ufwState == protectionActive:
		fwStatus = "UFW 已启用"
	case firewalldState == protectionActive:
		fwStatus = "firewalld 已启用"
	case nftState == protectionActive:
		fwStatus = "nftables 已启用"
	}
	f2bStatus := "Fail2Ban 未运行"
	if fail2banState == protectionActive {
		f2bStatus = "Fail2Ban 运行中"
	}

	if firewallState == protectionUnknown || fail2banState == protectionUnknown {
		// 任一防护状态未知时不能判定为通过或高危；已确认的独立关闭项仍保留风险提示，但不生成加固模板。
		switch {
		case firewallState == protectionInactive && fail2banState == protectionUnknown:
			f.Status = CheckIncomplete
			f.Severity = SeverityMedium
			f.Summary = "主机防火墙（ufw/firewalld/nftables）已确认未启用，但 Fail2Ban 状态未知，无法确认整体防护。"
			f.Recommendation = "先确认 Fail2Ban 服务与进程状态，再评估是否生成防火墙启用剧本。"
		case firewallState == protectionUnknown && fail2banState == protectionInactive:
			f.Status = CheckIncomplete
			f.Severity = SeverityMedium
			f.Summary = "Fail2Ban 已确认未运行，但主机防火墙状态未知，无法确认整体防护。"
			f.Recommendation = "先确认主机防火墙状态，再评估是否生成 Fail2Ban 防护剧本。"
		case firewallState == protectionUnknown && fail2banState == protectionUnknown:
			return markIncomplete("主机防火墙与 Fail2Ban 状态均未知，无法判断防护是否启用。", "使用具备相应权限的账号确认 systemctl/服务与进程状态后重新体检。")
		case firewallState == protectionActive && fail2banState == protectionUnknown:
			return markIncomplete(fmt.Sprintf("%s，但 Fail2Ban 状态未知，无法确认防爆破防护。", fwStatus), "确认 Fail2Ban 服务与进程状态后重新体检。")
		default:
			return markIncomplete("Fail2Ban 运行中，但主机防火墙状态未知，无法确认防火墙防护。", "使用具备相应权限的账号确认 ufw/firewalld/nftables 状态后重新体检。")
		}
		return f
	}

	switch {
	case firewallState == protectionInactive && fail2banState == protectionInactive:
		f.Severity = SeverityHigh
		f.Summary = "主机防火墙（ufw/firewalld/nftables）与 Fail2Ban 均未启用。"
		f.Recommendation = "优先生成防火墙放行当前 SSH 端口并开启防护的剧本，随后部署 Fail2Ban。"
		f.RemediationTemplate = TemplateEnableFirewall
	case firewallState == protectionInactive && fail2banState == protectionActive:
		f.Severity = SeverityMedium
		f.Summary = "主机防火墙未启用，仅 Fail2Ban 运行中。"
		f.Recommendation = "生成防锁死防火墙启用剧本（自动先放行 SSH 端口）。"
		f.RemediationTemplate = TemplateEnableFirewall
	case firewallState == protectionActive && fail2banState == protectionInactive:
		f.Severity = SeverityMedium
		f.Summary = fmt.Sprintf("%s，但未检测到 Fail2Ban 防爆破守护进程。", fwStatus)
		f.Recommendation = "生成 Fail2Ban 安装与 sshd 防护配置剧本。"
		f.RemediationTemplate = TemplateInstallFail2ban
	default:
		f.Severity = SeverityPass
		f.Summary = fmt.Sprintf("防护完备：%s，%s。", fwStatus, f2bStatus)
		f.Recommendation = "定期检查防火墙入站规则与 Fail2Ban 封禁状态。"
	}
	return f
}

func parsePrivilegedAccounts(section string) Finding {
	f := Finding{
		ID:       FindingPrivilegedAccounts,
		Category: CategoryAccess,
		TitleKey: "security.finding.privileged_accounts",
		Title:    "特权账号与无密码 Sudo 权限",
	}
	if section == "" {
		f.Severity = SeverityInfo
		f.Summary = "未能采集 /etc/passwd 与 sudo 权限信息。"
		return f
	}

	var extraUID0 []string
	var uid0All []string
	var sudoLines []string
	inSudo := false
	hasNopasswdAll := false

	for _, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "UID0="):
			val := strings.TrimPrefix(trimmed, "UID0=")
			if val != "" && val != "UNREADABLE" {
				for _, u := range strings.Split(val, ",") {
					u = strings.TrimSpace(u)
					if u == "" {
						continue
					}
					uid0All = append(uid0All, u)
					if u != "root" {
						extraUID0 = append(extraUID0, u)
					}
				}
			}
		case trimmed == "SUDO_CHECK_BEGIN":
			inSudo = true
		case trimmed == "SUDO_CHECK_END":
			inSudo = false
		case inSudo && trimmed != "":
			sudoLines = append(sudoLines, trimmed)
			upper := strings.ToUpper(trimmed)
			if strings.Contains(upper, "NOPASSWD:") && strings.Contains(upper, "ALL") {
				hasNopasswdAll = true
			}
		}
	}

	var evParts []string
	if len(uid0All) > 0 {
		evParts = append(evParts, "UID=0 账号: "+strings.Join(uid0All, ", "))
	}
	if len(sudoLines) > 0 {
		evParts = append(evParts, "sudo -l -n 输出:\n"+strings.Join(sudoLines, "\n"))
	}
	f.Evidence = truncateEvidence(strings.Join(evParts, "\n"), maxEvidenceRunes)

	if len(extraUID0) > 0 {
		f.Severity = SeverityHigh
		f.Summary = fmt.Sprintf("发现除 root 外的 UID=0 超级权限账号: %s。", strings.Join(extraUID0, "、"))
		f.Recommendation = "核查异常 UID=0 账号是否为后门账号，立即锁定或删除非预期特权账号。"
		return f
	}
	if hasNopasswdAll {
		f.Severity = SeverityMedium
		f.Summary = "当前连接账号具备全局免密提权权限 (NOPASSWD: ALL)。"
		f.Recommendation = "生产环境建议收紧 sudoers 至最小必要命令集，或要求输入 sudo 密码。"
		return f
	}
	f.Severity = SeverityPass
	f.Summary = "仅 root 拥有 UID=0 权限，且未发现高风险免密全局 sudo 配置。"
	f.Recommendation = "定期审计 /etc/passwd 与 /etc/sudoers.d/ 变更。"
	return f
}

func parsePersistenceCheck(section string, policy AuditPolicy) Finding {
	f := Finding{
		ID:       FindingPersistenceCheck,
		Category: CategoryAccess,
		TitleKey: "security.finding.persistence_check",
		Title:    "定时任务持久化与异常高耗进程",
	}
	if section == "" {
		f.Severity = SeverityPass
		f.Summary = "未发现异常计划任务或高 CPU 占用进程。"
		return f
	}

	cronPart, procPart, _ := strings.Cut(section, "---TOP_PROCS---")
	var suspiciousCrons []string
	cronCount := 0
	for _, line := range strings.Split(cronPart, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		cronCount++
		for _, re := range suspiciousCronPatterns {
			if re.MatchString(trimmed) {
				suspiciousCrons = append(suspiciousCrons, trimmed)
				break
			}
		}
	}

	var highCPUProcs []string
	for _, line := range strings.Split(procPart, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if strings.EqualFold(fields[0], "PID") {
			continue
		}
		cpu, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue
		}
		comm := strings.ToLower(fields[2])
		if cpu >= float64(policy.HighCPUPercent) && !commonSystemProcs[comm] {
			highCPUProcs = append(highCPUProcs, fmt.Sprintf("%s (PID %s, CPU %.1f%%)", fields[2], fields[0], cpu))
		}
	}

	ev := fmt.Sprintf("有效 Cron 条目数: %d", cronCount)
	if len(suspiciousCrons) > 0 {
		ev += "\n可疑计划任务:\n" + strings.Join(suspiciousCrons, "\n")
	}
	if len(highCPUProcs) > 0 {
		ev += "\n高 CPU 进程:\n" + strings.Join(highCPUProcs, "\n")
	}
	if strings.TrimSpace(procPart) != "" && len(suspiciousCrons) == 0 && len(highCPUProcs) == 0 {
		ev += "\nTop 进程采样:\n" + strings.TrimSpace(procPart)
	}
	f.Evidence = truncateEvidence(ev, maxEvidenceRunes)

	if len(suspiciousCrons) > 0 {
		f.Severity = SeverityHigh
		f.Summary = fmt.Sprintf("检测到 %d 条可疑远程下载/脚本执行计划任务。", len(suspiciousCrons))
		f.Recommendation = "立即核查 /etc/crontab、/etc/cron.d/ 与用户 crontab，清理未经授权的持久化脚本。"
		return f
	}
	if len(highCPUProcs) > 0 {
		f.Severity = SeverityMedium
		f.Summary = fmt.Sprintf("检测到非系统高 CPU 进程: %s。", strings.Join(highCPUProcs, "、"))
		f.Recommendation = "登录终端排查对应进程命令行与二进制来源，确认是否为异常挖矿或失控任务。"
		return f
	}
	f.Severity = SeverityPass
	f.Summary = fmt.Sprintf("已核查 %d 条定时任务及 Top 进程，未发现可疑持久化或异常高耗进程。", cronCount)
	f.Recommendation = "保持对计划任务与异常进程 CPU 的常态化巡检。"
	return f
}

func parseSystemHealth(section string, nproc int, policy AuditPolicy) Finding {
	f := Finding{
		ID:       FindingSystemHealth,
		Category: CategorySystem,
		TitleKey: "security.finding.system_health",
		Title:    "磁盘容量、内存与系统负载",
	}
	if section == "" {
		f.Severity = SeverityInfo
		f.Summary = "未能采集磁盘、内存或负载数据。"
		return f
	}

	dfSection, rest, _ := strings.Cut(section, "---MEM---")
	dfSection = strings.TrimPrefix(dfSection, "---DF---")
	memSection, loadSection, _ := strings.Cut(rest, "---LOAD---")

	maxDiskPct := 0
	maxDiskMount := ""
	var diskLines []string
	for _, line := range strings.Split(dfSection, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || strings.EqualFold(fields[0], "Filesystem") {
			continue
		}
		// 判断是否含 Type 列（df -P -T 共 7+ 列）
		fsType := ""
		capField := ""
		mountPoint := ""
		if len(fields) >= 7 && strings.HasSuffix(fields[5], "%") {
			fsType = strings.ToLower(fields[1])
			capField = fields[5]
			mountPoint = strings.Join(fields[6:], " ")
		} else if strings.HasSuffix(fields[4], "%") {
			capField = fields[4]
			mountPoint = strings.Join(fields[5:], " ")
		} else {
			continue
		}
		if isVirtualFilesystem(fields[0], fsType, mountPoint) {
			continue
		}
		pct, err := strconv.Atoi(strings.TrimSuffix(capField, "%"))
		if err != nil {
			continue
		}
		diskLines = append(diskLines, fmt.Sprintf("%s (%s): %d%%", mountPoint, fields[0], pct))
		if pct >= maxDiskPct {
			maxDiskPct = pct
			maxDiskMount = mountPoint
		}
	}

	memPct := 0.0
	memDesc := ""
	for _, line := range strings.Split(memSection, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && strings.HasPrefix(fields[0], "Mem:") {
			total, err1 := strconv.ParseFloat(fields[1], 64)
			used, err2 := strconv.ParseFloat(fields[2], 64)
			if err1 == nil && err2 == nil && total > 0 {
				if len(fields) >= 7 {
					if avail, err3 := strconv.ParseFloat(fields[6], 64); err3 == nil && avail >= 0 && avail <= total {
						memPct = ((total - avail) / total) * 100
						memDesc = fmt.Sprintf("内存已用 %.1f%% (可用 %.0f/%.0f MiB)", memPct, avail, total)
						break
					}
				}
				memPct = (used / total) * 100
				memDesc = fmt.Sprintf("内存已用 %.1f%% (%.0f/%.0f MiB)", memPct, used, total)
			}
		}
	}

	load1m := 0.0
	for _, line := range strings.Split(loadSection, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 1 {
			if v, err := strconv.ParseFloat(strings.TrimSuffix(fields[0], ","), 64); err == nil {
				load1m = v
				break
			}
		}
	}

	var evParts []string
	if len(diskLines) > 0 {
		evParts = append(evParts, "磁盘: "+strings.Join(diskLines, "; "))
	}
	if memDesc != "" {
		evParts = append(evParts, memDesc)
	}
	evParts = append(evParts, fmt.Sprintf("1分钟负载: %.2f (CPU核数: %d)", load1m, nproc))
	f.Evidence = truncateEvidence(strings.Join(evParts, "\n"), maxEvidenceRunes)

	if maxDiskPct >= policy.DiskHighPercent || memPct >= float64(policy.MemHighPercent) {
		f.Severity = SeverityHigh
		f.Summary = fmt.Sprintf("系统资源告急：挂载点 %s 使用率 %d%%，内存使用率 %.1f%%。", defaultStr(maxDiskMount, "/"), maxDiskPct, memPct)
		f.Recommendation = "立即清理大日志/临时文件或扩容磁盘，排查内存占用过高进程防止 OOM。"
		return f
	}
	if maxDiskPct >= policy.DiskMediumPercent || memPct >= float64(policy.MemMediumPercent) || load1m > float64(nproc)*2.0 {
		f.Severity = SeverityMedium
		f.Summary = fmt.Sprintf("资源负载偏高：最高磁盘 %d%% (%s)，内存 %.1f%%，1m负载 %.2f。", maxDiskPct, defaultStr(maxDiskMount, "/"), memPct, load1m)
		f.Recommendation = "关注磁盘增长趋势与系统负载变化，及时归档旧数据。"
		return f
	}
	f.Severity = SeverityPass
	f.Summary = fmt.Sprintf("资源运行健康：最高磁盘 %d%%，内存 %.1f%%，1m负载 %.2f。", maxDiskPct, memPct, load1m)
	f.Recommendation = "保持现有监控与磁盘清理策略。"
	return f
}

func isVirtualFilesystem(source, fsType, mountPoint string) bool {
	virtualTypes := map[string]bool{
		"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true,
		"udev": true, "efivarfs": true, "proc": true, "sysfs": true,
		"cgroup": true, "cgroup2": true, "9p": true, "fuse.lxcfs": true,
	}
	if virtualTypes[fsType] || virtualTypes[strings.ToLower(source)] {
		return true
	}
	for _, prefix := range []string{"/snap/", "/run/", "/dev", "/sys", "/proc"} {
		if mountPoint == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(mountPoint, prefix) {
			return true
		}
	}
	return false
}

func parsePendingUpdates(section string) Finding {
	f := Finding{
		ID:       FindingPendingUpdates,
		Category: CategorySystem,
		TitleKey: "security.finding.pending_updates",
		Title:    "系统待修复安全更新",
	}
	trimmed := strings.TrimSpace(section)
	if trimmed == "" || trimmed == "UNAVAILABLE" {
		f.Severity = SeverityInfo
		f.Summary = "未获取到本地软件源更新缓存（跳过在线更新拉取以确保只读安全）。"
		f.Evidence = "UNAVAILABLE"
		f.Recommendation = "可通过系统包管理器手动刷新元数据后查看待安装安全补丁。"
		return f
	}

	var source string
	total, sec := 0, 0
	if strings.Contains(trimmed, "SOURCE=update-notifier") {
		source = "update-notifier"
		if m := updateNotifTotal.FindStringSubmatch(trimmed); len(m) == 2 {
			total, _ = strconv.Atoi(m[1])
		}
		if m := updateNotifSec.FindStringSubmatch(trimmed); len(m) == 2 {
			sec, _ = strconv.Atoi(m[1])
		}
	} else {
		for _, line := range strings.Split(trimmed, "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
				switch k {
				case "SOURCE":
					source = v
				case "TOTAL":
					total, _ = strconv.Atoi(v)
				case "SECURITY":
					sec, _ = strconv.Atoi(v)
				}
			}
		}
	}

	f.Evidence = truncateEvidence(trimmed, maxEvidenceRunes)
	switch {
	case sec >= 20:
		f.Severity = SeverityHigh
		f.Summary = fmt.Sprintf("存在 %d 个待安装安全更新（总待更新 %d 个，来源: %s）。", sec, total, defaultStr(source, "pkg"))
		f.Recommendation = "尽快在维护窗口期创建系统更新剧本并验证后完成安全补丁升级。"
	case sec > 0:
		f.Severity = SeverityMedium
		f.Summary = fmt.Sprintf("存在 %d 个待安装安全更新（总待更新 %d 个，来源: %s）。", sec, total, defaultStr(source, "pkg"))
		f.Recommendation = "建议安排维护窗口升级安全补丁。"
	case total > 0:
		f.Severity = SeverityLow
		f.Summary = fmt.Sprintf("存在 %d 个常规软件包可更新（暂未发现安全更新，来源: %s）。", total, defaultStr(source, "pkg"))
		f.Recommendation = "按常规变更节奏评估更新。"
	default:
		f.Severity = SeverityPass
		f.Summary = fmt.Sprintf("本地软件源缓存显示系统已处于最新状态（来源: %s）。", defaultStr(source, "pkg"))
		f.Recommendation = "保持定期安全补丁检查。"
	}
	return f
}

func truncateEvidence(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func defaultZero(v string) string {
	if strings.TrimSpace(v) == "" || v == "UNREADABLE" {
		return "未知"
	}
	return v
}
