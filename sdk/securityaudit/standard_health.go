package securityaudit

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	standardHealthTimeSyncID         = "time_sync"
	standardHealthFilesystemHealthID = "filesystem_health"
	standardHealthRebootRequiredID   = "reboot_required"
)

const standardTimeSyncScript = `export LC_ALL=C

if command -v systemctl >/dev/null 2>&1; then
  systemctl_ok=0
  first_name=""
  first_state=""
  selected_name=""
  selected_state=""
  for unit in chronyd chrony systemd-timesyncd ntpd ntpsec openntpd; do
    load_state=$(systemctl show -p LoadState --value "$unit" 2>/dev/null)
    load_rc=$?
    if [ "$load_rc" -ne 0 ]; then
      continue
    fi
    systemctl_ok=1
    if [ "$load_state" != "loaded" ]; then
      continue
    fi
    state=$(systemctl is-active "$unit" 2>/dev/null) || true
    if [ -z "$state" ]; then
      state="unknown"
    fi
    if [ "$state" = "active" ]; then
      selected_name="$unit"
      selected_state="$state"
      break
    fi
    if [ -z "$first_name" ]; then
      first_name="$unit"
      first_state="$state"
    fi
  done
  if [ "$systemctl_ok" -ne 1 ]; then
    echo "SERVICE_PRESENT=unknown"
    echo "SERVICE_NAME=none"
    echo "SERVICE_STATE=unknown"
  elif [ -n "$selected_name" ]; then
    echo "SERVICE_PRESENT=yes"
    echo "SERVICE_NAME=$selected_name"
    echo "SERVICE_STATE=$selected_state"
  elif [ -n "$first_name" ]; then
    echo "SERVICE_PRESENT=yes"
    echo "SERVICE_NAME=$first_name"
    echo "SERVICE_STATE=$first_state"
  else
    echo "SERVICE_PRESENT=no"
    echo "SERVICE_NAME=none"
    echo "SERVICE_STATE=inactive"
  fi
else
  echo "SERVICE_PRESENT=unknown"
  echo "SERVICE_NAME=none"
  echo "SERVICE_STATE=unknown"
fi

if command -v chronyc >/dev/null 2>&1; then
  chrony_out=$(chronyc -n tracking 2>/dev/null) || chrony_out=""
  if [ -z "$chrony_out" ]; then
    echo "CHRONY_SYNC=unknown"
  else
    chrony_leap=$(printf '%s\n' "$chrony_out" | awk -F: '$1 ~ /^[[:space:]]*Leap status[[:space:]]*$/ { sub(/^[[:space:]]+/, "", $2); sub(/[[:space:]]+$/, "", $2); print $2; exit }')
    case "$chrony_leap" in
      "Normal")
        echo "CHRONY_SYNC=in_sync"
        ;;
      "Not synchronised"|"Not synchronized")
        echo "CHRONY_SYNC=out_of_sync"
        ;;
      *)
        echo "CHRONY_SYNC=unknown"
        ;;
    esac
  fi
else
  echo "CHRONY_SYNC=not_installed"
fi

if command -v timedatectl >/dev/null 2>&1; then
  td_sync=$(timedatectl show -p NTPSynchronized --value 2>/dev/null) || td_sync=""
  case "$td_sync" in
    yes)
      echo "TIMEDATECTL_SYNC=in_sync"
      ;;
    no)
      echo "TIMEDATECTL_SYNC=out_of_sync"
      ;;
    *)
      echo "TIMEDATECTL_SYNC=unknown"
      ;;
  esac
else
  echo "TIMEDATECTL_SYNC=not_installed"
fi

if command -v ntpq >/dev/null 2>&1; then
  if ntpq_out=$(ntpq -pn 2>/dev/null); then
    if printf '%s\n' "$ntpq_out" | grep -q '^\*'; then
      echo "NTPQ_SYNC=in_sync"
    else
      echo "NTPQ_SYNC=out_of_sync"
    fi
  else
    echo "NTPQ_SYNC=unknown"
  fi
else
  echo "NTPQ_SYNC=not_installed"
fi`

