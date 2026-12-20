package securityaudit

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	safeAccountNameRegexp = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)
	sudoNopasswdTagRegexp = regexp.MustCompile(`(?i)\bNOPASSWD\s*:`)
	sudoNextTagRegexp     = regexp.MustCompile(`(?i)\b(?:PASSWD|NOEXEC|NOSETENV|SETENV|LOG_INPUT|LOG_OUTPUT|FOLLOW|MAIL|NOMAIL|INTERSETENV)\s*:`)
	pidRegexp             = regexp.MustCompile(`^[0-9]+$`)
	safeProcCommRegexp    = regexp.MustCompile(`^[A-Za-z0-9_.:@+-]{1,64}$`)

	suspiciousCronLabels = []string{
		"远程下载后直接通过 Shell 执行",
		"Base64 解码后管道执行",
		"临时目录中的脚本或可执行文件",
		"Netcat/Socat 反弹 Shell 参数",
	}
)

func evaluatePrivilegedAccounts(section string) Finding {
	f := Finding{
		ID:       FindingPrivilegedAccounts,
		Category: CategoryAccess,
		TitleKey: "security.finding.privileged_accounts",
		Title:    "特权账号与无密码 Sudo 权限",
	}
	trimmed := strings.TrimSpace(section)
	if trimmed == "" {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获取到本地 UID=0 账号与当前账号 sudo 权限数据，无法完成检查。"
		f.Recommendation = "确认只读采集权限后重新采集本地账号与当前账号 sudo 状态；本次不判定为通过。"
		return f
	}

	var uid0Names []string
	var extraUID0 []string
	uid0Seen := false
	uid0ReadFailure := false
	uid0Status := ""
	sudoStatus := ""
	sudoNopasswdFlag := ""
	sudoNopasswdAllFlag := ""
	sawSudoBlock := false
	sudoBlockClosed := false
	inSudo := false
	var sudoLines []string
	nopasswdRisk := false
	nopasswdAll := false

	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if inSudo {
			if line == "SUDO_CHECK_END" {
				inSudo = false
				sudoBlockClosed = true
				continue
			}
			sudoLines = append(sudoLines, line)
			if lineHasNopasswdAll(line) {
				nopasswdAll = true
				nopasswdRisk = true
			} else if lineHasNopasswd(line) {
				nopasswdRisk = true
			}
			continue
		}
		switch {
		case line == "SUDO_CHECK_BEGIN":
			inSudo = true
			sawSudoBlock = true
		case strings.HasPrefix(line, "UID0="):
			uid0Seen = true
			val := strings.TrimSpace(strings.TrimPrefix(line, "UID0="))
			if val == "" || strings.EqualFold(val, "UNREADABLE") {
				uid0ReadFailure = true
				continue
			}
			for _, part := range strings.Split(val, ",") {
				name := strings.TrimSpace(part)
				if name == "" {
					continue
				}
				if strings.EqualFold(name, "UNREADABLE") {
					uid0ReadFailure = true
					continue
				}
				safeName := sanitizeAccountName(name)
				if safeName == "" {
					safeName = "异常命名账号"
				}
				if containsString(uid0Names, safeName) {
					continue
				}
				uid0Names = append(uid0Names, safeName)
				if safeName != "root" {
					extraUID0 = append(extraUID0, safeName)
				}
			}
		case strings.HasPrefix(line, "UID0_STATUS="):
			uid0Status = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "UID0_STATUS=")))
		case strings.HasPrefix(line, "SUDO_STATUS="):
			sudoStatus = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "SUDO_STATUS=")))
		case strings.HasPrefix(line, "SUDO_NOPASSWD="):
			sudoNopasswdFlag = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "SUDO_NOPASSWD=")))
		case strings.HasPrefix(line, "SUDO_NOPASSWD_ALL="):
			sudoNopasswdAllFlag = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "SUDO_NOPASSWD_ALL=")))
		}
	}

	if sudoNopasswdFlag == "yes" {
		nopasswdRisk = true
	}
	if sudoNopasswdAllFlag == "yes" {
		nopasswdAll = true
		nopasswdRisk = true
	}

	uid0Known := false
	switch uid0Status {
	case "":
		uid0Known = uid0Seen && !uid0ReadFailure && len(uid0Names) > 0
	case "OK":
		uid0Known = !uid0ReadFailure && len(uid0Names) > 0
	default:
		uid0Known = false
	}

	sudoKnown := false
	if sudoStatus != "" {
		switch sudoStatus {
		case "OK", "PASSWORD_REQUIRED", "NOT_ALLOWED", "NOT_INSTALLED":
			sudoKnown = true
		default:
			sudoKnown = false
		}
	} else if sawSudoBlock || inSudo || len(sudoLines) > 0 {
		sudoKnown = legacySudoCheckKnown(sudoLines, sudoBlockClosed)
	} else {
		// 旧版采集脚本只在存在 sudo 命令时输出 SUDO_CHECK_BEGIN；没有该分段视为未安装 sudo。
		sudoKnown = true
	}

	complete := uid0Known && sudoKnown

	var evParts []string
	if len(uid0Names) > 0 {
		evParts = append(evParts, "本地 UID=0 账号: "+strings.Join(uid0Names, ", "))
	} else if !uid0Known {
		evParts = append(evParts, "本地 UID=0 账号: 不可读或无有效数据")
	}
	switch {
	case nopasswdAll:
		evParts = append(evParts, "当前账号 sudo 权限: 已确认存在全局免密提权配置")
	case nopasswdRisk:
		evParts = append(evParts, "当前账号 sudo 权限: 已确认存在免密提权配置")
	case sudoKnown:
		evParts = append(evParts, "当前账号 sudo 权限: 未发现免密提权配置")
	default:
		evParts = append(evParts, "当前账号 sudo 权限: 不可读或无法确认")
	}
	f.Evidence = truncateEvidence(strings.Join(evParts, "\n"), maxEvidenceRunes)

	if len(extraUID0) > 0 {
		f.Severity = SeverityHigh
		if !complete {
			f.Status = CheckIncomplete
		}
		f.Summary = fmt.Sprintf("发现除 root 外的本地 UID=0 超级权限账号: %s。", strings.Join(extraUID0, "、"))
		f.Recommendation = "核查异常 UID=0 账号是否为后门账号，立即锁定或删除非预期特权账号。"
		return f
	}
	if nopasswdRisk {
		f.Severity = SeverityMedium
		if !complete {
			f.Status = CheckIncomplete
		}
		if nopasswdAll {
			f.Summary = "当前连接账号具备全局免密 sudo 提权权限。"
		} else {
			f.Summary = "当前连接账号存在免密 sudo 提权权限。"
		}
		f.Recommendation = "生产环境建议收紧 sudoers 至最小必要命令集，或要求输入 sudo 密码。"
		return f
	}
	if !complete {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "本地 UID=0 账号或当前账号 sudo 权限数据缺失或不可读，无法完成检查。"
		f.Recommendation = "确认只读采集权限后重新采集本地账号与当前账号 sudo 状态；本次不判定为通过。"
		return f
	}

	f.Severity = SeverityPass
	f.Summary = "本地仅 root 拥有 UID=0 权限，当前账号未发现免密 sudo 提权配置。"
	f.Recommendation = "定期审计本地 /etc/passwd 与当前账号的 sudo 授权变更。"
	return f
}

