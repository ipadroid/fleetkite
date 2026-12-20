package securityaudit

import (
	"fmt"
	"strconv"
	"strings"
)

const sshConfigScopeNote = "配置文本范围: 仅读取 /etc/ssh/sshd_config 与 /etc/ssh/sshd_config.d/*.conf 的静态文本；未验证 sshd -T、Include/Match 及实际登录上下文下的生效配置。"

func sshJournalFailureReason(status, rc string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	rc = strings.TrimSpace(rc)
	reason := "journalctl 查询未成功"
	switch status {
	case "timeout":
		reason = "journalctl 查询超时"
	case "timeout_unavailable":
		reason = "journalctl 查询超时控制不可用"
	case "unavailable":
		reason = "journalctl 不可用或无权限"
	case "not_installed":
		reason = "未安装 journalctl"
	case "error":
		reason = "journalctl 查询失败"
	default:
		if status == "" {
			reason = "journalctl 查询失败"
		}
	}
	if reason == "journalctl 查询未成功" {
		reason = "journalctl 状态异常 (" + status + ")"
	}
	if rc == "124" || rc == "137" {
		if !strings.Contains(reason, "超时") {
			reason = "journalctl 查询超时"
		}
	}
	if rc != "" {
		reason += "（退出码 " + rc + "）"
	}
	return reason
}

func sshBruteforceScope(source, sample, window string) (string, bool) {
	source = strings.TrimSpace(source)
	rawWindow := strings.ToLower(strings.TrimSpace(window))
	rawSample := strings.ToLower(strings.TrimSpace(sample))
	isJournalSource := source == "journalctl" || strings.HasPrefix(strings.ToLower(source), "journalctl")
	combined := rawWindow
	if combined == "" {
		combined = rawSample
	}
	if strings.Contains(combined, "tail") || (source != "" && !isJournalSource) {
		limit := 5000
		if n := sshAuditFirstInt(combined); n > 0 {
			limit = n
		} else if n := sshAuditFirstInt(rawSample); n > 0 {
			limit = n
		}
		return fmt.Sprintf("最近最多 %d 行文件尾抽样（非完整 24 小时）", limit), true
	}
	if isJournalSource {
		return "journalctl 最近 24 小时查询（--since 24 hours ago）", false
	}
	if combined != "" {
		return "采集标记: " + combined, false
	}
	return "未知范围", false
}

func sshAuditFirstInt(s string) int {
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if n, err := strconv.Atoi(s[start:i]); err == nil {
				return n
			}
			start = -1
		}
	}
	if start >= 0 {
		if n, err := strconv.Atoi(s[start:]); err == nil {
			return n
		}
	}
	return 0
}
