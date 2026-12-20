import { BUILTIN_CHECK_IDS } from './auditPlanDraft';
import type { BuiltinCheckId } from './auditPlanDraft';

// Bilingual display metadata for the built-in audit_check catalog. Parameter
// schemas and serialization live in auditPlanDraft.ts; this file only describes
// how the checks are grouped and presented in the visual editor.

export interface AuditCatalogText {
  zh: string;
  en: string;
}

export type BuiltinCheckCategoryId =
  | 'identity_access'
  | 'network_protection'
  | 'files_system'
  | 'patch_version'
  | 'audit_anomaly'
  | 'runtime_health'
  | 'app_business';

export interface BuiltinCheckCategory {
  id: BuiltinCheckCategoryId;
  label: AuditCatalogText;
}

export interface BuiltinCheckMeta {
  id: BuiltinCheckId;
  category: BuiltinCheckCategoryId;
  label: AuditCatalogText;
  defaultName: AuditCatalogText;
  description: AuditCatalogText;
}

export const BUILTIN_CHECK_CATEGORIES: readonly BuiltinCheckCategory[] = [
  { id: 'identity_access', label: { zh: '身份与访问', en: 'Identity and access' } },
  { id: 'network_protection', label: { zh: '网络与防护', en: 'Network and protection' } },
  { id: 'files_system', label: { zh: '文件与系统', en: 'Files and system' } },
  { id: 'patch_version', label: { zh: '补丁与版本', en: 'Patches and versions' } },
  { id: 'audit_anomaly', label: { zh: '审计与异常', en: 'Auditing and anomalies' } },
  { id: 'runtime_health', label: { zh: '运行健康', en: 'Runtime health' } },
  { id: 'app_business', label: { zh: '应用与业务', en: 'Applications and services' } },
];