const standardFilesystemHealthScript = `export LC_ALL=C

if command -v df >/dev/null 2>&1; then
  inode_out=$(df -l -P -i 2>/dev/null)
  inode_rc=$?
  if [ "$inode_rc" -ne 0 ] || [ -z "$inode_out" ]; then
    echo "INODE_STATUS=unavailable"
  else
    parsed=$(printf '%s\n' "$inode_out" | awk '
      NR == 1 { next }
      NF < 6 { next }
      {
        pct = $5
        sub(/%$/, "", pct)
        if (pct !~ /^[0-9]+$/ || pct + 0 > 100) next
        mount = $6
        for (i = 7; i <= NF; i++) mount = mount " " $i
        if ($1 == "tmpfs" || $1 == "devtmpfs" || $1 == "udev" || $1 == "overlay" || $1 == "squashfs" || $1 == "proc" || $1 == "sysfs" || $1 == "cgroup" || $1 == "cgroup2") next
        if (mount == "/proc" || mount ~ /^\/proc\// || mount == "/sys" || mount ~ /^\/sys\// || mount == "/dev" || mount ~ /^\/dev\// || mount == "/run" || mount ~ /^\/run\// || mount == "/snap" || mount ~ /^\/snap\//) next
        count++
        print "INODE_ROW " pct " " mount
      }
      END { print "INODE_ROWS " (count + 0) }
    ' 2>/dev/null)
    awk_rc=$?
    if [ "$awk_rc" -ne 0 ] || [ -z "$parsed" ]; then
      echo "INODE_STATUS=unavailable"
    else
      echo "INODE_STATUS=ok"
      printf '%s\n' "$parsed"
    fi
  fi
else
  echo "INODE_STATUS=unavailable"
fi

if [ -r /proc/mounts ]; then
  echo "MOUNTS_STATUS=ok"
  for spec in ROOT:/ BOOT:/boot BOOT_EFI:/boot/efi VAR:/var USR:/usr TMP:/tmp HOME:/home; do
    key=${spec%%:*}
    mp=${spec#*:}
    state=$(awk -v mp="$mp" '
      $2 == mp { opts = $4; found = 1 }
      END {
        if (!found) { print "absent"; exit }
        ro = 0
        n = split(opts, parts, ",")
        for (i = 1; i <= n; i++) if (parts[i] == "ro") ro = 1
        if (ro) print "ro"; else print "rw"
      }
    ' /proc/mounts 2>/dev/null)
    case "$state" in
      rw|ro|absent) ;;
      *) state="unknown" ;;
    esac
    echo "MOUNT_${key}=${state}"
  done
else
  echo "MOUNTS_STATUS=unavailable"
fi`

const standardRebootRequiredScript = `export LC_ALL=C

if [ -e /var/run/reboot-required ] || [ -e /run/reboot-required ]; then
  if [ -r /var/run/reboot-required ] || [ -r /run/reboot-required ]; then
    echo "REBOOT_REQUIRED=yes"
    echo "REBOOT_SOURCE=debian-flag"
  else
    echo "REBOOT_REQUIRED=unknown"
    echo "REBOOT_SOURCE=debian-flag-unreadable"
  fi
elif [ -x /usr/share/update-notifier/notify-reboot-required ] && [ -x /run ]; then
  echo "REBOOT_REQUIRED=no"
  echo "REBOOT_SOURCE=debian-flag"
elif command -v needs-restarting >/dev/null 2>&1; then
  hint=$(needs-restarting -r 2>/dev/null)
  rc=$?
  case "$rc" in
    0)
      echo "REBOOT_REQUIRED=no"
      echo "REBOOT_SOURCE=needs-restarting"
      ;;
    1)
      case "$hint" in
        *"Reboot is required"*|*"Reboot required"*) echo "REBOOT_REQUIRED=yes" ;;
        *) echo "REBOOT_REQUIRED=unknown" ;;
      esac
      echo "REBOOT_SOURCE=needs-restarting"
      ;;
    *)
      echo "REBOOT_REQUIRED=unknown"
      echo "REBOOT_SOURCE=needs-restarting"
      ;;
  esac
else
  echo "REBOOT_REQUIRED=unknown"
  echo "REBOOT_SOURCE=none"
fi`

