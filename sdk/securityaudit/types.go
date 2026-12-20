package securityaudit

import "time"

// 风险等级常量，按严重度从高到低排序。
const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
	SeverityInfo   = "info"
	SeverityPass   = "pass"
)

// 体检分类常量。
const (
	CategorySSH      = "ssh"
	CategoryNetwork  = "network"
	CategoryAccess   = "access"
	CategorySystem   = "system"
	CategoryCustom   = "custom"
	CategoryPlaybook = "playbook"
)

// 体检报告来源类型常量。
const (
	SourceTypeBuiltin   = "builtin"
	SourceTypePlaybook  = "playbook"
	SourceTypeAuditPlan = "audit_plan"
)

// 8 项固定基线检查 ID。
const (
	FindingSSHConfig          = "ssh_config"
	FindingSSHBruteforce      = "ssh_bruteforce"
	FindingExposedPorts       = "exposed_ports"
	FindingFirewallFail2ban   = "firewall_fail2ban"
	FindingPrivilegedAccounts = "privileged_accounts"
	FindingPersistenceCheck   = "persistence_check"
	FindingSystemHealth       = "system_health"
	FindingPendingUpdates     = "pending_updates"
)

// 支持的可控防锁死加固模板 ID。
const (
	TemplateHardenSSH       = "harden_ssh"
	TemplateEnableFirewall  = "enable_firewall"
	TemplateInstallFail2ban = "install_fail2ban"
)

// 主机状态与总体状态常量。
const (
	HostStatusScanned     = "scanned"
	HostStatusUnreachable = "unreachable"
	HostStatusError       = "error"

	ReportStatusCompleted = "completed"
	ReportStatusPartial   = "partial"
	ReportStatusFailed    = "failed"

	GradeExcellent   = "excellent"
	GradeGood        = "good"
	GradeWarning     = "warning"
	GradeCritical    = "critical"
	GradeUnreachable = "unreachable"
)

// Check status is independent of severity. An empty status denotes a legacy finding.
const (
	CheckChecked    = "checked"
	CheckIncomplete = "incomplete"
	CheckDisabled   = "disabled"
)

// Finding 表示单个基线检查项的诊断结果（严格脱敏）。
type Finding struct {
	CheckID             string `json:"check_id,omitempty"`
	Dimension           string `json:"dimension,omitempty"`
	Status              string `json:"status,omitempty"`
	ID                  string `json:"id"`
	Category            string `json:"category"`
	Severity            string `json:"severity"`
	TitleKey            string `json:"title_key"`
	Title               string `json:"title"`
	Summary             string `json:"summary"`
	Evidence            string `json:"evidence"`
	Recommendation      string `json:"recommendation"`
	RemediationTemplate string `json:"remediation_template,omitempty"`
}

// HostMeta 表示待扫描目标主机的基础元数据。
type HostMeta struct {
	HostID int64  `json:"host_id"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	User   string `json:"user"`
}

// HostReport 表示单台主机的安全体检评分与检查项明细。
type HostReport struct {
	SecurityScore    *int      `json:"security_score,omitempty"`
	HealthScore      *int      `json:"health_score,omitempty"`
	ScoreVersion     string    `json:"score_version,omitempty"`
	ScoreUnavailable bool      `json:"score_unavailable,omitempty"`
	CompletedChecks  int       `json:"completed_checks,omitempty"`
	ApplicableChecks int       `json:"applicable_checks,omitempty"`
	HostID           int64     `json:"host_id"`
	Name             string    `json:"name"`
	IP               string    `json:"ip"`
	Port             int       `json:"port"`
	User             string    `json:"user"`
	Status           string    `json:"status"`
	Error            string    `json:"error,omitempty"`
	OS               string    `json:"os,omitempty"`
	Hostname         string    `json:"hostname,omitempty"`
	Score            int       `json:"score"`
	Grade            string    `json:"grade"`
	HighCount        int       `json:"high_count"`
	MediumCount      int       `json:"medium_count"`
	LowCount         int       `json:"low_count"`
	InfoCount        int       `json:"info_count"`
	PassCount        int       `json:"pass_count"`
	Findings         []Finding `json:"findings"`
}

// Report 表示一次安全体检的完整汇总报告。
type Report struct {
	ScoreUnavailable  bool              `json:"score_unavailable,omitempty"`
	ScoredHosts       int               `json:"scored_hosts,omitempty"`
	ID                int64             `json:"id"`
	TriggerSource     string            `json:"trigger_source"`
	SourceType        string            `json:"source_type,omitempty"`
	PlaybookID        int64             `json:"playbook_id,omitempty"`
	PlaybookName      string            `json:"playbook_name,omitempty"`
	AuditProtocol     int               `json:"audit_protocol,omitempty"`
	PlanSHA256        string            `json:"plan_sha256,omitempty"`
	PluginDigests     map[string]string `json:"plugin_digests,omitempty"`
	ReleaseID         int64             `json:"release_id,omitempty"`
	ReleaseDigest     string            `json:"release_digest,omitempty"`
	Comparison        *AuditComparison  `json:"comparison,omitempty"`
	ScheduledTaskID   int64             `json:"scheduled_task_id,omitempty"`
	ScheduledTaskName string            `json:"scheduled_task_name,omitempty"`
	TargetSummary     string            `json:"target_summary"`
	StartedAt         time.Time         `json:"started_at"`
	EndedAt           time.Time         `json:"ended_at"`
	DurationMS        int64             `json:"duration_ms"`
	Status            string            `json:"status"`
	TotalHosts        int               `json:"total_hosts"`
	ScannedHosts      int               `json:"scanned_hosts"`
	UnreachableHosts  int               `json:"unreachable_hosts"`
	AverageScore      int               `json:"average_score"`
	HighCount         int               `json:"high_count"`
	MediumCount       int               `json:"medium_count"`
	LowCount          int               `json:"low_count"`
	InfoCount         int               `json:"info_count"`
	PassCount         int               `json:"pass_count"`
	TopRisks          []string          `json:"top_risks"`
	Hosts             []HostReport      `json:"hosts"`
}

// RemediationHost 表示生成加固剧本时所需的目标主机信息。
type RemediationHost struct {
	HostID int64  `json:"host_id"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	User   string `json:"user"`
}

// Progress 表示安全体检过程中向前端推送的实时进度。
type Progress struct {
	TotalHosts   int    `json:"total_hosts"`
	ScannedHosts int    `json:"scanned_hosts"`
	CurrentHost  string `json:"current_host"`
	HostID       int64  `json:"host_id"`
	Status       string `json:"status"`
}

// AuditComparison 表示同一方案版本口径下与上次体检的对比结果。
// 只保留资产、检查 ID 和变化状态，不包含证据、摘要或建议。
type AuditComparison struct {
	PreviousID int64         `json:"previous_id"`
	Changes    []AuditChange `json:"changes"`
}

// AuditChange 表示单个资产上稳定检查 ID 的变化。
type AuditChange struct {
	HostID int64  `json:"host_id"`
	ID     string `json:"id"`
	State  string `json:"state"`
}