func sanitizeAccountName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 || !safeAccountNameRegexp.MatchString(name) {
		return ""
	}
	return name
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func lineHasNopasswd(line string) bool {
	return sudoNopasswdTagRegexp.MatchString(line)
}

func lineHasNopasswdAll(line string) bool {
	locations := sudoNopasswdTagRegexp.FindAllStringIndex(line, -1)
	for _, loc := range locations {
		rest := line[loc[1]:]
		if next := sudoNextTagRegexp.FindStringIndex(rest); next != nil {
			rest = rest[:next[0]]
		}
		for _, segment := range strings.Split(rest, ",") {
			fields := strings.Fields(strings.TrimSpace(segment))
			if len(fields) > 0 && strings.EqualFold(fields[0], "ALL") {
				return true
			}
		}
	}
	return false
}

func legacySudoCheckKnown(lines []string, closed bool) bool {
	if !closed || len(lines) == 0 {
		return false
	}
	recognized := false
	for _, line := range lines {
		lower := strings.ToLower(strings.TrimSpace(line))
		if lower == "" {
			continue
		}
		switch {
		case strings.Contains(lower, "password is required"),
			strings.Contains(lower, "terminal is required"),
			strings.Contains(lower, "no tty present"),
			strings.Contains(lower, "askpass"),
			strings.Contains(lower, "must have a tty"),
			strings.Contains(lower, "may not run sudo"),
			strings.Contains(lower, "not allowed to run sudo"),
			strings.Contains(lower, "is not in the sudoers"),
			strings.Contains(lower, "nopasswd"):
			recognized = true
		case strings.HasPrefix(lower, "sudo:"):
			// 未识别的 sudo 诊断信息不能当作已确认无风险。
		default:
			recognized = true
		}
	}
	return recognized
}

