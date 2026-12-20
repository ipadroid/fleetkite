package sdk

import (
	"fmt"
	"slices"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"gopkg.in/yaml.v3"
)

const auditPlanHealthTaskID = "host_health"

type auditPlanTemplateDocument struct {
	Plays []auditPlanTemplatePlay `yaml:"plays"`
}

type auditPlanTemplatePlay struct {
	Name        string                  `yaml:"name"`
	Hosts       string                  `yaml:"hosts"`
	GatherFacts bool                    `yaml:"gather_facts"`
	Tasks       []auditPlanTemplateTask `yaml:"tasks"`
}

type auditPlanTemplateTask struct {
	Name  string                    `yaml:"name"`
	Type  string                    `yaml:"type"`
	Args  map[string]any            `yaml:"args"`
	Audit auditPlanTemplateMetadata `yaml:"audit"`
}

type auditPlanTemplateMetadata struct {
	ID      string `yaml:"id"`
	Enabled bool   `yaml:"enabled"`
}

var baselineCatalogue = []struct{ id, zh, en string }{
	{"ssh_config", "SSH 配置", "SSH configuration"},
	{"ssh_bruteforce", "登录异常", "SSH login failures"},
	{"exposed_ports", "全网卡监听", "Wildcard listeners"},
	{"firewall_fail2ban", "防火墙与 Fail2ban", "Firewall and Fail2ban"},
	{"privileged_accounts", "特权账号", "Privileged accounts"},
	{"persistence_check", "计划任务与进程", "Cron and processes"},
	{"system_health", "系统资源", "System resources"},
	{"pending_updates", "待装更新", "Pending updates"},
	{"file_permissions", "文件权限", "File permissions"},
	{"account_policy", "账号策略", "Account policy"},
	{"os_lifecycle", "系统支持周期", "OS lifecycle"},
	{"time_sync", "时间同步", "Time synchronization"},
	{"mandatory_access", "强制访问控制", "Mandatory access control"},
	{"audit_logging", "审计与日志", "Audit and logging"},
	{"filesystem_health", "文件系统", "Filesystem health"},
	{"reboot_required", "重启提示", "Reboot required"},
	{"certificate_expiry", "证书有效期", "Certificate expiry"},
	{"container_policy", "容器运行策略", "Container policy"},
	{"critical_services", "关键服务", "Critical service"},
	{"backup_freshness", "备份时效", "Backup freshness"},
	{"kernel_policy", "内核配置", "Kernel policy"},
	{"startup_drift", "启动项变化", "Startup drift"},
	{"log_anomalies", "服务日志异常", "Service log errors"},
	{"ssh_authorization_drift", "SSH 授权变化", "SSH authorization drift"},
}

func auditPlanTemplate(policy securityaudit.AuditPolicy, english bool) (string, error) {
	return baselineTemplate(policy, english, "resources")
}

func (a *FleetKite) NewAuditBaseline(english bool, kind string) (string, error) {
	policy, err := a.store.GetSecurityAuditPolicy()
	if err != nil {
		return "", err
	}
	return baselineTemplate(policy, english, kind)
}

func baselineTemplate(policy securityaudit.AuditPolicy, english bool, kind string) (string, error) {
	p, err := securityaudit.NormalizeAuditPolicy(policy)
	if err != nil {
		return "", err
	}
	label := func(zh, en string) string {
		if english {
			return en
		}
		return zh
	}
	play := auditPlanTemplatePlay{Hosts: "all"}
	switch kind {
	case "resources":
		play.Name = label("系统健康体检", "System health audit")
	case "quick":
		play.Name = label("快速体检", "Quick audit")
	case "production":
		play.Name = label("生产体检", "Production audit")
	case "standard":
		play.Name = label("标准体检", "Standard audit")
	default:
		return "", fmt.Errorf("unknown audit baseline")
	}
	for _, item := range baselineCatalogue {
		production := auditplan.IsProductionCheck(item.id)
		if production && kind != "production" {
			continue
		}
		if kind == "resources" && item.id != "system_health" || kind == "quick" && !slices.Contains(securityaudit.BuiltinCheckIDs(), item.id) {
			continue
		}
		id := item.id
		args := map[string]any{"check": id}
		switch id {
		case "system_health":
			args["disk_medium_percent"], args["disk_high_percent"] = p.DiskMediumPercent, p.DiskHighPercent
			args["mem_medium_percent"], args["mem_high_percent"] = p.MemMediumPercent, p.MemHighPercent
			if kind == "resources" {
				id = auditPlanHealthTaskID
			}
		case "ssh_bruteforce":
			args["ssh_bruteforce_medium"], args["ssh_bruteforce_high"] = p.SSHBruteforceMedium, p.SSHBruteforceHigh
		case "exposed_ports":
			args["allowed_ports"], args["exposed_ports_medium_count"] = p.AllowedPorts, p.ExposedPortsMediumCount
		case "persistence_check":
			args["high_cpu_percent"] = p.HighCPUPercent
		}
		play.Tasks = append(play.Tasks, auditPlanTemplateTask{Name: label(item.zh, item.en), Type: "audit_check", Args: args, Audit: auditPlanTemplateMetadata{ID: id, Enabled: !production && !slices.Contains(p.DisabledChecks, item.id)}})
	}
	out, err := yaml.Marshal(auditPlanTemplateDocument{Plays: []auditPlanTemplatePlay{play}})
	return string(out), err
}
