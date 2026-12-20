package securityaudit

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/util"
)

const (
	prodCheckKernelPolicy   = "kernel_policy"
	prodCheckStartupDrift   = "startup_drift"
	prodCheckSSHAuthDrift   = "ssh_authorization_drift"
	prodCheckLogAnomalies   = "log_anomalies"
	defaultLogWindowMinutes = 60
	maxLogWindowMinutes     = 10080
)

var (
	// 允许读取的内核参数白名单，键为 sysctl 参数名，值为只读 /proc/sys 路径。
	kernelPolicyAllowlist = map[string]string{
		"kernel.randomize_va_space": "/proc/sys/kernel/randomize_va_space",
		"kernel.kptr_restrict":      "/proc/sys/kernel/kptr_restrict",
		"net.ipv4.ip_forward":       "/proc/sys/net/ipv4/ip_forward",
		"fs.protected_symlinks":     "/proc/sys/fs/protected_symlinks",
		"fs.protected_hardlinks":    "/proc/sys/fs/protected_hardlinks",
	}
	lowerSHA256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	serviceUnitRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_@.-]{0,119}\.service$`)
	digitsOnlyRe  = regexp.MustCompile(`^[0-9]{1,12}$`)
	sshUnitNames  = map[string]struct{}{"ssh.service": {}, "sshd.service": {}, "openssh-server.service": {}}
	sshUnitPrefix = []string{"ssh@", "sshd@"}
)

// productionSystemScript 返回生产方案系统与日志类检查的只读 POSIX sh 片段。
// 脚本不得调用 exit 结束外层会话，所有外部目标参数均经 util.ShellEscape 转义；未知或非法参数返回空串。
func productionSystemScript(id, target string, limit int) string {
	switch id {
	case prodCheckKernelPolicy:
		procPath, ok := kernelPolicyAllowlist[target]
		if !ok {
			return ""
		}
		return buildKernelPolicyScript(target, procPath)
	case prodCheckStartupDrift:
		if target != "" {
			return ""
		}
		return startupDriftScript
	case prodCheckSSHAuthDrift:
		if !isValidAuthorizedKeysPath(target) {
			return ""
		}
		return buildSSHAuthDriftScript(target)
	case prodCheckLogAnomalies:
		if !isValidNonSSHServiceUnit(target) {
			return ""
		}
		return buildLogAnomaliesScript(target, normalizeLogWindowMinutes(limit))
	default:
		return ""
	}
}

// productionSystemFinding 将生产方案系统与日志类检查的受限输出解析为脱敏结论。
// 未知 id 返回零值 Finding；缺测、异常或格式非法统一返回 CheckIncomplete + SeverityInfo。
func productionSystemFinding(id, output, expected string, limit int) Finding {
	switch id {
	case prodCheckKernelPolicy:
		return parseKernelPolicyFinding(output, expected)
	case prodCheckStartupDrift:
		return parseDriftFinding(
			output,
			expected,
			prodCheckStartupDrift,
			CategorySystem,
			"security_audit.finding.startup_drift",
			"启动服务与定时器基线",
			"SD_STATE",
			"SD_COUNT",
			"SD_DIGEST",
			"已启用服务与定时器集合",
			"未能取得有效的启动项集合摘要",
			"人工核对当前已启用的服务与定时器集合后，将参照摘要填入期望值以开启漂移检查。",
			"核对主机最近新增或变更的 systemd service 与 timer，确认属授权变更后更新参照摘要。",
		)
	case prodCheckSSHAuthDrift:
		return parseDriftFinding(
			output,
			expected,
			prodCheckSSHAuthDrift,
			CategorySSH,
			"security_audit.finding.ssh_authorization_drift",
			"SSH 授权公钥指纹基线",
			"AK_STATE",
			"AK_COUNT",
			"AK_DIGEST",
			"授权公钥指纹集合",
			"未能取得有效的公钥指纹集合摘要",
			"人工核对授权公钥集合后，将参照摘要填入期望值以开启漂移检查。",
			"核对授权公钥文件最近新增或删除的公钥，确认属授权变更后更新参照摘要。",
		)
	case prodCheckLogAnomalies:
		return parseLogAnomaliesFinding(output, limit)
	default:
		return Finding{}
	}
}

func buildKernelPolicyScript(key, procPath string) string {
	return fmt.Sprintf(`kp_key=%s
kp_path=%s
kp_val=""
if [ -r "$kp_path" ]; then
  kp_val=$(cat "$kp_path" 2>/dev/null) || kp_val=""
elif command -v sysctl >/dev/null 2>&1; then
  kp_val=$(sysctl -n "$kp_key" 2>/dev/null) || kp_val=""
