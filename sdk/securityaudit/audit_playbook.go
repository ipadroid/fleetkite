package securityaudit

import (
	"errors"
	"fmt"
	"strings"
)

// BuildAuditPlaybook 基于当前基线规则与目标主机生成可编辑的标准 FleetKite YAML 巡检剧本。
func BuildAuditPlaybook(hosts []RemediationHost, policy AuditPolicy) (string, string, error) {
	norm, err := NormalizeAuditPolicy(policy)
	if err != nil {
		return "", "", err
	}

	disabled := make(map[string]bool, len(norm.DisabledChecks))
	for _, id := range norm.DisabledChecks {
		disabled[id] = true
	}

	var enabled []auditCheckSnippet
	for _, item := range builtinAuditSnippets {
		if !disabled[item.id] {
			enabled = append(enabled, item)
		}
	}
	if len(enabled) == 0 {
		return "", "", errors.New("当前基线规则已跳过全部 8 项内置检查，请至少保留一项或先调整基线规则")
	}

	hostSelector := buildHostSelector(hosts)
	var b strings.Builder
	b.WriteString("# FleetKite 自定义安全巡检剧本（只读基线采集）\n")
	b.WriteString("# 说明：在「安全体检」选择该剧本执行时，FleetKite 会自动解析 ===FK_AUDIT:...=== 与 ===FK_AUDIT_CUSTOM:...=== 分段并生成评分报告。\n")
	b.WriteString("gather_facts: false\n")
	b.WriteString("plays:\n")
	b.WriteString("  - name: 安全基线只读巡检\n")
	b.WriteString(fmt.Sprintf("    hosts: %q\n", hostSelector))
	b.WriteString("    gather_facts: false\n")
	b.WriteString("    tasks:\n")

	writeShellTask(&b, "采集主机基础信息 (meta)", auditMetaSnippet)
	for _, item := range enabled {
		writeShellTask(&b, item.taskName, item.script)
	}

	b.WriteString(`      # --- 自定义巡检检查项示例（取消下方注释并按需修改即可纳入评分、Top 风险与 HTML 报告） ---
      # 协议格式：===FK_AUDIT_CUSTOM:<severity>|<标题>=== 或 ===FK_AUDIT_CUSTOM:<id>|<severity>|<标题>===
      # 支持等级：high / medium / low / info / pass；可选正文行前缀 SUMMARY: 与 RECOMMENDATION:
      # - name: 自定义检查示例：检查 Nginx 服务状态
      #   type: shell
      #   changed_when: "false"
      #   ignore_errors: true
      #   args:
      #     command: |
      #       if systemctl is-active nginx >/dev/null 2>&1; then
      #         echo "===FK_AUDIT_CUSTOM:pass|Nginx 服务运行状态==="
      #         echo "SUMMARY: Nginx 服务运行正常。"
      #       else
      #         echo "===FK_AUDIT_CUSTOM:medium|Nginx 服务运行状态==="
      #         echo "SUMMARY: Nginx 服务未处于运行状态。"
      #         echo "RECOMMENDATION: 登录主机排查 nginx 服务日志并确认是否需要启动。"
      #       fi
      #       systemctl status nginx --no-pager 2>&1 | head -n 10 || true
`)

	return "自定义安全巡检剧本", b.String(), nil
}

func writeShellTask(b *strings.Builder, name, script string) {
	b.WriteString(fmt.Sprintf("      - name: %q\n", name))
	b.WriteString("        type: shell\n")
	b.WriteString("        changed_when: \"false\"\n")
	b.WriteString("        ignore_errors: true\n")
	b.WriteString("        args:\n")
	b.WriteString("          command: |\n")
	for _, line := range strings.Split(strings.TrimSpace(script), "\n") {
		if line == "" {
			b.WriteString("\n")
		} else {
			b.WriteString("            " + line + "\n")
		}
	}
}