// standardHealthScript returns a standalone read-only POSIX sh fragment for a
// single standard health check. It never includes an outer sh wrapper, audit
// section markers, user input or write operations. Unknown IDs return "".
func standardHealthScript(id string) string {
	switch id {
	case standardHealthTimeSyncID:
		return standardTimeSyncScript
	case standardHealthFilesystemHealthID:
		return standardFilesystemHealthScript
	case standardHealthRebootRequiredID:
		return standardRebootRequiredScript
	default:
		return ""
	}
}

var standardHealthMountPathRegexp = regexp.MustCompile(`^/[A-Za-z0-9._/-]{0,127}$`)

var standardHealthMountKeys = []struct {
	key   string
	label string
}{
	{key: "ROOT", label: "/"},
	{key: "BOOT", label: "/boot"},
	{key: "BOOT_EFI", label: "/boot/efi"},
	{key: "VAR", label: "/var"},
	{key: "USR", label: "/usr"},
	{key: "TMP", label: "/tmp"},
	{key: "HOME", label: "/home"},
}

var standardHealthAllowedKeys = map[string]bool{
	"SERVICE_PRESENT":  true,
	"SERVICE_NAME":     true,
	"SERVICE_STATE":    true,
	"CHRONY_SYNC":      true,
	"TIMEDATECTL_SYNC": true,
	"NTPQ_SYNC":        true,
	"INODE_STATUS":     true,
	"MOUNTS_STATUS":    true,
	"MOUNT_ROOT":       true,
	"MOUNT_BOOT":       true,
	"MOUNT_BOOT_EFI":   true,
	"MOUNT_VAR":        true,
	"MOUNT_USR":        true,
	"MOUNT_TMP":        true,
	"MOUNT_HOME":       true,
	"REBOOT_REQUIRED":  true,
	"REBOOT_SOURCE":    true,
}

func parseStandardHealthKV(output string) (map[string]string, map[string]bool) {
	kv := map[string]string{}
	seen := map[string]bool{}
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if !standardHealthAllowedKeys[key] {
			continue
		}
		kv[key] = strings.TrimSpace(value)
		seen[key] = true
	}
	return kv, seen
}