fi
case "$kp_val" in
  0|1|2)
    printf 'KP_STATE=OK\nKP_VALUE=%%s\n' "$kp_val"
    ;;
  '')
    printf 'KP_STATE=MISSING\n'
    ;;
  *)
    printf 'KP_STATE=INVALID\n'
    ;;
esac
`, util.ShellEscape(key), util.ShellEscape(procPath))
}

const startupDriftScript = `sd_hash() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 | awk '{print $NF}'
  else
    return 1
  fi
}

if ! command -v systemctl >/dev/null 2>&1; then
  printf 'SD_STATE=NO_SYSTEMCTL\n'
elif ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1 && ! command -v openssl >/dev/null 2>&1; then
  printf 'SD_STATE=NO_SHA256\n'
else
  sd_raw=$(LC_ALL=C systemctl list-unit-files --type=service,timer --state=enabled --no-legend --no-pager 2>/dev/null)
  sd_rc=$?
  if [ "$sd_rc" -ne 0 ]; then
    printf 'SD_STATE=QUERY_FAILED\n'
  else
    sd_list=$(printf '%s\n' "$sd_raw" | LC_ALL=C awk '$1 ~ /\.(service|timer)$/ { print $1 }' | LC_ALL=C sort -u)
    if [ -z "$sd_list" ]; then
      printf 'SD_STATE=EMPTY\n'
    else
      sd_count=$(printf '%s\n' "$sd_list" | LC_ALL=C awk 'NF > 0 { n++ } END { print n + 0 }')
      sd_digest=$(printf '%s\n' "$sd_list" | sd_hash 2>/dev/null) || sd_digest=""
      case "$sd_digest" in
        [0-9a-f]*)
          if [ "${#sd_digest}" -eq 64 ] && [ "$sd_count" -gt 0 ] 2>/dev/null; then
            printf 'SD_STATE=OK\nSD_COUNT=%s\nSD_DIGEST=%s\n' "$sd_count" "$sd_digest"
          else
            printf 'SD_STATE=INVALID_DIGEST\n'
          fi
          ;;
        *)
          printf 'SD_STATE=INVALID_DIGEST\n'
          ;;
      esac
    fi
  fi
fi
`

func buildSSHAuthDriftScript(targetPath string) string {
	return fmt.Sprintf(`ak_hash() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 | awk '{print $NF}'
  else
    return 1
  fi
}

ak_path=%s
if [ ! -e "$ak_path" ]; then
  printf 'AK_STATE=MISSING\n'
elif [ ! -f "$ak_path" ]; then
  printf 'AK_STATE=INVALID_FILE\n'
elif [ ! -r "$ak_path" ]; then
  printf 'AK_STATE=UNREADABLE\n'
elif ! command -v ssh-keygen >/dev/null 2>&1; then
  printf 'AK_STATE=NO_SSH_KEYGEN\n'
elif ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1 && ! command -v openssl >/dev/null 2>&1; then
  printf 'AK_STATE=NO_SHA256\n'
else
  ak_raw=$(LC_ALL=C ssh-keygen -l -E sha256 -f "$ak_path" 2>/dev/null)
  ak_rc=$?
  if [ "$ak_rc" -ne 0 ]; then
    printf 'AK_STATE=PARSE_FAILED\n'
  else
    ak_list=$(printf '%%s\n' "$ak_raw" | LC_ALL=C awk '$2 ~ /^SHA256:[A-Za-z0-9+\/=]+$/ { print $2 }' | LC_ALL=C sort -u)
    if [ -z "$ak_list" ]; then
      printf 'AK_STATE=EMPTY\n'
    else
      ak_count=$(printf '%%s\n' "$ak_list" | LC_ALL=C awk 'NF > 0 { n++ } END { print n + 0 }')
      ak_digest=$(printf '%%s\n' "$ak_list" | ak_hash 2>/dev/null) || ak_digest=""
      case "$ak_digest" in
        [0-9a-f]*)
          if [ "${#ak_digest}" -eq 64 ] && [ "$ak_count" -gt 0 ] 2>/dev/null; then
            printf 'AK_STATE=OK\nAK_COUNT=%%s\nAK_DIGEST=%%s\n' "$ak_count" "$ak_digest"
          else
            printf 'AK_STATE=INVALID_DIGEST\n'
          fi
          ;;
        *)
          printf 'AK_STATE=INVALID_DIGEST\n'
          ;;
      esac
    fi
  fi
fi
`, util.ShellEscape(targetPath))
}

func buildLogAnomaliesScript(unit string, minutes int) string {
	since := fmt.Sprintf("%d minutes ago", minutes)
	return fmt.Sprintf(`la_unit=%s
