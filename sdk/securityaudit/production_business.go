package securityaudit

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/util"
)

const (
	productionCertificateExpiryID = "certificate_expiry"
	productionBackupFreshnessID   = "backup_freshness"
	productionContainerPolicyID   = "container_policy"
	productionCriticalServicesID  = "critical_services"

	defaultCertificateWarnDays = 30
	defaultBackupMaxAgeHours   = 24
)

var (
	// 容器名仅允许常见安全字符，禁止路径分隔符、空白及前置短横线。
	containerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	// systemd 服务单元须为具体 *.service 名称，禁止通配符、路径与空白。
	systemdServiceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@:-]{0,120}\.service$`)
)

// productionBusinessScript 返回生产业务四项只读检查的 POSIX sh 采集片段。
// 脚本不得调用 exit 结束外层采集协议；未知 id 返回空字符串。
func productionBusinessScript(id, target, expected string, limit int) string {
	switch id {
	case productionCertificateExpiryID:
		return certificateExpiryScript(target, limit)
	case productionBackupFreshnessID:
		return backupFreshnessScript(target, limit)
	case productionContainerPolicyID:
		return containerPolicyScript(target)
	case productionCriticalServicesID:
		return criticalServicesScript(target, expected)
	default:
		return ""
	}
}

// productionBusinessFinding 解析生产业务四项采集输出并生成脱敏的 Finding。
// 失败、缺测或输出异常均归为 CheckIncomplete；未知 id 返回空 Finding。
func productionBusinessFinding(id, output, expected string, limit int) Finding {
	switch id {
	case productionCertificateExpiryID:
		return parseCertificateExpiry(output, limit)
	case productionBackupFreshnessID:
		return parseBackupFreshness(output, limit)
	case productionContainerPolicyID:
		return parseContainerPolicy(output)
	case productionCriticalServicesID:
		return parseCriticalServices(output, expected)
	default:
		return Finding{}
	}
}

func isSafeAbsolutePath(target string) bool {
	if target == "" || !strings.HasPrefix(target, "/") {
		return false
	}
	return !strings.ContainsAny(target, "\x00\r\n")
}

func parseContainerTarget(target string) (runtime, name string, ok bool) {
	rt, n, found := strings.Cut(target, ":")
	if !found {
		return "", "", false
	}
	if rt != "docker" && rt != "podman" {
		return "", "", false
	}
	if !containerNameRe.MatchString(n) {
		return "", "", false
	}
	return rt, n, true
}

func isValidServiceTarget(target string) bool {
	if !systemdServiceRe.MatchString(target) {
		return false
	}
	if strings.Contains(target, "..") || strings.HasSuffix(target, "@.service") {
		return false
	}
	return true
}

// parseBusinessKV 严格解析 KEY=VALUE 行，拒绝重复键、空行以外的异常行和未授权键。
func parseBusinessKV(output string, allowed map[string]bool) (map[string]string, bool) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil, false
	}
	fields := make(map[string]string)
	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" || !allowed[k] {
			return nil, false
		}
		if _, dup := fields[k]; dup {
			return nil, false
		}
		fields[k] = v
	}
	if len(fields) == 0 {
		return nil, false
	}
	return fields, true
}

func newBusinessFinding(id, dimension, title string) Finding {
	return Finding{
		CheckID:   id,
		Dimension: dimension,
		ID:        id,
		Category:  CategorySystem,
		TitleKey:  id,
		Title:     title,
		Status:    CheckIncomplete,
		Severity:  SeverityInfo,
	}
}

func certificateExpiryScript(target string, limit int) string {
	warnDays := limit
	if warnDays <= 0 {
		warnDays = defaultCertificateWarnDays
	}
	escapedTarget := util.ShellEscape(target)
	warnStr := strconv.Itoa(warnDays)
	if !isSafeAbsolutePath(target) {
		// 即使目标不合规，仍以转义形式留在注释之外的字面赋值中，避免拼接原文引发语法风险。
		return fmt.Sprintf("cert_path=%s\nwarn_days=%s\nprintf 'STATUS=invalid_target\\n'\n", escapedTarget, warnStr)
	}
	return fmt.Sprintf(`cert_path=%s