func standardHealthBoolSet(values ...string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

var (
	standardTimeServiceUnits  = standardHealthBoolSet("chronyd", "chrony", "systemd-timesyncd", "ntpd", "ntpsec", "openntpd", "none")
	standardTimeServiceStates = standardHealthBoolSet("active", "inactive", "failed", "activating", "deactivating", "reloading", "unknown")
	standardTimeSyncStates    = standardHealthBoolSet("in_sync", "out_of_sync", "unknown", "not_installed")
)

func standardTimeSyncFinding(output string) Finding {
	f := Finding{
		ID:       standardHealthTimeSyncID,
		Category: CategorySystem,
		TitleKey: "security.finding.time_sync",
		Title:    "时间同步状态",
	}
	kv, seen := parseStandardHealthKV(output)
	if !seen["SERVICE_PRESENT"] && !seen["CHRONY_SYNC"] && !seen["TIMEDATECTL_SYNC"] && !seen["NTPQ_SYNC"] {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获取到可识别的时间同步服务与同步状态数据，无法完成检查。"
		f.Evidence = "时间同步服务: 未获得有效数据\n实际同步状态: 未获得有效数据"
		f.Recommendation = "确认主机具备只读的 systemctl 与时间同步工具后复检；本次不判定为通过。"
		return f
	}

	present := kv["SERVICE_PRESENT"]
	name := kv["SERVICE_NAME"]
	state := kv["SERVICE_STATE"]
	serviceKnown := false
	serviceActive := false
	serviceDesc := "无法确认"
	switch {
	case present == "yes" && standardTimeServiceUnits[name] && name != "none" && standardTimeServiceStates[state]:
		switch state {
		case "active":
			serviceKnown = true
			serviceActive = true
			serviceDesc = fmt.Sprintf("%s（运行中）", name)
		case "inactive", "failed":
			serviceKnown = true
			serviceActive = false
			serviceDesc = fmt.Sprintf("%s（%s）", name, standardTimeServiceStateLabel(state))
		default:
			serviceDesc = fmt.Sprintf("%s（%s）", name, standardTimeServiceStateLabel(state))
		}
	case present == "no" && (state == "inactive" || state == "unknown" || state == ""):
		serviceKnown = true
		serviceActive = false
		serviceDesc = "未发现受支持的时间同步服务"
	case present == "unknown":
		serviceDesc = "无法确认"
	}

	syncValues := map[string]string{}
	for _, key := range []string{"CHRONY_SYNC", "TIMEDATECTL_SYNC", "NTPQ_SYNC"} {
		value := kv[key]
		if seen[key] && standardTimeSyncStates[value] {
			syncValues[key] = value
		} else {
			syncValues[key] = "unknown"
		}
	}
	var order []string
	switch name {
	case "chronyd", "chrony":
		order = []string{"CHRONY_SYNC", "TIMEDATECTL_SYNC", "NTPQ_SYNC"}
	case "ntpd", "ntpsec", "openntpd":
		order = []string{"NTPQ_SYNC", "TIMEDATECTL_SYNC", "CHRONY_SYNC"}
	default:
		order = []string{"TIMEDATECTL_SYNC", "CHRONY_SYNC", "NTPQ_SYNC"}
	}
	syncState := "unknown"
	syncSource := "none"
	for _, key := range order {
		switch syncValues[key] {
		case "in_sync", "out_of_sync":
			syncState = syncValues[key]
			syncSource = standardTimeSyncSourceLabel(key)
		}
		if syncState != "unknown" {
			break
		}
	}
	syncKnown := syncState == "in_sync" || syncState == "out_of_sync"
	syncDesc := "无法确认"
	if syncKnown {
		if syncState == "in_sync" {
			syncDesc = fmt.Sprintf("已同步（来源: %s）", syncSource)
		} else {
			syncDesc = fmt.Sprintf("未同步（来源: %s）", syncSource)
		}
	}

	serviceRisk := serviceKnown && !serviceActive
	syncRisk := syncKnown && syncState == "out_of_sync"
	incomplete := !serviceKnown || !syncKnown

	var evLines []string
	evLines = append(evLines, "时间同步服务: "+serviceDesc)
	if serviceKnown {
		if serviceActive {
			evLines = append(evLines, "服务可用性: 运行中")
		} else {
			evLines = append(evLines, "服务可用性: 未运行")
		}
	} else {
		evLines = append(evLines, "服务可用性: 无法确认")
	}
	evLines = append(evLines, "实际同步状态: "+syncDesc)
	f.Evidence = truncateEvidence(strings.Join(evLines, "\n"), maxEvidenceRunes)

	var summaryParts []string
	switch {
	case serviceRisk:
		summaryParts = append(summaryParts, fmt.Sprintf("时间同步服务未运行（%s）", serviceDesc))
	case serviceKnown && serviceActive:
		summaryParts = append(summaryParts, fmt.Sprintf("时间同步服务运行中（%s）", name))
	default:
		summaryParts = append(summaryParts, "时间同步服务状态无法确认")
	}
	switch {
	case syncRisk:
		summaryParts = append(summaryParts, "实际同步状态为未同步")
	case syncKnown:
		summaryParts = append(summaryParts, "实际同步状态为已同步")
	default:
		summaryParts = append(summaryParts, "实际同步状态无法确认")
	}

	if serviceRisk || syncRisk {
		if serviceRisk && syncRisk {
			f.Severity = SeverityHigh
		} else {
			f.Severity = SeverityMedium
		}
		if incomplete {
			f.Status = CheckIncomplete
			summaryParts = append(summaryParts, "部分项目缺测，本次不评分")
		} else {
			f.Status = CheckChecked
		}
		f.Summary = strings.Join(summaryParts, "；") + "。"
		f.Recommendation = "检查并恢复 chronyd、systemd-timesyncd 或 ntpd 服务，核对 NTP 配置后确认实际同步状态并复检。"
		return f
	}
	if incomplete {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		summaryParts = append(summaryParts, "本次不判定为通过")
		f.Summary = strings.Join(summaryParts, "；") + "。"
		f.Recommendation = "使用具备只读权限的账号并确认 systemctl 与时间同步工具可用后复检；无法确认时不判定为通过。"
		return f
	}

	f.Status = CheckChecked
	f.Severity = SeverityPass
	f.Summary = fmt.Sprintf("时间同步服务运行中（%s），实际同步状态已同步。", name)
	f.Recommendation = "保持时间同步服务运行并定期核查实际同步状态。"
	return f
}

func standardTimeServiceStateLabel(state string) string {
	switch state {
	case "active":
		return "运行中"
	case "inactive":
		return "未运行"
	case "failed":
		return "运行失败"
	case "activating":
		return "正在启动"
	case "deactivating":
		return "正在停止"
	case "reloading":
		return "正在重载"
	default:
		return "无法确认"
	}
}

func standardTimeSyncSourceLabel(key string) string {
	switch key {
	case "CHRONY_SYNC":
		return "chrony"
	case "TIMEDATECTL_SYNC":
		return "timedatectl"
	case "NTPQ_SYNC":
		return "ntpq"
	default:
		return "unknown"
	}
}

func sanitizeHealthMountPath(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" || !standardHealthMountPathRegexp.MatchString(path) || strings.Contains(path, "..") {
		return "", false
	}
	return path, true
}