la_since=%s
if ! command -v journalctl >/dev/null 2>&1; then
  printf 'LA_STATE=NO_JOURNALCTL\n'
elif [ ! -d /var/log/journal ] && [ ! -d /run/log/journal ]; then
  printf 'LA_STATE=NO_JOURNAL\n'
else
  la_out=$(LC_ALL=C journalctl -u "$la_unit" -p err --since "$la_since" --no-pager -o short-unix 2>&1)
  la_rc=$?
  if [ "$la_rc" -ne 0 ]; then
    printf 'LA_STATE=QUERY_FAILED\n'
  else
    la_res=$(printf '%%s\n' "$la_out" | LC_ALL=C awk '
      /^(Hint: You are currently not seeing messages|No journal files|Insufficient permissions|Permission denied)/ { blocked=1; next }
      /^[0-9]+(\.[0-9]+)? / {
        if ($0 ~ /(^|[[:space:]])(sshd|ssh)(\[[0-9]+\])?:/) next
        n++
      }
      END {
        if (blocked) print "BLOCKED"
        else print n + 0
      }
    ')
    if [ "$la_res" = "BLOCKED" ] || [ -z "$la_res" ]; then
      printf 'LA_STATE=NO_ACCESS\n'
    else
      case "$la_res" in
        ''|*[!0-9]*)
          printf 'LA_STATE=QUERY_FAILED\n'
          ;;
        *)
          printf 'LA_STATE=OK\nLA_COUNT=%%s\n' "$la_res"
          ;;
      esac
    fi
  fi