func evaluatePersistenceCheck(section string, policy AuditPolicy) Finding {
	f := Finding{
		ID:       FindingPersistenceCheck,
		Category: CategoryAccess,
		TitleKey: "security.finding.persistence_check",
		Title:    "定时任务持久化与异常高耗进程",
	}
	trimmed := strings.TrimSpace(section)
	if trimmed == "" {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获取到计划任务与进程采样数据，无法完成检查。"
		f.Recommendation = "确认只读采集权限（/etc/crontab、/etc/cron.d、当前用户 crontab 与 ps）后重新采集；本次不判定为通过。"
		return f
	}

	cronPart, procPart, _ := strings.Cut(trimmed, "---TOP_PROCS---")

	cronIncomplete := false
	cronCount := 0
	var suspiciousLabels []string
	for _, rawLine := range strings.Split(cronPart, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "CRON_SOURCE=") {
			status := ""
			for _, field := range strings.Fields(line) {
				if strings.HasPrefix(field, "STATUS=") {
					status = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(field, "STATUS=")))
				}
			}
			if !cronSourceStatusComplete(status) {
				cronIncomplete = true
			}
			continue
		}
		if strings.HasPrefix(strings.ToUpper(line), "CRON_STATUS=") {
			status := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(line), "CRON_STATUS=")))
			if !cronSourceStatusComplete(status) {
				cronIncomplete = true
			}
			continue
		}
		if isReadFailureMarker(line) {
			cronIncomplete = true
			continue
		}
		if strings.HasPrefix(line, "PROC_STATUS=") {
			continue
		}
		cronCount++
		for idx, re := range suspiciousCronPatterns {
			if re.MatchString(line) {
				label := "可疑执行模式"
				if idx < len(suspiciousCronLabels) {
					label = suspiciousCronLabels[idx]
				}
				suspiciousLabels = append(suspiciousLabels, label)
				break
			}
		}
	}
	cronComplete := !cronIncomplete

	threshold := policy.HighCPUPercent
	if threshold <= 0 {
		threshold = DefaultAuditPolicy().HighCPUPercent
	}

	type highCPUProcess struct {
		display string
		pid     string
		cpu     float64
	}
	var highCPU []highCPUProcess
	procFailed := false
	procValid := 0
	for _, rawLine := range strings.Split(procPart, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "PROC_STATUS=") {
			status := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "PROC_STATUS=")))
			if status != "OK" {
				procFailed = true
			}
			continue
		}
		if strings.HasPrefix(line, "CRON_SOURCE=") {
			continue
		}
		if isReadFailureMarker(line) {
			procFailed = true
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.EqualFold(fields[0], "PID") {
			continue
		}
		if !pidRegexp.MatchString(fields[0]) {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		cpu, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(cpu) || math.IsInf(cpu, 0) || cpu < 0 {
			continue
		}
		comm := fields[2]
		if comm == "" {
			continue
		}
		procValid++
		if cpu >= float64(threshold) && !commonSystemProcs[strings.ToLower(comm)] {
			highCPU = append(highCPU, highCPUProcess{
				display: sanitizeProcComm(comm),
				pid:     fields[0],
				cpu:     cpu,
			})
		}
	}
	procComplete := !procFailed && procValid > 0
	incomplete := !cronComplete || !procComplete

	evLines := []string{fmt.Sprintf("已读取有效计划任务条目数: %d", cronCount)}
	if !cronComplete {
		evLines = append(evLines, "计划任务采集: 部分来源不可读或状态未知")
	}
	if len(suspiciousLabels) > 0 {
		evLines = append(evLines, "可疑计划任务模式:\n- "+formatSuspiciousCronLabels(suspiciousLabels))
	}
	if !procComplete {
		if procFailed {
			evLines = append(evLines, "进程采样: 不可读")
		} else {
			evLines = append(evLines, "进程采样: 无有效进程数据")
		}
	} else {
		evLines = append(evLines, fmt.Sprintf("有效进程采样数: %d", procValid))
	}
	if len(highCPU) > 0 {
		procLines := make([]string, 0, len(highCPU))
		for _, p := range highCPU {
			procLines = append(procLines, fmt.Sprintf("%s (PID %s, CPU %.1f%%)", p.display, p.pid, p.cpu))
		}
		evLines = append(evLines, "非系统高 CPU 占用进程（资源使用异常，需结合业务确认）:\n"+strings.Join(procLines, "\n"))
	}
	f.Evidence = truncateEvidence(strings.Join(evLines, "\n"), maxEvidenceRunes)

	if len(suspiciousLabels) > 0 {
		f.Severity = SeverityHigh
		if incomplete {
			f.Status = CheckIncomplete
		}
		if len(highCPU) > 0 {
			f.Summary = fmt.Sprintf("检测到 %d 条可疑远程下载/脚本执行计划任务，并发现 %d 个非系统高 CPU 占用进程（资源使用异常，需结合业务确认）。", len(suspiciousLabels), len(highCPU))
		} else {
			f.Summary = fmt.Sprintf("检测到 %d 条可疑远程下载/脚本执行计划任务。", len(suspiciousLabels))
		}
		f.Recommendation = "立即核查 /etc/crontab、/etc/cron.d/ 与当前用户 crontab，清理未经授权的持久化脚本，并排查对应进程来源。"
		return f
	}
	if len(highCPU) > 0 {
		f.Severity = SeverityMedium
		if incomplete {
			f.Status = CheckIncomplete
		}
		f.Summary = fmt.Sprintf("检测到 %d 个非系统高 CPU 占用进程，属于资源使用异常，需结合业务确认。", len(highCPU))
		f.Recommendation = "排查对应进程的业务归属与二进制来源，确认是否为资源占用异常或失控任务；结合其他证据判断，不单凭 CPU 占用下结论。"
		return f
	}
	if incomplete {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "计划任务或进程采样数据缺失或不可读，无法确认持久化与资源异常状态。"
		f.Recommendation = "确认只读采集权限（/etc/crontab、/etc/cron.d、当前用户 crontab 与 ps）后重新采集；本次不判定为通过。"
		return f
	}

	f.Severity = SeverityPass
	f.Summary = fmt.Sprintf("已核查 %d 条定时任务及 %d 个进程采样，未发现可疑持久化或高耗资源异常。", cronCount, procValid)
	f.Recommendation = "保持对计划任务与进程资源占用的常态化巡检。"
	return f
}