warn_days=%s
if [ ! -e "$cert_path" ]; then
  printf 'STATUS=not_found\n'
elif [ ! -f "$cert_path" ]; then
  printf 'STATUS=not_regular_file\n'
elif [ ! -r "$cert_path" ]; then
  printf 'STATUS=unreadable\n'
elif ! command -v openssl >/dev/null 2>&1; then
  printf 'STATUS=missing_tool\n'
elif ! command -v date >/dev/null 2>&1; then
  printf 'STATUS=missing_tool\n'
else
  end_line=$(openssl x509 -in "$cert_path" -noout -enddate 2>/dev/null)
  if [ $? -ne 0 ] || [ -z "$end_line" ]; then
    printf 'STATUS=parse_error\n'
  else
    end_val=${end_line#notAfter=}
    if [ "$end_val" = "$end_line" ] || [ -z "$end_val" ]; then
      printf 'STATUS=parse_error\n'
    else
      end_epoch=$(date -u -d "$end_val" +%%s 2>/dev/null)
      now_epoch=$(date -u +%%s 2>/dev/null)
      end_check=${end_epoch#-}
      case "$end_check" in ''|*[!0-9]*)
        end_epoch=""
        ;;
      esac
      case "$now_epoch" in ''|*[!0-9]*)
        now_epoch=""
        ;;
      esac
      if [ -z "$end_epoch" ] || [ -z "$now_epoch" ]; then
        printf 'STATUS=time_parse_error\n'
      else
        rem_sec=$((end_epoch - now_epoch))
        printf 'STATUS=ok\nREMAINING_SECONDS=%%s\nWARN_DAYS=%%s\n' "$rem_sec" "$warn_days"
      fi
    fi
  fi
fi
`, escapedTarget, warnStr)
}

func parseCertificateExpiry(output string, limit int) Finding {
	warnDays := limit
	if warnDays <= 0 {
		warnDays = defaultCertificateWarnDays
	}
	f := newBusinessFinding(productionCertificateExpiryID, "security", "业务证书有效期")
	fields, ok := parseBusinessKV(output, map[string]bool{
		"STATUS":            true,
		"REMAINING_SECONDS": true,
		"WARN_DAYS":         true,
	})
	if !ok {
		f.Summary = "未获得有效的证书有效期数据"
		return f
	}
	switch fields["STATUS"] {
	case "invalid_target":
		f.Summary = "证书路径配置无效，无法核对有效期"
		return f
	case "not_found":
		f.Summary = "指定证书文件不存在，无法核对有效期"
		return f
	case "not_regular_file":
		f.Summary = "指定目标不是普通文件，无法核对有效期"
		return f
	case "unreadable":
		f.Summary = "指定证书文件不可读，无法核对有效期"
		return f
	case "missing_tool":
		f.Summary = "主机缺少 openssl 或 date，无法核对证书有效期"
		return f
	case "parse_error", "time_parse_error":
		f.Summary = "无法解析指定证书的有效期元数据"
		return f
	case "ok":
		remStr, hasRem := fields["REMAINING_SECONDS"]
		if !hasRem {
			f.Summary = "证书有效期字段缺失"
			return f
		}
		remSec, err := strconv.ParseInt(remStr, 10, 64)
		if err != nil {
			f.Summary = "证书剩余秒数格式无效"
			return f
		}
		if wdStr, hasWD := fields["WARN_DAYS"]; hasWD {
			wd, err := strconv.Atoi(wdStr)
			if err != nil || wd <= 0 {
				f.Summary = "证书预警天数格式无效"
				return f
			}
		}
		f.Status = CheckChecked
		if remSec < 0 {
			f.Severity = SeverityHigh
			f.Summary = "业务证书已过期"
			f.Evidence = "仅核对指定本地证书有效期元数据，当前已超过到期时间。"
			f.Recommendation = "请及时更换并部署有效业务证书。"
			return f
		}
		remDays := remSec / 86400
		if remSec < int64(warnDays)*86400 {
			f.Severity = SeverityMedium
			f.Summary = "业务证书即将过期"
			f.Evidence = fmt.Sprintf("仅核对指定本地证书有效期元数据，剩余约 %d 天，预警阈值 %d 天。", remDays, warnDays)
			f.Recommendation = "请在证书到期前完成续期与替换。"
			return f
		}
		f.Severity = SeverityPass
		f.Summary = "业务证书仍在有效期内"
		f.Evidence = fmt.Sprintf("仅核对指定本地证书有效期元数据，剩余约 %d 天，预警阈值 %d 天。", remDays, warnDays)
		return f
	default:
		f.Summary = "无法识别证书有效期检查状态"
		return f
	}
}

func backupFreshnessScript(target string, limit int) string {
	maxHours := limit
	if maxHours <= 0 {
		maxHours = defaultBackupMaxAgeHours
	}
	escapedTarget := util.ShellEscape(target)
	hoursStr := strconv.Itoa(maxHours)
	if !isSafeAbsolutePath(target) {
		return fmt.Sprintf("backup_dir=%s\nmax_hours=%s\nprintf 'STATUS=invalid_target\\n'\n", escapedTarget, hoursStr)
	}
	return fmt.Sprintf(`backup_dir=%s