func standardFilesystemHealthFinding(output string) Finding {
	f := Finding{
		ID:       standardHealthFilesystemHealthID,
		Category: CategorySystem,
		TitleKey: "security.finding.filesystem_health",
		Title:    "文件系统健康状态",
	}
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	kv, seen := parseStandardHealthKV(normalized)
	if strings.TrimSpace(normalized) == "" {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获取到 inode 与关键挂载点数据，无法完成文件系统健康检查。"
		f.Evidence = "inode 使用率: 未获得有效数据\n关键挂载点: 未获得有效数据"
		f.Recommendation = "确认 df、awk 与 /proc/mounts 可读后复检；本次不判定为通过。"
		return f
	}

	inodeStatus := kv["INODE_STATUS"]
	inodeMeasured := false
	inodeMalformed := false
	maxPct := -1
	maxMount := ""
	rowCount := 0
	declaredRows := -1
	hasRowsField := false
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "INODE_ROW" {
			if len(fields) < 3 {
				inodeMalformed = true
				continue
			}
			pct, err := strconv.Atoi(fields[1])
			if err != nil || pct < 0 || pct > 100 {
				inodeMalformed = true
				continue
			}
			mount, ok := sanitizeHealthMountPath(strings.Join(fields[2:], " "))
			if !ok {
				inodeMalformed = true
				continue
			}
			rowCount++
			if !inodeMeasured || pct > maxPct {
				inodeMeasured = true
				maxPct = pct
				maxMount = mount
			}
			continue
		}
		if fields[0] == "INODE_ROWS" {
			if len(fields) != 2 {
				inodeMalformed = true
				continue
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil || n < 0 {
				inodeMalformed = true
				continue
			}
			hasRowsField = true
			declaredRows = n
		}
	}
	if hasRowsField && declaredRows != rowCount {
		inodeMalformed = true
	}
	if inodeStatus != "ok" && inodeStatus != "unavailable" {
		inodeMalformed = true
	}
	inodeComplete := inodeStatus == "ok" && inodeMeasured && rowCount > 0 && !inodeMalformed

	mountsComplete := kv["MOUNTS_STATUS"] == "ok"
	mountStates := map[string]string{}
	var roMounts []string
	rootRO := false
	for _, mount := range standardHealthMountKeys {
		value := kv["MOUNT_"+mount.key]
		switch value {
		case "rw", "ro", "absent":
			if mount.key == "ROOT" && value == "absent" {
				mountsComplete = false
				mountStates[mount.key] = "无法确认"
				continue
			}
			mountStates[mount.key] = value
			if value == "ro" {
				if mount.key == "ROOT" {
					rootRO = true
				}
				roMounts = append(roMounts, mount.label)
			}
		default:
			mountsComplete = false
			mountStates[mount.key] = "无法确认"
		}
	}
	if !seen["MOUNTS_STATUS"] {
		mountsComplete = false
	}

	var evLines []string
	if inodeComplete {
		evLines = append(evLines, fmt.Sprintf("inode 使用率最高: %d%%（%s，共检查 %d 个文件系统）", maxPct, maxMount, rowCount))
	} else if inodeMeasured {
		evLines = append(evLines, fmt.Sprintf("inode 使用率: 已测得最高 %d%%（%s），但其余数据不完整", maxPct, maxMount))
	} else {
		evLines = append(evLines, "inode 使用率: 未获取到有效数据")
	}
	var mountParts []string
	for _, mount := range standardHealthMountKeys {
		state := mountStates[mount.key]
		label := "无法确认"
		switch state {
		case "rw":
			label = "可读写"
		case "ro":
			label = "只读"
		case "absent":
			label = "未独立挂载"
		}
		mountParts = append(mountParts, fmt.Sprintf("%s %s", mount.label, label))
	}
	if mountsComplete || len(roMounts) > 0 {
		evLines = append(evLines, "关键挂载点: "+strings.Join(mountParts, "，"))
	} else {
		evLines = append(evLines, "关键挂载点: 无法确认")
	}
	f.Evidence = truncateEvidence(strings.Join(evLines, "\n"), maxEvidenceRunes)

	inodeRisk := inodeMeasured && maxPct >= 90
	riskSeverity := ""
	if inodeMeasured && maxPct >= 95 {
		riskSeverity = SeverityHigh
	} else if inodeRisk {
		riskSeverity = SeverityMedium
	}
	if rootRO {
		riskSeverity = SeverityHigh
	} else if len(roMounts) > 0 && riskSeverity == "" {
		riskSeverity = SeverityMedium
	}
	incomplete := !inodeComplete || !mountsComplete

	if riskSeverity != "" {
		var summaryParts []string
		if inodeRisk {
			summaryParts = append(summaryParts, fmt.Sprintf("inode 使用率过高: %d%%（%s）", maxPct, maxMount))
		}
		if rootRO {
			summaryParts = append(summaryParts, "根挂载点处于只读状态")
		}
		for _, label := range roMounts {
			if label != "/" {
				summaryParts = append(summaryParts, fmt.Sprintf("关键挂载点 %s 处于只读状态", label))
			}
		}
		if incomplete {
			f.Status = CheckIncomplete
			summaryParts = append(summaryParts, "部分数据缺测，本次不评分")
		} else {
			f.Status = CheckChecked
		}
		f.Severity = riskSeverity
		f.Summary = strings.Join(summaryParts, "；") + "。"
		var recs []string
		if inodeRisk {
			recs = append(recs, "清理占用 inode 的临时文件或小文件并排查异常目录增长")
		}
		if len(roMounts) > 0 {
			recs = append(recs, "排查内核日志与文件系统错误，在维护窗口评估修复只读挂载点")
		}
		f.Recommendation = strings.Join(recs, "；") + "后复检。"
		return f
	}
	if incomplete {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "文件系统健康数据不完整，无法确认 inode 使用率与关键挂载点状态（本次不判定为通过）。"
		f.Recommendation = "确认 df、awk 与 /proc/mounts 可读且输出完整后复检；本次不评分。"
		return f
	}

	f.Status = CheckChecked
	f.Severity = SeverityPass
	f.Summary = fmt.Sprintf("文件系统健康：inode 使用率最高 %d%%（%s），关键挂载点未发现异常只读状态；仅检查 inode 与挂载状态，不重复评估磁盘容量。", maxPct, maxMount)
	f.Recommendation = "保持定期检查 inode 使用率与关键挂载点读写状态。"
	return f
}