const BUILTIN_CHECK_META_BY_ID: Record<BuiltinCheckId, BuiltinCheckMeta> = {
  ssh_config: {
    id: 'ssh_config',
    category: 'network_protection',
    label: { zh: 'SSH 配置检查', en: 'SSH configuration' },
    defaultName: { zh: 'SSH 配置检查', en: 'SSH configuration' },
    description: {
      zh: '区分配置文本、登录上下文中的有效配置与无法确认项，不凭单个开关断言认证方式。',
      en: 'Distinguishes configuration text, effective login-context settings and unknown items; authentication is not inferred from a single toggle.',
    },
  },
  ssh_bruteforce: {
    id: 'ssh_bruteforce',
    category: 'network_protection',
    label: { zh: 'SSH 暴力破解与异常登录', en: 'SSH brute force and anomalous logins' },
    defaultName: { zh: 'SSH 暴力破解与异常登录', en: 'SSH brute force and anomalous logins' },
    description: {
      zh: '标注来源、真实时间窗与截断，不把抽样日志当作完整统计，读取失败不记为零。',
      en: 'Reports source, real time window and truncation; sampled logs are not treated as complete and read failures are not zero-filled.',
    },
  },
  exposed_ports: {
    id: 'exposed_ports',
    category: 'network_protection',
    label: { zh: '暴露端口检查', en: 'Exposed ports' },
    defaultName: { zh: '暴露端口检查', en: 'Exposed ports' },
    description: {
      zh: '对照 ss 与 netstat 的同一监听结果，区分本地监听与公网可达，并保留端口白名单。',
      en: 'Reconciles the same listeners from ss and netstat, distinguishes local binds from public reachability and honors the port allowlist.',
    },
  },
  firewall_fail2ban: {
    id: 'firewall_fail2ban',
    category: 'network_protection',
    label: { zh: '防火墙与 Fail2ban', en: 'Firewall and Fail2ban' },
    defaultName: { zh: '防火墙与 Fail2ban', en: 'Firewall and Fail2ban' },
    description: {
      zh: '未知与关闭分开呈现，服务状态与有效防护策略分别确认。',
      en: 'Separates unknown from disabled and checks service state separately from effective protection policy.',
    },
  },
  privileged_accounts: {
    id: 'privileged_accounts',
    category: 'identity_access',
    label: { zh: '高权限账号检查', en: 'Privileged accounts' },
    defaultName: { zh: '高权限账号检查', en: 'Privileged accounts' },
    description: {
      zh: '区分本地 UID 0 与当前账号权限的检查范围，隐藏授权原文。',
      en: 'Distinguishes local UID 0 from the current account privilege scope and hides raw authorization entries.',
    },
  },
  persistence_check: {
    id: 'persistence_check',
    category: 'audit_anomaly',
    label: { zh: '计划任务与进程检查', en: 'Scheduled tasks and processes' },
    defaultName: { zh: '计划任务与进程检查', en: 'Scheduled tasks and processes' },
    description: {
      zh: '分开呈现定时任务与进程资源异常，不因空输出通过，高 CPU 不单独判定入侵。',
      en: 'Separates scheduled tasks from abnormal process resource usage, never passes on empty output and does not treat high CPU alone as compromise.',
    },
  },
  system_health: {
    id: 'system_health',
    category: 'runtime_health',
    label: { zh: '系统资源检查', en: 'System health check' },
    defaultName: { zh: '系统资源', en: 'System resources' },
    description: {
      zh: '分别校验容量、内存与负载数据的有效性，缺测不补零，已确认异常保留。',
      en: 'Validates capacity, memory and load data separately; missing samples are never zero-filled and confirmed anomalies are kept.',
    },
  },
  pending_updates: {
    id: 'pending_updates',
    category: 'patch_version',
    label: { zh: '待安装更新检查', en: 'Pending updates' },
    defaultName: { zh: '待安装更新检查', en: 'Pending updates' },
    description: {
      zh: '分别确认常规更新与安全更新，识别失败、过期及无法辨识的缓存，不主动刷新。',
      en: 'Checks regular and security updates separately, identifies failed, stale or unreadable caches and never refreshes them.',
    },
  },
  file_permissions: {
    id: 'file_permissions',
    category: 'files_system',
    label: { zh: '文件与目录权限检查', en: 'File and directory permissions' },
    defaultName: { zh: '文件与目录权限检查', en: 'File and directory permissions' },
    description: {
      zh: '核对指定系统配置和密钥目录的属主与权限，仅采集元数据。',
      en: 'Checks ownership and permissions of selected system configuration and key directories using metadata only.',
    },
  },
  account_policy: {
    id: 'account_policy',
    category: 'identity_access',
    label: { zh: '账号策略检查', en: 'Account policy' },
    defaultName: { zh: '账号策略检查', en: 'Account policy' },
    description: {
      zh: '检查账号锁定、有效期与交互登录策略，禁止采集口令及哈希。',
      en: 'Inspects account lockout, expiry and interactive login policy without collecting passwords or hashes.',
    },
  },
  os_lifecycle: {
    id: 'os_lifecycle',
    category: 'patch_version',
    label: { zh: '系统支持周期检查', en: 'OS lifecycle' },
    defaultName: { zh: '系统支持周期检查', en: 'OS lifecycle' },
    description: {
      zh: '使用带来源、版本和有效期的离线支持周期数据，未知发行版或数据过期时不推断。',
      en: 'Uses offline lifecycle data with source, version and expiry; makes no inference for unknown distributions or stale data.',
    },
  },
  time_sync: {
    id: 'time_sync',
    category: 'runtime_health',
    label: { zh: '时间同步检查', en: 'Time synchronization' },
    defaultName: { zh: '时间同步检查', en: 'Time synchronization' },
    description: {
      zh: '分别展示时间同步服务的可用性与实际同步状态。',
      en: 'Shows time synchronization service availability separately from actual synchronization state.',
    },
  },
  mandatory_access: {
    id: 'mandatory_access',
    category: 'identity_access',
    label: { zh: '强制访问控制检查', en: 'Mandatory access control' },
    defaultName: { zh: '强制访问控制检查', en: 'Mandatory access control' },
    description: {
      zh: '区分 SELinux、AppArmor 的适用性及运行模式。',
      en: 'Distinguishes SELinux and AppArmor applicability and enforcement mode.',
    },
  },
  audit_logging: {
    id: 'audit_logging',
    category: 'audit_anomaly',
    label: { zh: '审计日志配置检查', en: 'Audit logging' },
    defaultName: { zh: '审计日志配置检查', en: 'Audit logging' },
    description: {
      zh: '核对审计、日志持久化和轮转配置，不复制日志正文。',
      en: 'Checks auditing, log persistence and rotation settings without copying log content.',
    },
  },
  filesystem_health: {
    id: 'filesystem_health',
    category: 'files_system',
    label: { zh: '文件系统健康检查', en: 'Filesystem health' },
    defaultName: { zh: '文件系统健康检查', en: 'Filesystem health' },
    description: {
      zh: '检查 inode、关键挂载点与异常只读状态，已有容量检查不重复扣分。',
      en: 'Checks inodes, key mount points and unexpected read-only states without double-counting capacity findings.',
    },
  },
  reboot_required: {
    id: 'reboot_required',
    category: 'runtime_health',
    label: { zh: '重启提示检查', en: 'Reboot required' },
    defaultName: { zh: '重启提示检查', en: 'Reboot required' },
    description: {
      zh: '按发行版读取可信重启提示，无可靠依据时显示未知。',
      en: 'Reads trusted reboot indicators for the distribution and reports unknown when no reliable signal exists.',
    },
  },
  certificate_expiry: {
    id: 'certificate_expiry',
    category: 'app_business',
    label: { zh: '证书有效期检查', en: 'Certificate expiry' },
    defaultName: { zh: '证书有效期检查', en: 'Certificate expiry' },
    description: {
      zh: '核对已选业务 PEM 证书的有效期，仅使用明确授权的证书元数据。',
      en: 'Checks the expiry of a selected PEM certificate using only explicitly authorized certificate metadata.',
    },
  },
  container_policy: {
    id: 'container_policy',
    category: 'app_business',
    label: { zh: '容器运行约束检查', en: 'Container policy' },
    defaultName: { zh: '容器运行约束检查', en: 'Container policy' },
    description: {
      zh: '检查指定 Docker 或 Podman 容器的运行约束与健康摘要，禁止导出环境变量。',
      en: 'Checks runtime constraints and health summary for a specified Docker or Podman container without exporting environment variables.',
    },
  },
  critical_services: {
    id: 'critical_services',
    category: 'app_business',
    label: { zh: '关键服务检查', en: 'Critical services' },
    defaultName: { zh: '关键服务检查', en: 'Critical services' },
    description: {
      zh: '核对用户指定的关键 systemd 服务及其期望状态（active 或 inactive）。',
      en: 'Checks a specified critical systemd service against its expected state (active or inactive).',
    },
  },
  backup_freshness: {
    id: 'backup_freshness',
    category: 'files_system',
    label: { zh: '备份新鲜度检查', en: 'Backup freshness' },
    defaultName: { zh: '备份新鲜度检查', en: 'Backup freshness' },
    description: {
      zh: '检查指定备份目录的最近修改时间、大小与存在性，不据此宣称可恢复。',
      en: 'Checks existence, size and recency in a specified backup directory without claiming recoverability.',
    },
  },
  kernel_policy: {
    id: 'kernel_policy',
    category: 'files_system',
    label: { zh: '内核参数基线检查', en: 'Kernel policy' },
    defaultName: { zh: '内核参数基线检查', en: 'Kernel policy' },
    description: {
      zh: '对照版本化配置基线，仅只读核对指定的内核参数值。',
      en: 'Compares only the selected read-only kernel parameter against a versioned baseline value.',
    },
  },
  startup_drift: {
    id: 'startup_drift',
    category: 'audit_anomaly',
    label: { zh: '启动项基线漂移检查', en: 'Startup drift' },
    defaultName: { zh: '启动项基线漂移检查', en: 'Startup drift' },
    description: {
      zh: '对比已确认的启动服务与定时器摘要基线，未填写期望摘要时仅建立参照且不评分。',
      en: 'Compares confirmed startup service and timer digests; when no expected digest is set it only records a baseline and does not score.',
    },
  },
  log_anomalies: {
    id: 'log_anomalies',
    category: 'audit_anomaly',
    label: { zh: '服务日志异常计数', en: 'Log anomalies' },
    defaultName: { zh: '服务日志异常计数', en: 'Log anomalies' },
    description: {
      zh: '限定非 SSH 服务与时间窗口，仅汇总异常计数，排除重复 SSH 事件。',
      en: 'Counts log anomalies for a selected non-SSH service within a time window, excluding duplicate SSH events.',
    },
  },
  ssh_authorization_drift: {
    id: 'ssh_authorization_drift',
    category: 'identity_access',
    label: { zh: 'SSH 授权公钥漂移检查', en: 'SSH authorization drift' },
    defaultName: { zh: 'SSH 授权公钥漂移检查', en: 'SSH authorization drift' },
    description: {
      zh: '核对经授权的 authorized_keys 公钥指纹集合摘要变化，不存储密钥正文。未填写期望摘要时仅建立参照且不评分。',
      en: 'Checks digest changes for authorized_keys public key fingerprints without storing key contents. When no expected digest is set it only records a baseline and does not score.',
    },
  },
};

export const BUILTIN_CHECKS: readonly BuiltinCheckMeta[] = BUILTIN_CHECK_IDS.map((id) => BUILTIN_CHECK_META_BY_ID[id]);

export function builtinCheckMeta(id: BuiltinCheckId): BuiltinCheckMeta {
  return BUILTIN_CHECK_META_BY_ID[id];
}

export function builtinChecksInCategory(category: BuiltinCheckCategoryId): readonly BuiltinCheckMeta[] {
  return BUILTIN_CHECKS.filter((check) => check.category === category);
}