max_hours=%s
if [ ! -e "$backup_dir" ]; then
  printf 'STATUS=not_found\n'
elif [ ! -d "$backup_dir" ]; then
  printf 'STATUS=not_dir\n'
elif [ ! -r "$backup_dir" ] || [ ! -x "$backup_dir" ]; then
  printf 'STATUS=unreadable\n'
elif ! command -v stat >/dev/null 2>&1 || ! command -v date >/dev/null 2>&1; then
  printf 'STATUS=missing_tool\n'
else
  now_epoch=$(date -u +%%s 2>/dev/null)
  case "$now_epoch" in ''|*[!0-9]*)
    now_epoch=""
    ;;
  esac
  if [ -z "$now_epoch" ]; then
    printf 'STATUS=time_error\n'
  else
    total_files=0
    nonempty_files=0
    stat_errors=0
    latest_mtime=""
    for bf in "$backup_dir"/* "$backup_dir"/.[!.]* "$backup_dir"/..?*; do
      if [ ! -e "$bf" ] && [ ! -L "$bf" ]; then
        continue
      fi
      if [ -L "$bf" ] || [ ! -f "$bf" ]; then
        continue
      fi
      meta=$(stat -c '%%Y:%%s' "$bf" 2>/dev/null)
      if [ $? -ne 0 ] || [ -z "$meta" ]; then
        stat_errors=$((stat_errors + 1))
        continue
      fi
      bmtime=${meta%%:*}
      bsize=${meta#*:}
      case "$bmtime" in ''|*[!0-9]*)
        stat_errors=$((stat_errors + 1))
        continue
        ;;
      esac
      case "$bsize" in ''|*[!0-9]*)
        stat_errors=$((stat_errors + 1))
        continue
        ;;
      esac
      total_files=$((total_files + 1))
      if [ "$bsize" -gt 0 ]; then
        nonempty_files=$((nonempty_files + 1))
        if [ -z "$latest_mtime" ] || [ "$bmtime" -gt "$latest_mtime" ]; then
          latest_mtime="$bmtime"
        fi
      fi
    done
    if [ "$nonempty_files" -gt 0 ]; then
      age_sec=$((now_epoch - latest_mtime))
      printf 'STATUS=ok\nTOTAL_FILES=%%s\nNONEMPTY_FILES=%%s\nSTAT_ERRORS=%%s\nAGE_SECONDS=%%s\nMAX_AGE_HOURS=%%s\n' "$total_files" "$nonempty_files" "$stat_errors" "$age_sec" "$max_hours"
    elif [ "$total_files" -gt 0 ]; then
      printf 'STATUS=all_empty\nTOTAL_FILES=%%s\nNONEMPTY_FILES=0\nSTAT_ERRORS=%%s\nMAX_AGE_HOURS=%%s\n' "$total_files" "$stat_errors" "$max_hours"
    elif [ "$stat_errors" -gt 0 ]; then
      printf 'STATUS=stat_error\nTOTAL_FILES=0\nNONEMPTY_FILES=0\nSTAT_ERRORS=%%s\nMAX_AGE_HOURS=%%s\n' "$stat_errors" "$max_hours"
    else
      printf 'STATUS=no_files\nTOTAL_FILES=0\nNONEMPTY_FILES=0\nSTAT_ERRORS=0\nMAX_AGE_HOURS=%%s\n' "$max_hours"
    fi
  fi
fi
`, escapedTarget, hoursStr)
}

func parseBackupFreshness(output string, limit int) Finding {
	maxHours := limit
	if maxHours <= 0 {
		maxHours = defaultBackupMaxAgeHours
	}
	f := newBusinessFinding(productionBackupFreshnessID, "health", "备份文件新鲜度")
	fields, ok := parseBusinessKV(output, map[string]bool{
		"STATUS":         true,
		"TOTAL_FILES":    true,
		"NONEMPTY_FILES": true,
		"STAT_ERRORS":    true,
		"AGE_SECONDS":    true,
		"MAX_AGE_HOURS":  true,
	})
	if !ok {
		f.Summary = "未获得有效的备份新鲜度数据"
		return f
	}
	if mhStr, hasMH := fields["MAX_AGE_HOURS"]; hasMH {
		mh, err := strconv.Atoi(mhStr)
		if err != nil || mh <= 0 {
			f.Summary = "备份时效阈值格式无效"
			return f
		}
	}
	switch fields["STATUS"] {
	case "invalid_target":
		f.Summary = "备份目录配置无效，无法检查新鲜度"
		return f
	case "not_found":
		f.Summary = "指定备份目录不存在，无法检查新鲜度"
		return f
	case "not_dir":
		f.Summary = "指定备份目标不是目录，无法检查新鲜度"
		return f
	case "unreadable":
		f.Summary = "指定备份目录不可读或不可遍历"
		return f
	case "missing_tool":
		f.Summary = "主机缺少 stat 或 date，无法检查备份新鲜度"
		return f
	case "time_error":
		f.Summary = "无法获取主机当前时间，无法检查备份新鲜度"
		return f
	case "stat_error":
		f.Summary = "无法读取备份文件元数据"
		return f
	case "no_files":
		f.Status = CheckChecked
		f.Severity = SeverityMedium
		f.Summary = "备份目录中未发现直属普通文件"
		f.Evidence = "仅核对目录直属普通文件的时间与非空状态，未发现文件，不代表备份可恢复。"
		f.Recommendation = "请核查备份任务执行状态及输出目录配置。"
		return f
	case "all_empty":
		totalFiles, err1 := strconv.Atoi(fields["TOTAL_FILES"])
		statErrors, err2 := strconv.Atoi(fields["STAT_ERRORS"])
		if err1 != nil || err2 != nil || totalFiles <= 0 || statErrors < 0 {
			f.Summary = "备份文件计数无效"
			return f
		}
		if statErrors > 0 {
			f.Summary = "部分备份文件元数据读取失败且未发现非空备份"
			f.Evidence = fmt.Sprintf("检测到 %d 个空文件及 %d 个读取失败项，不代表备份可恢复。", totalFiles, statErrors)
			return f
		}
		f.Status = CheckChecked
		f.Severity = SeverityMedium
		f.Summary = "备份目录中的直属普通文件均为空"
		f.Evidence = fmt.Sprintf("共检测到 %d 个直属普通文件，非空文件为 0，不代表备份可恢复。", totalFiles)
		f.Recommendation = "请检查备份任务是否异常退出或存储空间不足。"
		return f
	case "ok":
		totalFiles, err1 := strconv.Atoi(fields["TOTAL_FILES"])
		nonemptyFiles, err2 := strconv.Atoi(fields["NONEMPTY_FILES"])
		statErrors, err3 := strconv.Atoi(fields["STAT_ERRORS"])
		ageSec, err4 := strconv.ParseInt(fields["AGE_SECONDS"], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			f.Summary = "备份新鲜度指标格式无效"
			return f
		}
		if totalFiles < 1 || nonemptyFiles < 1 || nonemptyFiles > totalFiles || statErrors < 0 {
			f.Summary = "备份新鲜度指标异常"
			return f
		}
		if ageSec < 0 {
			f.Summary = "备份文件修改时间晚于当前系统时间，无法判断新鲜度"
			f.Evidence = "仅核对目录直属普通文件的时间与非空状态，不代表备份可恢复。"
			return f
		}
		ageHours := ageSec / 3600
		if ageSec > int64(maxHours)*3600 {
			f.Status = CheckChecked
			f.Severity = SeverityMedium
			f.Summary = "最新非空备份文件已超过时效阈值"
			f.Evidence = fmt.Sprintf("最新非空文件距今约 %d 小时，阈值 %d 小时；共 %d 个直属普通文件（%d 个非空），不代表备份可恢复。", ageHours, maxHours, totalFiles, nonemptyFiles)
			f.Recommendation = "请核查备份调度与运行日志，并定期开展恢复演练。"
			return f
		}
		if statErrors > 0 {
			f.Summary = "部分备份文件元数据读取失败，无法确认最新状态"
			f.Evidence = fmt.Sprintf("已知非空文件距今约 %d 小时，另有 %d 个文件读取失败，不代表备份可恢复。", ageHours, statErrors)
			return f
		}
		f.Status = CheckChecked
		f.Severity = SeverityPass
		f.Summary = "存在时效内的非空备份文件"
		f.Evidence = fmt.Sprintf("最新非空文件距今约 %d 小时，阈值 %d 小时；共 %d 个直属普通文件（%d 个非空），不代表备份可恢复。", ageHours, maxHours, totalFiles, nonemptyFiles)
		f.Recommendation = "请继续定期验证备份完整性与可恢复性。"
		return f
	default:
		f.Summary = "无法识别备份新鲜度检查状态"
		return f
	}
}

func containerPolicyScript(target string) string {
	runtime, name, ok := parseContainerTarget(target)
	if !ok {
		return "printf 'STATUS=invalid_target\\n'\n"
	}
	escapedName := util.ShellEscape(name)
	return fmt.Sprintf(`ctr_bin=%s
ctr_name=%s
if ! command -v "$ctr_bin" >/dev/null 2>&1; then
  printf 'STATUS=missing_tool\n'
else
  raw=$("$ctr_bin" inspect --type container --format '{{.State.Running}}|{{.HostConfig.Privileged}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}|{{.HostConfig.NetworkMode}}|{{.HostConfig.PidMode}}' -- "$ctr_name" 2>/dev/null)
  if [ $? -ne 0 ] || [ -z "$raw" ]; then
    printf 'STATUS=inspect_error\n'
  else
    c_run=${raw%%%%|*}
    c_rest=${raw#*|}
    c_priv=${c_rest%%%%|*}
    c_rest=${c_rest#*|}
    c_health=${c_rest%%%%|*}
    c_rest=${c_rest#*|}
    c_net=${c_rest%%%%|*}
    c_pid=${c_rest#*|}
    case "$c_run" in true|false) ;; *) c_run="" ;; esac
    case "$c_priv" in true|false) ;; *) c_priv="" ;; esac
    case "$c_health" in healthy|unhealthy|starting|none) ;; *) c_health="" ;; esac
    if [ "$c_net" = "host" ]; then
      c_host_net=true
    else
      c_host_net=false
    fi
    if [ "$c_pid" = "host" ]; then
      c_host_pid=true
    else
      c_host_pid=false
    fi
    if [ -z "$c_run" ] || [ -z "$c_priv" ] || [ -z "$c_health" ]; then
      printf 'STATUS=parse_error\n'
    else
      printf 'STATUS=ok\nRUNNING=%%s\nPRIVILEGED=%%s\nHEALTH=%%s\nHOST_NET=%%s\nHOST_PID=%%s\n' "$c_run" "$c_priv" "$c_health" "$c_host_net" "$c_host_pid"
    fi
  fi
fi
`, runtime, escapedName)
}

func parseContainerPolicy(output string) Finding {
	f := newBusinessFinding(productionContainerPolicyID, "security", "容器运行策略")
	fields, ok := parseBusinessKV(output, map[string]bool{
		"STATUS":     true,
		"RUNNING":    true,
		"PRIVILEGED": true,
		"HEALTH":     true,
		"HOST_NET":   true,
		"HOST_PID":   true,
	})
	if !ok {
		f.Summary = "未获得有效的容器运行策略数据"
		return f
	}
	switch fields["STATUS"] {
	case "invalid_target":
		f.Summary = "容器目标格式无效，需为 docker:NAME 或 podman:NAME"
		return f
	case "missing_tool":
		f.Summary = "主机缺少对应的容器运行时命令"
		return f
	case "inspect_error":
		f.Summary = "无法读取指定容器的运行策略信息"
		return f
	case "parse_error":
		f.Summary = "容器运行策略返回字段无效"
		return f
	case "ok":
		running, ok1 := fields["RUNNING"]
		priv, ok2 := fields["PRIVILEGED"]
		health, ok3 := fields["HEALTH"]
		hostNet, ok4 := fields["HOST_NET"]
		hostPid, ok5 := fields["HOST_PID"]
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			f.Summary = "容器运行策略字段缺失"
			return f
		}
		if !isBoolToken(running) || !isBoolToken(priv) || !isBoolToken(hostNet) || !isBoolToken(hostPid) {
			f.Summary = "容器布尔策略字段格式无效"
			return f
		}
		switch health {
		case "healthy", "unhealthy", "starting", "none":
		default:
			f.Summary = "容器健康状态字段格式无效"
			return f
		}
		evidence := fmt.Sprintf("仅采集必要运行约束摘要：运行=%s，特权=%s，健康=%s，宿主机网络=%s，宿主机PID=%s。", running, priv, health, hostNet, hostPid)
		f.Status = CheckChecked
		f.Evidence = evidence
		switch {
		case priv == "true":
			f.Severity = SeverityHigh
			f.Summary = "容器以特权模式运行"
			f.Recommendation = "请评估并移除特权模式，改用最小必要权限能力。"
		case running == "false":
			f.Severity = SeverityMedium
			f.Summary = "指定容器未处于运行状态"
			f.Recommendation = "请核对该容器是否应保持运行并查看容器日志。"
		case health == "unhealthy":
			f.Severity = SeverityMedium
			f.Summary = "指定容器健康检查异常"
			f.Recommendation = "请排查容器内业务进程及健康检查配置。"
		case hostNet == "true" || hostPid == "true":
			f.Severity = SeverityMedium
			f.Summary = "容器共享宿主机网络或进程命名空间"
			f.Recommendation = "如非必要，请取消宿主机网络或进程命名空间共享。"
		case health == "starting":
			f.Severity = SeverityInfo
			f.Summary = "指定容器健康检查仍在启动阶段"
		default:
			f.Severity = SeverityPass
			f.Summary = "容器运行约束与状态正常"
		}
		return f
	default:
		f.Summary = "无法识别容器运行策略检查状态"
		return f
	}
}

func isBoolToken(s string) bool {
	return s == "true" || s == "false"
}

func criticalServicesScript(target, expected string) string {
	if !isValidServiceTarget(target) {
		return "printf 'STATUS=invalid_target\\n'\n"
	}
	if expected != "active" && expected != "inactive" {
		return "printf 'STATUS=invalid_expected\\n'\n"
	}
	escapedUnit := util.ShellEscape(target)
	return fmt.Sprintf(`svc_unit=%s
if ! command -v systemctl >/dev/null 2>&1; then
  printf 'STATUS=missing_tool\n'
else
  load_state=$(systemctl show -p LoadState --value -- "$svc_unit" 2>/dev/null)
  load_rc=$?
  if [ "$load_rc" -ne 0 ] || [ -z "$load_state" ]; then
    printf 'STATUS=query_failed\n'
  elif [ "$load_state" = "not-found" ]; then
    printf 'STATUS=not_found\n'
  else
    case "$load_state" in
      loaded|masked|error|stub)
        norm_load="$load_state"
        ;;
      *)
        norm_load="other"
        ;;
    esac
    active_state=$(systemctl is-active -- "$svc_unit" 2>/dev/null)
    case "$active_state" in
      active|reloading|inactive|failed|activating|deactivating|maintenance|refreshing)
        printf 'STATUS=ok\nLOAD_STATE=%%s\nACTIVE_STATE=%%s\n' "$norm_load" "$active_state"
        ;;
      *)
        printf 'STATUS=query_failed\n'
        ;;
    esac
  fi
fi
`, escapedUnit)
}

func parseCriticalServices(output, expected string) Finding {
	f := newBusinessFinding(productionCriticalServicesID, "health", "关键服务状态")
	if expected != "active" && expected != "inactive" {
		f.Summary = "关键服务期望状态配置无效"
		return f
	}
	fields, ok := parseBusinessKV(output, map[string]bool{
		"STATUS":       true,
		"LOAD_STATE":   true,
		"ACTIVE_STATE": true,
	})
	if !ok {
		f.Summary = "未获得有效的关键服务状态数据"
		return f
	}
	switch fields["STATUS"] {
	case "invalid_target":
		f.Summary = "关键服务单元名称配置无效"
		return f
	case "invalid_expected":
		f.Summary = "关键服务期望状态配置无效"
		return f
	case "missing_tool":
		f.Summary = "主机缺少 systemctl，无法查询关键服务状态"
		return f
	case "query_failed":
		f.Summary = "关键服务状态查询失败，无法确认服务状态"
		return f
	case "not_found":
		f.Status = CheckChecked
		if expected == "active" {
			f.Severity = SeverityMedium
			f.Summary = "期望运行的关键服务不存在"
			f.Evidence = "systemd 明确报告目标服务单元未找到，期望状态 active。"
			f.Recommendation = "请核对服务单元是否已安装及名称配置是否正确。"
			return f
		}
		f.Severity = SeverityPass
		f.Summary = "目标服务单元未找到且未运行"
		f.Evidence = "systemd 明确报告目标服务单元未找到，期望状态 inactive。"
		return f
	case "ok":
		activeState, hasActive := fields["ACTIVE_STATE"]
		loadState, hasLoad := fields["LOAD_STATE"]
		if !hasActive || !hasLoad {
			f.Summary = "关键服务状态字段缺失"
			return f
		}
		switch loadState {
		case "loaded", "masked", "error", "stub", "other":
		default:
			f.Summary = "关键服务加载状态字段无效"
			return f
		}
		switch activeState {
		case "active", "reloading", "inactive", "failed", "activating", "deactivating", "maintenance", "refreshing":
		default:
			f.Summary = "关键服务运行状态字段无效"
			return f
		}
		f.Status = CheckChecked
		f.Evidence = fmt.Sprintf("当前状态 %s（加载状态 %s），期望 %s。", activeState, loadState, expected)
		if activeState == expected {
			f.Severity = SeverityPass
			if expected == "active" {
				f.Summary = "关键服务运行状态符合期望"
			} else {
				f.Summary = "关键服务保持停止状态，符合期望"
			}
			return f
		}
		f.Severity = SeverityMedium
		if expected == "active" {
			f.Summary = "关键服务未处于期望的运行状态"
			f.Recommendation = "请检查关键服务运行状态及相关日志。"
		} else {
			f.Summary = "关键服务运行状态与期望不符"
			f.Recommendation = "请确认该服务是否应保持停止状态。"
		}
		return f
	default:
		f.Summary = "无法识别关键服务检查状态"
		return f
	}
}