var (
	standardRebootRequiredStates = standardHealthBoolSet("yes", "no", "unknown")
	standardRebootSources        = standardHealthBoolSet("debian-flag", "needs-restarting", "debian-flag-unreadable", "none")
)

func standardRebootTrustedSource(source string) bool {
	return source == "debian-flag" || source == "needs-restarting"
}

func standardRebootSourceLabel(source string) string {
	switch source {
	case "debian-flag":
		return "发行版重启标记文件"
	case "needs-restarting":
		return "needs-restarting 只读判据"
	case "debian-flag-unreadable":
		return "发行版重启标记文件不可读"
	case "none":
		return "无可用可信判据"
	default:
		return "无法确认"
	}
}

func standardRebootRequiredFinding(output string) Finding {
	f := Finding{
		ID:       standardHealthRebootRequiredID,
		Category: CategorySystem,
		TitleKey: "security.finding.reboot_required",
		Title:    "待重启状态",
	}
	kv, seen := parseStandardHealthKV(output)
	required := kv["REBOOT_REQUIRED"]
	source := kv["REBOOT_SOURCE"]
	if !seen["REBOOT_REQUIRED"] || !seen["REBOOT_SOURCE"] || !standardRebootRequiredStates[required] || !standardRebootSources[source] {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获得可识别的重启状态判据，无法确认是否需要重启（不以已安装内核包推断）。"
		f.Evidence = "重启状态: 未获得有效数据\n判据来源: 无法确认"
		f.Recommendation = "确认发行版重启提示文件或只读判据工具可用后复检；无法确认时不判定为通过。"
		return f
	}
	if required == "unknown" || !standardRebootTrustedSource(source) {
		f.Status = CheckIncomplete
		f.Severity = SeverityInfo
		f.Summary = "未获得可信的重启判据，无法确认是否需要重启（不以已安装内核包推断）。"
		f.Evidence = "重启状态: 无法确认\n判据来源: " + standardRebootSourceLabel(source)
		f.Recommendation = "如需精确判断，请在对应发行版确认可信重启提示或只读判据可用后复检；当前不判定为通过。"
		return f
	}

	f.Status = CheckChecked
	f.Evidence = fmt.Sprintf("重启状态: %s\n判据来源: %s", map[bool]string{true: "需要重启", false: "无需重启"}[required == "yes"], standardRebootSourceLabel(source))
	if required == "yes" {
		f.Severity = SeverityLow
		f.Summary = "可信重启判据显示系统需要重启以完成更新或内核生效。"
		f.Recommendation = "在维护窗口安排重启，确认业务恢复后复检。"
		return f
	}
	f.Severity = SeverityPass
	f.Summary = "可信重启判据显示当前无需重启。"
	f.Recommendation = "保持定期检查系统更新后的重启提示。"
	return f
}

// standardHealthFinding converts one standard health check output into a
// single sanitized Finding. Missing, unreadable or unrecognized data yields
// CheckIncomplete and never a pass; confirmed partial risks are retained.
func standardHealthFinding(id, output string) Finding {
	switch id {
	case standardHealthTimeSyncID:
		return standardTimeSyncFinding(output)
	case standardHealthFilesystemHealthID:
		return standardFilesystemHealthFinding(output)
	case standardHealthRebootRequiredID:
		return standardRebootRequiredFinding(output)
	default:
		return Finding{
			ID:             id,
			Category:       CategorySystem,
			Title:          "未知健康检查项",
			Status:         CheckIncomplete,
			Severity:       SeverityInfo,
			Summary:        "不支持的健康检查项，无法完成检查。",
			Evidence:       "未识别的检查项 ID。",
			Recommendation: "仅支持 time_sync、filesystem_health、reboot_required 三项只读健康检查。",
		}
	}
}
