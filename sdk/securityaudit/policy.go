package securityaudit

import (
	"fmt"
	"slices"
	"strings"
)

const maxAllowedPorts = 128

// AuditPolicy 定义安全体检基线规则配置（跳过项、端口白名单与各项风险阈值）。
type AuditPolicy struct {
	DisabledChecks          []string `json:"disabled_checks"`
	AllowedPorts            []int    `json:"allowed_ports"`
	SSHBruteforceHigh       int      `json:"ssh_bruteforce_high"`
	SSHBruteforceMedium     int      `json:"ssh_bruteforce_medium"`
	DiskHighPercent         int      `json:"disk_high_percent"`
	DiskMediumPercent       int      `json:"disk_medium_percent"`
	MemHighPercent          int      `json:"mem_high_percent"`
	MemMediumPercent        int      `json:"mem_medium_percent"`
	HighCPUPercent          int      `json:"high_cpu_percent"`
	ExposedPortsMediumCount int      `json:"exposed_ports_medium_count"`
}

// BuiltinCheckIDs 返回所有 8 项内置基线检查 ID（按默认展示顺序排列）。
func BuiltinCheckIDs() []string {
	return []string{
		FindingSSHConfig,
		FindingSSHBruteforce,
		FindingExposedPorts,
		FindingFirewallFail2ban,
		FindingPrivilegedAccounts,
		FindingPersistenceCheck,
		FindingSystemHealth,
		FindingPendingUpdates,
	}
}

func isValidBuiltinCheckID(id string) bool {
	return slices.Contains(BuiltinCheckIDs(), id)
}

// DefaultAuditPolicy 返回默认的安全体检基线规则配置。
func DefaultAuditPolicy() AuditPolicy {
	return AuditPolicy{
		DisabledChecks:          []string{},
		AllowedPorts:            []int{},
		SSHBruteforceHigh:       200,
		SSHBruteforceMedium:     20,
		DiskHighPercent:         90,
		DiskMediumPercent:       80,
		MemHighPercent:          95,
		MemMediumPercent:        85,
		HighCPUPercent:          85,
		ExposedPortsMediumCount: 8,
	}
}

// NormalizeAuditPolicy 校验并规范化安全体检基线规则配置（零值回填默认值）。
func NormalizeAuditPolicy(p AuditPolicy) (AuditPolicy, error) {
	def := DefaultAuditPolicy()

	out := AuditPolicy{
		DisabledChecks:          []string{},
		AllowedPorts:            []int{},
		SSHBruteforceHigh:       p.SSHBruteforceHigh,
		SSHBruteforceMedium:     p.SSHBruteforceMedium,
		DiskHighPercent:         p.DiskHighPercent,
		DiskMediumPercent:       p.DiskMediumPercent,
		MemHighPercent:          p.MemHighPercent,
		MemMediumPercent:        p.MemMediumPercent,
		HighCPUPercent:          p.HighCPUPercent,
		ExposedPortsMediumCount: p.ExposedPortsMediumCount,
	}

	if out.SSHBruteforceHigh == 0 {
		out.SSHBruteforceHigh = def.SSHBruteforceHigh
	}
	if out.SSHBruteforceMedium == 0 {
		out.SSHBruteforceMedium = def.SSHBruteforceMedium
	}
	if out.DiskHighPercent == 0 {
		out.DiskHighPercent = def.DiskHighPercent
	}
	if out.DiskMediumPercent == 0 {
		out.DiskMediumPercent = def.DiskMediumPercent
	}
	if out.MemHighPercent == 0 {
		out.MemHighPercent = def.MemHighPercent
	}
	if out.MemMediumPercent == 0 {
		out.MemMediumPercent = def.MemMediumPercent
	}
	if out.HighCPUPercent == 0 {
		out.HighCPUPercent = def.HighCPUPercent
	}
	if out.ExposedPortsMediumCount == 0 {
		out.ExposedPortsMediumCount = def.ExposedPortsMediumCount
	}

	// 去重并排序 DisabledChecks，校验均为合法内置检查项 ID。
	seenChecks := make(map[string]bool, len(p.DisabledChecks))
	for _, rawID := range p.DisabledChecks {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if !isValidBuiltinCheckID(id) {
			return AuditPolicy{}, fmt.Errorf("不支持的内置检查项 ID: %q", id)
		}
		if !seenChecks[id] {
			seenChecks[id] = true
			out.DisabledChecks = append(out.DisabledChecks, id)
		}
	}
	slices.Sort(out.DisabledChecks)

	// 去重并排序 AllowedPorts，限制范围 1..65535 且不超过 128 个。
	seenPorts := make(map[int]bool, len(p.AllowedPorts))
	for _, port := range p.AllowedPorts {
		if port < 1 || port > 65535 {
			return AuditPolicy{}, fmt.Errorf("白名单端口 %d 超出有效范围 (1-65535)", port)
		}
		if !seenPorts[port] {
			seenPorts[port] = true
			out.AllowedPorts = append(out.AllowedPorts, port)
		}
	}
	if len(out.AllowedPorts) > maxAllowedPorts {
		return AuditPolicy{}, fmt.Errorf("白名单端口数量不能超过 %d 个", maxAllowedPorts)
	}
	slices.Sort(out.AllowedPorts)

	// 校验各类数值阈值区间及高低危关系。
	if out.SSHBruteforceMedium < 1 {
		return AuditPolicy{}, fmt.Errorf("SSH 暴力破解中危阈值必须大于等于 1")
	}
	if out.SSHBruteforceHigh <= out.SSHBruteforceMedium {
		return AuditPolicy{}, fmt.Errorf("SSH 暴力破解高危阈值 (%d) 必须大于中危阈值 (%d)", out.SSHBruteforceHigh, out.SSHBruteforceMedium)
	}
	if out.DiskMediumPercent < 1 || out.DiskMediumPercent > 100 || out.DiskHighPercent < 1 || out.DiskHighPercent > 100 {
		return AuditPolicy{}, fmt.Errorf("磁盘使用率阈值必须在 1-100 之间")
	}
	if out.DiskHighPercent <= out.DiskMediumPercent {
		return AuditPolicy{}, fmt.Errorf("磁盘高危阈值 (%d%%) 必须大于中危阈值 (%d%%)", out.DiskHighPercent, out.DiskMediumPercent)
	}
	if out.MemMediumPercent < 1 || out.MemMediumPercent > 100 || out.MemHighPercent < 1 || out.MemHighPercent > 100 {
		return AuditPolicy{}, fmt.Errorf("内存使用率阈值必须在 1-100 之间")
	}
	if out.MemHighPercent <= out.MemMediumPercent {
		return AuditPolicy{}, fmt.Errorf("内存高危阈值 (%d%%) 必须大于中危阈值 (%d%%)", out.MemHighPercent, out.MemMediumPercent)
	}
	if out.HighCPUPercent < 1 || out.HighCPUPercent > 100 {
		return AuditPolicy{}, fmt.Errorf("高 CPU 进程阈值必须在 1-100 之间")
	}
	if out.ExposedPortsMediumCount < 1 {
		return AuditPolicy{}, fmt.Errorf("全网卡监听端口数阈值必须大于等于 1")
	}

	return out, nil
}