fi
`, util.ShellEscape(unit), util.ShellEscape(since))
}

func parseKernelPolicyFinding(output, expected string) Finding {
	f := Finding{
		ID:       prodCheckKernelPolicy,
		Category: CategorySystem,
		TitleKey: "security_audit.finding.kernel_policy",
		Title:    "内核参数基线",
		Status:   CheckIncomplete,
		Severity: SeverityInfo,
	}
	if !isValidKernelPolicyValue(expected) {
		f.Summary = "内核参数期望值无效，需为 0、1 或 2"
		f.Evidence = "未执行基线对比，未回显原始配置值。"
		f.Recommendation = "将期望值配置为 0、1 或 2 后重新检查。"
		return f
	}
	kv, ok := parseStrictKV(output)
	if !ok || kv["KP_STATE"] != "OK" {
		f.Summary = "未能读取有效的内核参数值"
		f.Evidence = "目标参数不可读、不存在或返回值超出支持范围。"
		f.Recommendation = "确认目标主机存在该 sysctl 参数且当前账户具有只读访问权限。"
		return f
	}
	actual := kv["KP_VALUE"]
	if !isValidKernelPolicyValue(actual) || len(kv) != 2 {
		f.Summary = "未能读取有效的内核参数值"
		f.Evidence = "参数输出格式异常，未回显原始值。"
		f.Recommendation = "核对目标主机 sysctl 输出格式与只读权限。"
		return f
	}
	f.Status = CheckChecked
	f.Evidence = fmt.Sprintf("当前值 %s，期望值 %s。", actual, expected)
	if actual == expected {
		f.Severity = SeverityPass
		f.Summary = "内核参数符合基线期望"
		f.Recommendation = "继续保持当前内核参数基线配置。"
		return f
	}
	f.Severity = SeverityMedium
	f.Summary = "内核参数与基线期望不一致"
	f.Recommendation = "核对主机内核参数基线并按变更流程评估调整。"
	return f
}

func parseDriftFinding(
	output, expected string,
	id, category, titleKey, title string,
	stateKey, countKey, digestKey string,
	subject, failSummary, unsetRec, driftRec string,
) Finding {
	f := Finding{
		ID:       id,
		Category: category,
		TitleKey: titleKey,
		Title:    title,
		Status:   CheckIncomplete,
		Severity: SeverityInfo,
	}
	kv, ok := parseStrictKV(output)
	if !ok || kv[stateKey] != "OK" || len(kv) != 3 {
		f.Summary = failSummary
		f.Evidence = "未取得完整摘要，未回显原始输出或目标路径。"
		f.Recommendation = "确认相关只读命令可用且当前账户具备读取权限后重试。"
		return f
	}
	countStr, digest := kv[countKey], kv[digestKey]
	if !digitsOnlyRe.MatchString(countStr) || !lowerSHA256Re.MatchString(digest) {
		f.Summary = failSummary
		f.Evidence = "摘要或计数格式异常，未回显原始输出。"
		f.Recommendation = "确认主机工具版本正常后重新采集。"
		return f
	}
	count, err := strconv.Atoi(countStr)
	if err != nil || count <= 0 {
		f.Summary = failSummary
		f.Evidence = "集合计数无效，未回显原始输出。"
		f.Recommendation = "确认主机存在有效记录后重新采集。"
		return f
	}
	if expected == "" {
		f.Summary = fmt.Sprintf("尚未配置%s参照摘要，已生成可供确认的基准摘要", subject)
		f.Evidence = fmt.Sprintf("参照摘要（SHA256）：%s；条目数量：%d。", digest, count)
		f.Recommendation = unsetRec
		return f
	}
	if !lowerSHA256Re.MatchString(expected) {
		f.Summary = "期望摘要格式无效，需为 64 位小写十六进制 SHA256"
		f.Evidence = "未执行对比，未回显原始配置值。"
		f.Recommendation = "填入 64 位小写十六进制 SHA256 摘要后重新检查。"
		return f
	}
	f.Status = CheckChecked
	if digest == expected {
		f.Severity = SeverityPass
		f.Summary = fmt.Sprintf("%s与参照摘要一致", subject)
		f.Evidence = fmt.Sprintf("参照摘要（SHA256）：%s；条目数量：%d。", digest, count)
		f.Recommendation = "继续定期复核摘要是否发生未授权变更。"
		return f
	}
	f.Severity = SeverityMedium
	f.Summary = fmt.Sprintf("%s相对参照摘要发生变化", subject)
	f.Evidence = fmt.Sprintf("当前摘要（SHA256）：%s；期望摘要（SHA256）：%s；条目数量：%d。", digest, expected, count)
	f.Recommendation = driftRec
	return f
}

func parseLogAnomaliesFinding(output string, limit int) Finding {
	window := normalizeLogWindowMinutes(limit)
	f := Finding{
		ID:       prodCheckLogAnomalies,
		Category: CategorySystem,
		TitleKey: "security_audit.finding.log_anomalies",
		Title:    "服务错误日志异常计数",
		Status:   CheckIncomplete,
		Severity: SeverityInfo,
	}
	kv, ok := parseStrictKV(output)
	if !ok || kv["LA_STATE"] != "OK" || len(kv) != 2 {
		f.Summary = "未能取得目标服务的有效错误日志计数"
		f.Evidence = "日志命令不可用、权限不足或查询失败，未记为零。"
		f.Recommendation = "确认 journalctl 可用且当前账户具有日志只读权限后重试。"
		return f
	}
	countStr := kv["LA_COUNT"]
	if !digitsOnlyRe.MatchString(countStr) {
		f.Summary = "未能取得目标服务的有效错误日志计数"
		f.Evidence = "日志计数格式异常，未记为零。"
		f.Recommendation = "确认目标主机 journalctl 输出正常后重试。"
		return f
	}
	count, err := strconv.Atoi(countStr)
	if err != nil || count < 0 {
		f.Summary = "未能取得目标服务的有效错误日志计数"
		f.Evidence = "日志计数无效，未记为零。"
		f.Recommendation = "确认目标主机 journalctl 输出正常后重试。"
		return f
	}
	f.Status = CheckChecked
	f.Evidence = fmt.Sprintf("过去 %d 分钟内错误级别及以上日志计数：%d（已排除 SSH 相关事件，未回显日志正文或服务名）。", window, count)
	if count == 0 {
		f.Severity = SeverityPass
		f.Summary = "指定时间窗内未发现错误级别及以上日志"
		f.Recommendation = "继续保持常规日志监测。"
		return f
	}
	f.Severity = SeverityMedium
	f.Summary = "指定时间窗内存在错误级别及以上日志"
	f.Recommendation = "在目标主机上使用只读方式排查该服务的错误日志原因。"
	return f
}

func parseStrictKV(output string) (map[string]string, bool) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil, false
	}
	kv := make(map[string]string)
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			return nil, false
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			return nil, false
		}
		if _, dup := kv[k]; dup {
			return nil, false
		}
		kv[k] = v
	}
	return kv, true
}

func isValidKernelPolicyValue(v string) bool {
	return v == "0" || v == "1" || v == "2"
}

func isValidAuthorizedKeysPath(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || len(p) > 4096 {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") {
		return false
	}
	return path.Clean(p) == p
}

func isValidNonSSHServiceUnit(unit string) bool {
	if !serviceUnitRe.MatchString(unit) || strings.Contains(unit, "..") {
		return false
	}
	lower := strings.ToLower(unit)
	if _, forbidden := sshUnitNames[lower]; forbidden {
		return false
	}
	for _, prefix := range sshUnitPrefix {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	return true
}

func normalizeLogWindowMinutes(limit int) int {
	if limit <= 0 {
		return defaultLogWindowMinutes
	}
	if limit > maxLogWindowMinutes {
		return maxLogWindowMinutes
	}
	return limit
}