func cronSourceStatusComplete(status string) bool {
	switch status {
	case "OK", "EMPTY", "ABSENT", "MISSING", "NOT_INSTALLED":
		return true
	default:
		return false
	}
}

func isReadFailureMarker(line string) bool {
	upper := strings.ToUpper(strings.TrimSpace(line))
	switch upper {
	case "UNREADABLE", "UNAVAILABLE", "ERROR", "FAILED", "READ_FAILED", "DENIED", "NO_DATA":
		return true
	}
	for _, prefix := range []string{"CRON_UNREADABLE", "CRON_ERROR", "CRON_READ_FAILED", "PROC_UNREADABLE", "PROC_ERROR", "PS_UNREADABLE"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

func sanitizeProcComm(comm string) string {
	comm = strings.TrimSpace(comm)
	if comm == "" || utf8.RuneCountInString(comm) > 64 || !safeProcCommRegexp.MatchString(comm) {
		return "未识别进程"
	}
	return comm
}

func formatSuspiciousCronLabels(labels []string) string {
	var order []string
	counts := make(map[string]int, len(labels))
	for _, label := range labels {
		if counts[label] == 0 {
			order = append(order, label)
		}
		counts[label]++
	}
	parts := make([]string, 0, len(order))
	for _, label := range order {
		parts = append(parts, fmt.Sprintf("%s (%d 条)", label, counts[label]))
	}
	return strings.Join(parts, "\n- ")
}
