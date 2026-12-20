import { useEffect, useId, useMemo, useRef, useState } from 'react';
import type { KeyboardEvent } from 'react';
import { useI18n } from '../../i18n';
import {
  CRITICAL_SERVICE_EXPECTED_VALUES,
  DEFAULT_SERVICE_STATUS_PASS_WHEN,
  EXPOSED_PORTS_COUNT_FIELD,
  HEALTH_THRESHOLD_FIELDS,
  KERNEL_POLICY_TARGETS,
  MAX_AUDIT_PLAN_TASKS,
  PERSISTENCE_CPU_FIELD,
  PRODUCTION_CHECK_CONTRACTS,
  SERVICE_STATUS_TYPE,
  SEVERITIES,
  SSH_BRUTEFORCE_FIELDS,
  allowedKernelExpectedValues,
  createBuiltinCheckTask,
  createServiceStatusTask,
  duplicateAuditTask,
  isBuiltinCheckId,
  isProductionCheckId,
  parseAuditPlanSource,
  removeAuditTask,
  serializeAuditPlanDraft,
  validateAuditPlanDraft,
} from './auditPlanDraft';
import type {
  AuditPlanDraft,
  AuditPlanIssue,
  AuditPlanTaskDraft,
  AuditSeverity,
  AuditTaskCommon,
  HealthThresholdKey,
  ProductionCheckId,
  ProductionTaskDraft,
  SshBruteforceFieldKey,
} from './auditPlanDraft';
import {
  BUILTIN_CHECK_CATEGORIES,
  builtinCheckMeta,
  builtinChecksInCategory,
} from './builtinAuditChecks';
import './AuditPlanEditor.css';

const ADD_SERVICE_STATUS_OPTION = 'service_status';

type Language = 'zh' | 'en';

const UI_TEXT: Record<Language, Record<string, string>> = {
  zh: {
    'editor.label': '安全体检剧本编辑器',
    'editor.modeLabel': '编辑模式',
    'editor.graphTab': '图形编辑',
    'editor.yamlTab': 'YAML',
    'editor.playSection': '剧本设置',
    'editor.playName': '剧本名称',
    'editor.playNamePlaceholder': 'Web 服务体检',
    'editor.tasksSection': '检查项',
    'editor.taskCount': '第 {index} 项',
    'editor.systemHealth': '系统资源检查',
    'editor.serviceStatus': '服务状态检查',
    'editor.serviceStatusDesc': '通过外置只读插件 fleetkite/service-status 检查 systemd 服务单元状态。',
    'editor.addCheck': '添加检查项',
    'editor.addSelected': '添加所选检查',
    'editor.duplicate': '复制',
    'editor.duplicateTask': '复制第 {index} 项',
    'editor.remove': '移除',
    'editor.removeTask': '移除第 {index} 项',
    'editor.name': '名称',
    'editor.auditId': '检查 ID（audit.id）',
    'editor.auditIdHint': '以字母或数字开头，可包含字母、数字、点、下划线和短横线，最多 128 个字符。',
    'editor.enabled': '启用检查',
    'editor.when': '执行条件（when）',
    'editor.whenPlaceholder': "host.name == 'web-01' && host.port == 22",
    'editor.whenHint': '严格布尔 CEL，仅可访问 host.name、host.id、host.ip、host.port、host.user；禁止模板，最长 4096 字节。',
    'editor.check': '检查项',
    'editor.healthThresholdsLegend': '阈值（百分比，留空使用默认值）',
    'editor.diskMedium': '磁盘中危阈值',
    'editor.diskHigh': '磁盘高危阈值',
    'editor.memMedium': '内存中危阈值',
    'editor.memHigh': '内存高危阈值',
    'editor.defaultValue': '默认 {value}',
    'editor.percentHint': '1–100 的整数；中危必须小于高危。留空表示使用默认阈值。',
    'editor.sshMedium': 'SSH 暴力破解中危阈值',
    'editor.sshHigh': 'SSH 暴力破解高危阈值',
    'editor.sshHint': '不低于 1 的整数；中危必须小于高危。留空表示使用默认阈值。',
    'editor.allowedPorts': '端口白名单（allowed_ports）',
    'editor.allowedPortsPlaceholder': '例如 22, 80, 443',
    'editor.exposedPortsMediumCount': '全网卡监听端口数阈值',
    'editor.exposedPortsHint': 'allowed_ports 为 1–65535 的整数端口列表，最多 128 个，支持逗号或空格分隔；监听数阈值不低于 1；留空使用默认值。',
    'editor.cpuPercent': '高 CPU 进程阈值',
    'editor.cpuPercentHint': '1–100 的整数；留空使用默认阈值。',
    'editor.productionAuthNote': '启用此检查即授权读取所指定的只读元数据；未配置目标时不应采集。',
    'editor.productionTarget': '目标（target）',
    'editor.productionExpected': '期望值（expected）',
    'editor.productionLimitDays': '提前告警天数（limit）',
    'editor.productionLimitHours': '最大备份时效（小时，limit）',
    'editor.productionLimitMinutes': '统计时间窗（分钟，limit）',
    'editor.productionSelectPlaceholder': '请选择…',
    'editor.productionTargetPlaceholder.certificate_expiry': '/etc/ssl/certs/app.pem',
    'editor.productionTargetPlaceholder.backup_freshness': '/var/backups/app',
    'editor.productionTargetPlaceholder.container_policy': 'docker:web 或 podman:web',
    'editor.productionTargetPlaceholder.critical_services': 'nginx.service',
    'editor.productionTargetPlaceholder.ssh_authorization_drift': '/home/ubuntu/.ssh/authorized_keys',
    'editor.productionTargetPlaceholder.log_anomalies': 'nginx.service',
    'editor.productionExpectedPlaceholder.digest': '64 位小写十六进制 SHA-256 摘要（可选）',
    'editor.productionTargetHint.certificate_expiry': '启用后必填：绝对 PEM 证书路径（以 / 开头，.pem 或 .crt 结尾）。',
    'editor.productionTargetHint.backup_freshness': '启用后必填：绝对备份目录路径（以 / 开头）。',
    'editor.productionTargetHint.container_policy': '启用后必填：docker:NAME 或 podman:NAME。',
    'editor.productionTargetHint.critical_services': '启用后必填：systemd 服务名，例如 nginx.service。',
    'editor.productionTargetHint.kernel_policy': '启用后必填：仅支持受控内核参数白名单。',
    'editor.productionTargetHint.ssh_authorization_drift': '启用后必填：绝对路径且以 /authorized_keys 结尾。',
    'editor.productionTargetHint.log_anomalies': '启用后必填：非 SSH 的 *.service 服务单元名。',
    'editor.productionExpectedHint.critical_services': '启用后必填：active 或 inactive。',
    'editor.productionExpectedHint.kernel_policy': '启用后必填：字符串 0 或 1（randomize_va_space 与 kptr_restrict 也允许 2）。',
    'editor.productionExpectedHint.startup_drift': '可选：64 位小写十六进制摘要；未填写时仅建立参照且不评分。',
    'editor.productionExpectedHint.ssh_authorization_drift': '可选：64 位小写十六进制摘要；未填写时仅建立参照且不评分。',
    'editor.productionLimitHint': '{min}–{max} 的正整数；留空使用默认值 {defaultValue}。',
    'editor.unit': '服务单元（unit）',
    'editor.unitPlaceholder': 'nginx.service',
    'editor.unitHint': 'systemd 单元名，例如 nginx.service。',
    'editor.passWhen': '通过条件（pass_when）',
    'editor.passWhenPlaceholder': DEFAULT_SERVICE_STATUS_PASS_WHEN,
    'editor.passWhenHint': '严格布尔 CEL，仅绑定插件返回的 result；禁止模板，最长 4096 字节。',
    'editor.severity': '风险级别',
    'editor.severity.high': '高危',
    'editor.severity.medium': '中危',
    'editor.severity.low': '低危',
    'editor.recommendation': '整改建议',
    'editor.recommendationPlaceholder': '服务未运行时的整改建议',
    'editor.recommendationHint': '可选，最多 1024 个字符，不支持模板或控制字符。',
    'editor.yamlLabel': 'YAML 源码',
    'editor.yamlHint': '直接编辑完整剧本 YAML。切换到图形编辑前会严格解析；无法映射的字段不会被静默改写。',
    'editor.yamlFallbackTitle': '当前内容无法用图形编辑安全表示',
    'editor.yamlFallbackDesc': '请使用 YAML 编辑。原有字段和格式保持不变，图形编辑已锁定以避免静默改写。',
    'editor.issuesTitle': '校验问题（{count}）',
    'editor.issue.generic': '格式不符合要求（{code}）。',
    'issue.yaml.tooLarge': 'YAML 超过 1 MiB 上限。',
    'issue.yaml.empty': 'YAML 内容为空。',
    'issue.yaml.syntax': 'YAML 语法错误。',
    'issue.yaml.duplicateKey': 'YAML 包含重复键。',
    'issue.yaml.multipleDocuments': '只允许单个 YAML 文档。',
    'issue.yaml.anchorsOrAliases': '不允许锚点或别名。',
    'issue.yaml.tagsUnsupported': '不允许自定义 YAML 标签。',
    'issue.yaml.directivesUnsupported': '不支持 YAML 指令。',
    'issue.yaml.tooDeep': 'YAML 嵌套层级过深。',
    'issue.plan.rootMapping': '剧本根节点必须是映射。',
    'issue.plan.unknownField': '剧本根节点包含不支持的字段：{field}。',
    'issue.plan.missingPlays': '缺少必需字段：plays。',
    'issue.plan.playsSequence': 'plays 必须是列表。',
    'issue.plan.singlePlay': '只支持单个 play。',
    'issue.play.notMapping': 'play 必须是映射。',
    'issue.play.unknownField': 'play 包含不支持的字段：{field}。',
    'issue.play.nameType': 'play 名称必须是字符串。',
    'issue.play.hostsMissing': 'play 缺少必需字段：hosts。',
    'issue.play.hostsType': 'hosts 必须是字符串。',
    'issue.play.hostsUnsupported': 'hosts 必须固定为 all。',
    'issue.play.gatherFactsMissing': 'play 缺少必需字段：gather_facts。',
    'issue.play.gatherFactsType': 'gather_facts 必须是布尔值 false（不会自动转换字符串）。',
    'issue.play.gatherFactsTrue': 'gather_facts 必须为 false。',
    'issue.play.tasksMissing': 'play 缺少必需字段：tasks。',
    'issue.play.tasksSequence': 'tasks 必须是列表。',
    'issue.play.tasksTooMany': '检查项最多 {max} 个。',
    'issue.task.notMapping': '检查项必须是映射。',
    'issue.task.unknownField': '检查项包含不支持的字段：{field}。',
    'issue.task.missing': '检查项缺少必需字段：{field}。',
    'issue.task.nameType': '检查项名称必须是字符串。',
    'issue.task.typeType': '检查项类型必须是字符串。',
    'issue.task.typeUnsupported': '该检查类型仅支持在 YAML 中编辑。',
    'issue.task.argsMapping': 'args 必须是映射。',
    'issue.task.auditMapping': 'audit 必须是映射。',
    'issue.task.whenType': 'when 必须是字符串。',
    'issue.task.auditIdType': 'audit.id 必须是字符串。',
    'issue.task.enabledType': 'audit.enabled 必须是布尔值（不会自动转换字符串或数字）。',
    'issue.task.unsupportedArg': '不支持的参数：{field}。该检查项只能使用 YAML 编辑。',
    'issue.task.checkMissing': 'audit_check 缺少 args.check。',
    'issue.task.checkUnsupported': 'audit_check 不支持检查项：{check}。',
    'issue.task.thresholdType': '参数 {field} 必须是整数（不会自动转换字符串或小数）。',
    'issue.task.portsType': '参数 {field} 必须是整数数组（不会自动转换字符串或小数）。',
    'issue.task.argStringType': '参数 {field} 必须是字符串（不会自动转换数字或布尔值）。',
    'issue.task.auditBuiltinField': 'audit_check 不支持 audit.{field}。',
    'issue.task.auditUnknownField': 'audit 包含不支持的字段：{field}。',
    'issue.task.unitMissing': '服务状态检查缺少 args.unit。',
    'issue.task.unitType': 'args.unit 必须是字符串。',
    'issue.task.passWhenMissing': '外置检查缺少必需字段：audit.pass_when。',
    'issue.task.passWhenType': 'audit.pass_when 必须是字符串。',
    'issue.task.severityMissing': '外置检查缺少必需字段：audit.severity。',
    'issue.task.severityType': 'audit.severity 必须是字符串。',
    'issue.task.severityUnsupported': '风险级别必须是 high、medium 或 low。',
    'issue.task.recommendationType': 'audit.recommendation 必须是字符串。',
    'issue.text.blank': '此项不能为空。',
    'issue.text.tooLong': '不能超过 {max} 个字符。',
    'issue.text.control': '不能包含控制字符。',
    'issue.text.template': '不允许使用动态模板。',
    'issue.tasks.empty': '至少需要一个检查项。',
    'issue.tasks.tooMany': '检查项最多 {max} 个。',
    'issue.audit.id.blank': '检查 ID 不能为空。',
    'issue.audit.id.invalid': '检查 ID 格式无效：需以字母或数字开头，仅含字母、数字、点、下划线和短横线，最多 128 个字符。',
    'issue.audit.id.duplicate': '检查 ID 重复：{id}。',
    'issue.when.blank': '执行条件不能为空；留空请清除该字段。',
    'issue.when.tooLong': '执行条件不能超过 {max} 字节。',
    'issue.when.template': '执行条件禁止使用模板。',
    'issue.when.invalid': '执行条件不是合法的 CEL 表达式。',
    'issue.when.hostField': 'when 只能访问 host.name、host.id、host.ip、host.port、host.user。',
    'issue.when.unknownIdentifier': 'when 包含不支持的标识符：{identifier}。',
    'issue.pass_when.blank': '通过条件不能为空。',
    'issue.pass_when.tooLong': '通过条件不能超过 {max} 字节。',
    'issue.pass_when.template': '通过条件禁止使用模板。',
    'issue.pass_when.invalid': '通过条件不是合法的 CEL 表达式。',
    'issue.pass_when.binding': 'pass_when 只能绑定插件返回的 result，不能使用：{identifier}。',
    'issue.expression.notBoolean': '条件必须返回严格布尔值。',
    'issue.health.percent.integer': '“{field}”必须是 1–100 的整数。',
    'issue.health.percent.range': '“{field}”必须在 1 到 100 之间。',
    'issue.health.order.disk': '磁盘中危阈值必须小于高危阈值。',
    'issue.health.order.mem': '内存中危阈值必须小于高危阈值。',
    'issue.check.integer': '“{field}”必须是整数（不会自动转换字符串或小数）。',
    'issue.ssh_bruteforce.range': '“{field}”必须大于等于 1。',
    'issue.ssh_bruteforce.order': 'SSH 暴力破解中危阈值必须小于高危阈值。',
    'issue.exposed_ports.count.range': '“{field}”必须大于等于 1。',
    'issue.exposed_ports.ports.integer': 'allowed_ports 只能包含整数端口：{value}。',
    'issue.exposed_ports.ports.range': '端口 {port} 超出有效范围（1–65535）。',
    'issue.exposed_ports.ports.tooMany': 'allowed_ports 最多只能包含 {max} 个端口。',
    'issue.persistence.percent.range': '“{field}”必须在 1 到 100 之间。',
    'issue.production.explicit': '生产检查需要显式设置 audit.enabled。请确认是否启用。',
    'issue.production.duplicate': '同一目标已启用相同检查，请移除或停用重复项。',
    'issue.production.target.required': '启用此检查后必须填写 target。',
    'issue.production.target.blank': 'target 不能为空白字符串；留空请清除该字段。',
    'issue.production.target.pemPath': 'target 必须是规范的 .pem 或 .crt 证书绝对路径。',
    'issue.production.target.absDir': 'target 必须是规范的目录绝对路径。',
    'issue.production.target.container': 'target 必须是 docker:NAME 或 podman:NAME 格式。',
    'issue.production.target.serviceUnit': 'target 必须是合法的 *.service 服务单元名。',
    'issue.production.target.nonSshService': 'log_anomalies 不允许选择 SSH 服务（ssh.service / sshd.service）。',
    'issue.production.target.kernelParam': 'target 必须是受支持的内核参数枚举值。',
    'issue.production.target.authorizedKeys': 'target 必须是绝对路径且以 /authorized_keys 结尾。',
    'issue.production.expected.required': '启用此检查后必须填写 expected。',
    'issue.production.expected.blank': 'expected 不能为空白字符串；留空请清除该字段。',
    'issue.production.expected.serviceState': 'expected 必须是 active 或 inactive。',
    'issue.production.expected.kernelValue': 'expected 必须是以下字符串之一：{allowed}。',
    'issue.production.expected.sha256': 'expected 必须是 64 位小写十六进制摘要。',
    'issue.production.limit.range': 'limit 必须是 {min} 到 {max} 之间的整数。',
  },
  en: {
    'editor.label': 'Audit plan editor',
    'editor.modeLabel': 'Editing mode',
    'editor.graphTab': 'Visual editor',
    'editor.yamlTab': 'YAML',
    'editor.playSection': 'Play settings',
    'editor.playName': 'Play name',
    'editor.playNamePlaceholder': 'Web service audit',
    'editor.tasksSection': 'Checks',
    'editor.taskCount': 'Check {index}',
    'editor.systemHealth': 'System health check',
    'editor.serviceStatus': 'Service status check',
    'editor.serviceStatusDesc': 'Checks a systemd service unit through the external read-only fleetkite/service-status plugin.',
    'editor.addCheck': 'Add a check',
    'editor.addSelected': 'Add selected check',
    'editor.duplicate': 'Duplicate',
    'editor.duplicateTask': 'Duplicate check {index}',
    'editor.remove': 'Remove',
    'editor.removeTask': 'Remove check {index}',
    'editor.name': 'Name',
    'editor.auditId': 'Audit ID (audit.id)',
    'editor.auditIdHint': 'Start with a letter or digit; letters, digits, dots, underscores and hyphens; up to 128 characters.',
    'editor.enabled': 'Enabled',
    'editor.when': 'When (execution condition)',
    'editor.whenPlaceholder': "host.name == 'web-01' && host.port == 22",
    'editor.whenHint': 'Strict boolean CEL; only host.name, host.id, host.ip, host.port, host.user are available; no templates; max 4096 bytes.',
    'editor.check': 'Check',
    'editor.healthThresholdsLegend': 'Thresholds (percent, leave blank for defaults)',
    'editor.diskMedium': 'Disk medium threshold',
    'editor.diskHigh': 'Disk high threshold',
    'editor.memMedium': 'Memory medium threshold',
    'editor.memHigh': 'Memory high threshold',
    'editor.defaultValue': 'Default {value}',
    'editor.percentHint': 'Integer from 1–100; medium must be below high. Leave blank to use the default threshold.',
    'editor.sshMedium': 'SSH brute-force medium threshold',
    'editor.sshHigh': 'SSH brute-force high threshold',
    'editor.sshHint': 'Integer of at least 1; medium must be below high. Leave blank to use the default thresholds.',
    'editor.allowedPorts': 'Allowed ports (allowed_ports)',
    'editor.allowedPortsPlaceholder': 'e.g. 22, 80, 443',
    'editor.exposedPortsMediumCount': 'Public listener count threshold',
    'editor.exposedPortsHint': 'allowed_ports is a list of integer ports from 1–65535, at most 128, separated by commas or spaces; the count threshold must be at least 1; leave blank for defaults.',
    'editor.cpuPercent': 'High CPU process threshold',
    'editor.cpuPercentHint': 'Integer from 1–100; leave blank to use the default threshold.',
    'editor.productionAuthNote': 'Enabling this check authorizes reading the specified read-only metadata; unconfigured checks should not collect.',
    'editor.productionTarget': 'Target (target)',
    'editor.productionExpected': 'Expected value (expected)',
    'editor.productionLimitDays': 'Alert window (days, limit)',
    'editor.productionLimitHours': 'Max backup age (hours, limit)',
    'editor.productionLimitMinutes': 'Lookback window (minutes, limit)',
    'editor.productionSelectPlaceholder': 'Select…',
    'editor.productionTargetPlaceholder.certificate_expiry': '/etc/ssl/certs/app.pem',
    'editor.productionTargetPlaceholder.backup_freshness': '/var/backups/app',
    'editor.productionTargetPlaceholder.container_policy': 'docker:web or podman:web',
    'editor.productionTargetPlaceholder.critical_services': 'nginx.service',
    'editor.productionTargetPlaceholder.ssh_authorization_drift': '/home/ubuntu/.ssh/authorized_keys',
    'editor.productionTargetPlaceholder.log_anomalies': 'nginx.service',
    'editor.productionExpectedPlaceholder.digest': '64-char lowercase hex SHA-256 digest (optional)',
    'editor.productionTargetHint.certificate_expiry': 'Required when enabled: absolute PEM certificate path ending in .pem or .crt.',
    'editor.productionTargetHint.backup_freshness': 'Required when enabled: absolute backup directory path starting with /.',
    'editor.productionTargetHint.container_policy': 'Required when enabled: docker:NAME or podman:NAME.',
    'editor.productionTargetHint.critical_services': 'Required when enabled: systemd unit name, e.g. nginx.service.',
    'editor.productionTargetHint.kernel_policy': 'Required when enabled: one of the allowlisted kernel parameters.',
    'editor.productionTargetHint.ssh_authorization_drift': 'Required when enabled: absolute path ending in /authorized_keys.',
    'editor.productionTargetHint.log_anomalies': 'Required when enabled: non-SSH *.service unit name.',
    'editor.productionExpectedHint.critical_services': 'Required when enabled: active or inactive.',
    'editor.productionExpectedHint.kernel_policy': 'Required when enabled: string "0" or "1" ("2" is also allowed for randomize_va_space and kptr_restrict).',
    'editor.productionExpectedHint.startup_drift': 'Optional: 64-char lowercase hex digest; when unset only establishes a baseline and does not score.',
    'editor.productionExpectedHint.ssh_authorization_drift': 'Optional: 64-char lowercase hex digest; when unset only establishes a baseline and does not score.',
    'editor.productionLimitHint': 'Positive integer from {min}–{max}; leave blank for the default ({defaultValue}).',
    'editor.unit': 'Service unit (unit)',
    'editor.unitPlaceholder': 'nginx.service',
    'editor.unitHint': 'systemd unit name, e.g. nginx.service.',
    'editor.passWhen': 'Pass condition (pass_when)',
    'editor.passWhenPlaceholder': DEFAULT_SERVICE_STATUS_PASS_WHEN,
    'editor.passWhenHint': 'Strict boolean CEL bound only to the plugin result map; no templates; max 4096 bytes.',
    'editor.severity': 'Risk level',
    'editor.severity.high': 'High',
    'editor.severity.medium': 'Medium',
    'editor.severity.low': 'Low',
    'editor.recommendation': 'Recommendation',
    'editor.recommendationPlaceholder': 'Suggested remediation when the check fails',
    'editor.recommendationHint': 'Optional, up to 1024 characters; no templates or control characters.',
    'editor.yamlLabel': 'YAML source',
    'editor.yamlHint': 'Edit the full plan YAML directly. It is strictly parsed before switching to the visual editor; unmappable fields are never rewritten silently.',
    'editor.yamlFallbackTitle': 'This content cannot be safely represented in the visual editor',
    'editor.yamlFallbackDesc': 'Continue editing in YAML. Original fields and formatting remain untouched, and the visual editor is locked to avoid silent rewrites.',
    'editor.issuesTitle': 'Validation issues ({count})',
    'editor.issue.generic': 'Invalid value ({code}).',
    'issue.yaml.tooLarge': 'YAML exceeds the 1 MiB limit.',
    'issue.yaml.empty': 'YAML source is empty.',
    'issue.yaml.syntax': 'Invalid YAML syntax.',
    'issue.yaml.duplicateKey': 'YAML contains a duplicate key.',
    'issue.yaml.multipleDocuments': 'Only a single YAML document is allowed.',
    'issue.yaml.anchorsOrAliases': 'Anchors and aliases are not allowed.',
    'issue.yaml.tagsUnsupported': 'Custom YAML tags are not allowed.',
    'issue.yaml.directivesUnsupported': 'YAML directives are not supported.',
    'issue.yaml.tooDeep': 'YAML nesting is too deep.',
    'issue.plan.rootMapping': 'The plan root must be a mapping.',
    'issue.plan.unknownField': 'Unsupported root field: {field}.',
    'issue.plan.missingPlays': 'Missing required field: plays.',
    'issue.plan.playsSequence': 'plays must be a sequence.',
    'issue.plan.singlePlay': 'Only one play is allowed.',
    'issue.play.notMapping': 'The play must be a mapping.',
    'issue.play.unknownField': 'Unsupported play field: {field}.',
    'issue.play.nameType': 'The play name must be a string.',
    'issue.play.hostsMissing': 'Missing required field: hosts.',
    'issue.play.hostsType': 'hosts must be a string.',
    'issue.play.hostsUnsupported': 'hosts must be all.',
    'issue.play.gatherFactsMissing': 'Missing required field: gather_facts.',
    'issue.play.gatherFactsType': 'gather_facts must be the boolean false (strings are not coerced).',
    'issue.play.gatherFactsTrue': 'gather_facts must be false.',
    'issue.play.tasksMissing': 'Missing required field: tasks.',
    'issue.play.tasksSequence': 'tasks must be a sequence.',
    'issue.play.tasksTooMany': 'A plan supports at most {max} checks.',
    'issue.task.notMapping': 'Each check must be a mapping.',
    'issue.task.unknownField': 'Unsupported check field: {field}.',
    'issue.task.missing': 'Missing required check field: {field}.',
    'issue.task.nameType': 'The check name must be a string.',
    'issue.task.typeType': 'The check type must be a string.',
    'issue.task.typeUnsupported': 'This check type can only be edited in YAML.',
    'issue.task.argsMapping': 'args must be a mapping.',
    'issue.task.auditMapping': 'audit must be a mapping.',
    'issue.task.whenType': 'when must be a string.',
    'issue.task.auditIdType': 'audit.id must be a string.',
    'issue.task.enabledType': 'audit.enabled must be a boolean (strings and numbers are not coerced).',
    'issue.task.unsupportedArg': 'Unsupported argument: {field}. This check can only be edited in YAML.',
    'issue.task.checkMissing': 'audit_check is missing args.check.',
    'issue.task.checkUnsupported': 'audit_check does not support check: {check}.',
    'issue.task.thresholdType': 'Argument {field} must be an integer (strings and decimals are not coerced).',
    'issue.task.portsType': 'Argument {field} must be an array of integers (strings and decimals are not coerced).',
    'issue.task.argStringType': 'Argument {field} must be a string (numbers and booleans are not coerced).',
    'issue.task.auditBuiltinField': 'audit_check does not support audit.{field}.',
    'issue.task.auditUnknownField': 'Unsupported audit field: {field}.',
    'issue.task.unitMissing': 'The service status check is missing args.unit.',
    'issue.task.unitType': 'args.unit must be a string.',
    'issue.task.passWhenMissing': 'External checks require audit.pass_when.',
    'issue.task.passWhenType': 'audit.pass_when must be a string.',
    'issue.task.severityMissing': 'External checks require audit.severity.',
    'issue.task.severityType': 'audit.severity must be a string.',
    'issue.task.severityUnsupported': 'Risk level must be high, medium, or low.',
    'issue.task.recommendationType': 'audit.recommendation must be a string.',
    'issue.text.blank': 'This field is required.',
    'issue.text.tooLong': 'Maximum {max} characters.',
    'issue.text.control': 'Control characters are not allowed.',
    'issue.text.template': 'Dynamic templates are not allowed.',
    'issue.tasks.empty': 'At least one check is required.',
    'issue.tasks.tooMany': 'A plan supports at most {max} checks.',
    'issue.audit.id.blank': 'Audit ID is required.',
    'issue.audit.id.invalid': 'Invalid audit ID: start with a letter or digit; use letters, digits, dots, underscores and hyphens; up to 128 characters.',
    'issue.audit.id.duplicate': 'Duplicate audit ID: {id}.',
    'issue.when.blank': 'Execution condition must not be blank; clear the field to remove it.',
    'issue.when.tooLong': 'Execution condition exceeds {max} bytes.',
    'issue.when.template': 'Templates are not allowed in the execution condition.',
    'issue.when.invalid': 'The execution condition is not valid CEL.',
    'issue.when.hostField': 'when may only access host.name, host.id, host.ip, host.port, host.user.',
    'issue.when.unknownIdentifier': 'when contains an unsupported identifier: {identifier}.',
    'issue.pass_when.blank': 'Pass condition must not be blank.',
    'issue.pass_when.tooLong': 'Pass condition exceeds {max} bytes.',
    'issue.pass_when.template': 'Templates are not allowed in the pass condition.',
    'issue.pass_when.invalid': 'The pass condition is not valid CEL.',
    'issue.pass_when.binding': 'pass_when may only bind the plugin result map "result"; cannot use: {identifier}.',
    'issue.expression.notBoolean': 'The condition must evaluate to a strict boolean.',
    'issue.health.percent.integer': '"{field}" must be an integer from 1–100.',
    'issue.health.percent.range': '"{field}" must be between 1 and 100.',
    'issue.health.order.disk': 'Disk medium threshold must be below the high threshold.',
    'issue.health.order.mem': 'Memory medium threshold must be below the high threshold.',
    'issue.check.integer': '"{field}" must be an integer (strings and decimals are not coerced).',
    'issue.ssh_bruteforce.range': '"{field}" must be at least 1.',
    'issue.ssh_bruteforce.order': 'The SSH brute-force medium threshold must be below the high threshold.',
    'issue.exposed_ports.count.range': '"{field}" must be at least 1.',
    'issue.exposed_ports.ports.integer': 'allowed_ports may only contain integer ports: {value}.',
    'issue.exposed_ports.ports.range': 'Port {port} is outside the valid range (1–65535).',
    'issue.exposed_ports.ports.tooMany': 'allowed_ports may contain at most {max} ports.',
    'issue.persistence.percent.range': '"{field}" must be between 1 and 100.',
    'issue.production.explicit': 'Set audit.enabled explicitly for each production check.',
    'issue.production.duplicate': 'This check already covers this target. Disable or remove the duplicate.',
    'issue.production.target.required': 'target is required when this check is enabled.',
    'issue.production.target.blank': 'target must not be blank; clear the field to remove it.',
    'issue.production.target.pemPath': 'target must be an absolute .pem or .crt certificate path.',
    'issue.production.target.absDir': 'target must be an absolute directory path.',
    'issue.production.target.container': 'target must use docker:NAME or podman:NAME format.',
    'issue.production.target.serviceUnit': 'target must be a valid *.service unit name.',
    'issue.production.target.nonSshService': 'log_anomalies does not allow SSH services (ssh.service / sshd.service).',
    'issue.production.target.kernelParam': 'target must be one of the supported kernel parameters.',
    'issue.production.target.authorizedKeys': 'target must be an absolute path ending with /authorized_keys.',
    'issue.production.expected.required': 'expected is required when this check is enabled.',
    'issue.production.expected.blank': 'expected must not be blank; clear the field to remove it.',
    'issue.production.expected.serviceState': 'expected must be active or inactive.',
    'issue.production.expected.kernelValue': 'expected must be one of: {allowed}.',
    'issue.production.expected.sha256': 'expected must be a 64-character lowercase hex digest.',
    'issue.production.limit.range': 'limit must be an integer between {min} and {max}.',
  },
};

const HEALTH_LABEL_KEYS: Record<HealthThresholdKey, string> = {
  diskMediumPercent: 'editor.diskMedium',
  diskHighPercent: 'editor.diskHigh',
  memMediumPercent: 'editor.memMedium',
  memHighPercent: 'editor.memHigh',
};

const SSH_BRUTEFORCE_LABEL_KEYS: Record<SshBruteforceFieldKey, string> = {
  sshBruteforceMedium: 'editor.sshMedium',
  sshBruteforceHigh: 'editor.sshHigh',
};

function text(lang: Language, key: string, params?: Record<string, string | number>): string {
  const template = UI_TEXT[lang][key] ?? UI_TEXT.zh[key] ?? key;
  if (!params) return template;
  return template.replace(/\{([A-Za-z0-9_]+)\}/g, (_, name: string) => (
    params[name] === undefined ? '' : String(params[name])
  ));
}

function issueText(lang: Language, issue: AuditPlanIssue): string {
  const base = text(lang, `issue.${issue.code}`, issue.params);
  if (!issue.params) return base;
  const line = issue.params.line;
  const column = issue.params.column;
  if (typeof line !== 'number') return base;
  if (lang === 'zh') {
    return `${base}（第 ${line} 行${typeof column === 'number' ? `，第 ${column} 列` : ''}）`;
  }
  return `${base} (line ${line}${typeof column === 'number' ? `, column ${column}` : ''})`;
}

function patchCommon(task: AuditPlanTaskDraft, patch: Partial<AuditTaskCommon>): AuditPlanTaskDraft {
  if (task.kind === 'system_health') return { ...task, ...patch };
  return { ...task, ...patch };
}

function applyHealthField(task: AuditPlanTaskDraft, field: HealthThresholdKey, value: string): AuditPlanTaskDraft {
  if (task.kind !== 'system_health') return task;
  if (field === 'diskMediumPercent') return { ...task, diskMediumPercent: value };
  if (field === 'diskHighPercent') return { ...task, diskHighPercent: value };
  if (field === 'memMediumPercent') return { ...task, memMediumPercent: value };
  return { ...task, memHighPercent: value };
}

function applySshBruteforceField(
  task: AuditPlanTaskDraft,
  field: SshBruteforceFieldKey,
  value: string,
): AuditPlanTaskDraft {
  if (task.kind !== 'ssh_bruteforce') return task;
  if (field === 'sshBruteforceMedium') return { ...task, sshBruteforceMedium: value };
  return { ...task, sshBruteforceHigh: value };
}

function applyExposedPortsField(
  task: AuditPlanTaskDraft,
  field: 'allowedPorts' | 'exposedPortsMediumCount',
  value: string,
): AuditPlanTaskDraft {
  if (task.kind !== 'exposed_ports') return task;
  if (field === 'allowedPorts') {
    return { ...task, allowedPorts: value, allowedPortsPresent: value.trim() !== '' };
  }
  return { ...task, exposedPortsMediumCount: value };
}

function applyPersistenceCpuField(task: AuditPlanTaskDraft, value: string): AuditPlanTaskDraft {
  if (task.kind !== 'persistence_check') return task;
  return { ...task, highCpuPercent: value };
}

function applyProductionField(
  task: AuditPlanTaskDraft,
  field: 'target' | 'expected' | 'limit',
  value: string,
): AuditPlanTaskDraft {
  if (!isProductionCheckId(task.kind)) return task;
  const prod = task as ProductionTaskDraft;
  if (field === 'target') {
    return { ...prod, target: value, targetPresent: value !== '' };
  }
  if (field === 'expected') {
    return { ...prod, expected: value, expectedPresent: value !== '' };
  }
  return { ...prod, limit: value };
}

const LIMIT_LABEL_KEYS: Record<'days' | 'hours' | 'minutes', string> = {
  days: 'editor.productionLimitDays',
  hours: 'editor.productionLimitHours',
  minutes: 'editor.productionLimitMinutes',
};

function productionTargetOptions(current: string): string[] {
  const options: string[] = [...KERNEL_POLICY_TARGETS];
  if (current !== '' && !options.includes(current)) {
    options.push(current);
  }
  return options;
}

function productionExpectedOptions(kind: ProductionCheckId, target: string, current: string): string[] {
  const base = kind === 'critical_services'
    ? [...CRITICAL_SERVICE_EXPECTED_VALUES]
    : [...allowedKernelExpectedValues(target)];
  if (current !== '' && !base.includes(current)) {
    base.push(current);
  }
  return base;
}

export interface AuditPlanEditorProps {
  source: string;
  onChange: (source: string) => void;
  onInvalidEdit?: (invalid: boolean) => void;
  disabled?: boolean;
}

interface EditorState {
  mode: 'graph' | 'yaml';
  draft: AuditPlanDraft | null;
}

export function AuditPlanEditor({ source, onChange, onInvalidEdit, disabled }: AuditPlanEditorProps) {
  const { language } = useI18n();
  const lang: Language = language === 'en' ? 'en' : 'zh';
  const rawId = useId();
  const baseId = `audit-plan-${rawId.replace(/[^A-Za-z0-9_-]/g, '') || 'editor'}`;
  const fieldId = (name: string) => `${baseId}-${name}`;

  const [editorState, setEditorState] = useState<EditorState>(() => {
    const initial = parseAuditPlanSource(source);
    return initial.ok ? { mode: 'graph', draft: initial.draft } : { mode: 'yaml', draft: null };
  });
  const { mode, draft } = editorState;
  const [incomplete, setIncomplete] = useState(false);
  const [expanded, setExpanded] = useState<number | null>(null);
  const [optionalOnly, setOptionalOnly] = useState(false);
  const [selectedAddCheck, setSelectedAddCheck] = useState<string>('system_health');
  const lastEmittedSource = useRef<string | null>(null);
  const userMode = useRef<'graph' | 'yaml' | null>(null);
  const graphTabRef = useRef<HTMLButtonElement>(null);
  const yamlTabRef = useRef<HTMLButtonElement>(null);

  const parsed = useMemo(() => parseAuditPlanSource(source), [source]);
  const issues = useMemo(() => (draft ? validateAuditPlanDraft(draft) : []), [draft]);

  useEffect(() => {
    if (lastEmittedSource.current === source) {
      lastEmittedSource.current = null;
      return;
    }
    const next = parseAuditPlanSource(source);
    if (!next.ok) {
      setEditorState({ mode: 'yaml', draft: null });
      return;
    }
    setEditorState({
      mode: userMode.current === 'yaml' ? 'yaml' : 'graph',
      draft: next.draft,
    });
  }, [source]);

  const showGraph = mode === 'graph' && parsed.ok && draft !== null;

  const updateDraft = (next: AuditPlanDraft) => {
    setEditorState((previous) => ({ ...previous, draft: next, mode: 'graph' }));
    const serialized = serializeAuditPlanDraft(next);
    // While a field is incomplete, the parent's source is still the previous
    // valid document. Never save, run or switch views using that stale text.
    setIncomplete(!serialized.ok);
    onInvalidEdit?.(!serialized.ok);
    if (!serialized.ok) return;
    if (serialized.source !== source) {
      lastEmittedSource.current = serialized.source;
      onChange(serialized.source);
    }
  };

  const updateTask = (index: number, mutate: (task: AuditPlanTaskDraft) => AuditPlanTaskDraft) => {
    if (!draft) return;
    const tasks = draft.tasks.map((task, taskIndex) => (
      taskIndex === index ? mutate(task) : task
    ));
    updateDraft({ ...draft, tasks });
  };

  const activateGraph = () => {
    if (disabled || showGraph || !parsed.ok) return;
    setOptionalOnly(false);
    setExpanded(null);
    userMode.current = 'graph';
    setEditorState({ mode: 'graph', draft: parsed.draft });
  };

  const activateYaml = () => {
    if (disabled || incomplete) return;
    userMode.current = 'yaml';
    setEditorState((previous) => ({ ...previous, mode: 'yaml' }));
  };

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
    event.preventDefault();
    if (showGraph) {
      if (disabled || incomplete) return;
      activateYaml();
      yamlTabRef.current?.focus();
    } else if (parsed.ok && !disabled) {
      activateGraph();
      graphTabRef.current?.focus();
    }
  };

  const ariaFor = (path: string, id: string): { 'aria-invalid'?: boolean; 'aria-describedby'?: string } => {
    if (!issues.some((issue) => issue.path === path)) return {};
    return { 'aria-invalid': true, 'aria-describedby': `${id}-error` };
  };

  const renderIssue = (path: string, id: string) => {
    const issue = issues.find((item) => item.path === path);
    if (!issue) return null;
    return (
      <small className="audit-plan-error" id={`${id}-error`} role="alert">
        {issueText(lang, issue)}
      </small>
    );
  };

  const handleAddSelected = () => {
    if (!draft || disabled || draft.tasks.length >= MAX_AUDIT_PLAN_TASKS) return;
    const usedIds = draft.tasks.map((task) => task.auditId);
    setOptionalOnly(false);
    setExpanded(draft.tasks.length);
    if (selectedAddCheck === ADD_SERVICE_STATUS_OPTION) {
      const name = lang === 'en' ? 'Nginx service' : 'Nginx 服务';
      updateDraft({ ...draft, tasks: [...draft.tasks, createServiceStatusTask(usedIds, name)] });
      return;
    }
    if (!isBuiltinCheckId(selectedAddCheck)) return;
    const meta = builtinCheckMeta(selectedAddCheck);
    updateDraft({
      ...draft,
      tasks: [
        ...draft.tasks,
        createBuiltinCheckTask(selectedAddCheck, usedIds, meta.defaultName[lang]),
      ],
    });
  };

  const handleDuplicateTask = (index: number) => {
    if (!draft || disabled) return;
    const usedIds = draft.tasks.map((task) => task.auditId);
    setExpanded(index + 1);
    const copy = duplicateAuditTask(draft.tasks[index], usedIds);
    const tasks = [
      ...draft.tasks.slice(0, index + 1),
      copy,
      ...draft.tasks.slice(index + 1),
    ];
    updateDraft({ ...draft, tasks });
  };

  const handleRemoveTask = (index: number) => {
    if (!draft || disabled) return;
    setExpanded(null);
    setOptionalOnly(false);
    updateDraft(removeAuditTask(draft, index));
  };

  const graphPanelId = fieldId('panel-graph');
  const yamlPanelId = fieldId('panel-yaml');
  const graphTabId = fieldId('tab-graph');
  const yamlTabId = fieldId('tab-yaml');
  const yamlInputId = fieldId('yaml-source');
  const addSelectId = fieldId('add-check');
  const selectedBuiltinMeta = isBuiltinCheckId(selectedAddCheck)
    ? builtinCheckMeta(selectedAddCheck)
    : null;

  return (
    <section className="audit-plan-editor" aria-label={text(lang, 'editor.label')}>
      <div className="audit-plan-toolbar">
        <div
          className="audit-plan-tabs"
          role="tablist"
          aria-label={text(lang, 'editor.modeLabel')}
        >
          <button
            ref={graphTabRef}
            id={graphTabId}
            type="button"
            role="tab"
            aria-selected={showGraph}
            aria-controls={graphPanelId}
            tabIndex={showGraph ? 0 : -1}
            className="audit-plan-tab"
            disabled={disabled || !parsed.ok}
            title={!parsed.ok ? issueText(lang, parsed.error) : undefined}
            onClick={activateGraph}
            onKeyDown={handleTabKeyDown}
          >
            {text(lang, 'editor.graphTab')}
          </button>
          <button
            ref={yamlTabRef}
            id={yamlTabId}
            type="button"
            role="tab"
            aria-selected={!showGraph}
            aria-controls={yamlPanelId}
            tabIndex={showGraph ? -1 : 0}
            className="audit-plan-tab"
            disabled={disabled || incomplete}
            onClick={activateYaml}
            onKeyDown={handleTabKeyDown}
          >
            {text(lang, 'editor.yamlTab')}
          </button>
        </div>
      </div>

      {showGraph && draft ? (
        <div
          className="audit-plan-graph"
          id={graphPanelId}
          role="tabpanel"
          aria-labelledby={graphTabId}
        >
          {issues.length > 0 && (
            <div className="audit-plan-alert audit-plan-alert-danger" role="alert">
              <strong>{text(lang, 'editor.issuesTitle', { count: issues.length })}</strong>
              <ul className="audit-plan-issue-list">
                {issues.map((issue, issueIndex) => (
                  <li key={`${issue.path}-${issue.code}-${issueIndex}`}>{issueText(lang, issue)}</li>
                ))}
              </ul>
            </div>
          )}

          <fieldset className="audit-plan-play">
            <legend>{text(lang, 'editor.playSection')}</legend>
            <div className="audit-plan-grid">
              <div className="audit-plan-field">
                <label htmlFor={fieldId('play-name')}>{text(lang, 'editor.playName')}</label>
                <input
                  id={fieldId('play-name')}
                  className="form-input"
                  type="text"
                  value={draft.name}
                  placeholder={text(lang, 'editor.playNamePlaceholder')}
                  onChange={(event) => updateDraft({ ...draft, name: event.target.value })}
                  disabled={disabled}
                  {...ariaFor('play.name', fieldId('play-name'))}
                />
                {renderIssue('play.name', fieldId('play-name'))}
              </div>
            </div>
          </fieldset>

          <div className="audit-plan-tasks">
            <div className="audit-plan-task-header">
              <h3 className="audit-plan-section-title">
                {text(lang, 'editor.tasksSection')} · {draft.tasks.filter(task => task.enabled).length}/{draft.tasks.length} {lang === 'en' ? 'enabled' : '已启用'}
              </h3>
              {draft.tasks.some(task => isProductionCheckId(task.kind)) &&
                <button type="button" className="btn btn-secondary btn-sm" aria-pressed={optionalOnly}
                  onClick={() => setOptionalOnly(!optionalOnly)}>
                  {optionalOnly ? (lang === 'en' ? 'All checks' : '全部检查') : (lang === 'en' ? 'Optional checks only' : '只看生产选配')}
                </button>}
            </div>
            {draft.tasks.map((task, index) => {
              const taskPath = `tasks.${index}`;
              const nameId = fieldId(`tasks-${index}-name`);
              const idId = fieldId(`tasks-${index}-audit-id`);
              const enabledId = fieldId(`tasks-${index}-enabled`);
              const whenId = fieldId(`tasks-${index}-when`);
              const whenPath = `${taskPath}.when`;
              const meta = task.kind === 'service_status' ? null : builtinCheckMeta(task.kind);
              const hasError = issues.some(issue => issue.path.startsWith(taskPath + '.'));
              if (optionalOnly && !isProductionCheckId(task.kind) && !hasError) return null;
              const label = meta ? meta.label[lang] : text(lang, 'editor.serviceStatus');
              return (
                <section className="audit-plan-task" key={index} aria-label={text(lang, 'editor.taskCount', { index: index + 1 })}>
                  <div className="audit-check-summary">
                    <button type="button" aria-expanded={expanded === index}
                      aria-controls={fieldId(taskPath)}
                      onClick={() => setExpanded(expanded === index ? null : index)}>
                      <span aria-hidden="true">{expanded === index ? '▾' : '▸'}</span>
                      <strong>{task.name || label}</strong>
                      {task.name && task.name !== label && <small>{label}</small>}
                      {hasError && <small className="audit-plan-error">{lang === 'en' ? 'Review' : '待完善'}</small>}
                    </button>
                  <label className="audit-plan-checkbox" htmlFor={enabledId}>
                    <input
                      id={enabledId}
                      type="checkbox"
                      checked={task.enabled}
                      aria-label={task.name + ' · ' + text(lang, 'editor.enabled')}
                      onChange={(event) => {
                        const enabled = event.target.checked;
                        if (enabled && isProductionCheckId(task.kind)) setExpanded(index);
                        updateTask(index, current => patchCommon(current, { enabled, enabledPresent: true }));
                      }}
                      disabled={disabled}
                    />
                    <span>{text(lang, 'editor.enabled')}</span>
                  </label>
                  </div>
                  <div id={fieldId(taskPath)} className="audit-check-options" hidden={expanded !== index}>
                  <div className="audit-plan-task-header">
                    <small>{meta ? meta.description[lang] : task.kind}</small>
                    <div className="audit-plan-task-actions">
                      <button
                        type="button"
                        className="btn btn-secondary btn-sm"
                        aria-label={text(lang, 'editor.duplicateTask', { index: index + 1 })}
                        onClick={() => handleDuplicateTask(index)}
                        disabled={disabled || draft.tasks.length >= MAX_AUDIT_PLAN_TASKS}
                      >
                        {text(lang, 'editor.duplicate')}
                      </button>
                      <button
                        type="button"
                        className="btn btn-danger btn-sm"
                        aria-label={text(lang, 'editor.removeTask', { index: index + 1 })}
                        onClick={() => handleRemoveTask(index)}
                        disabled={disabled}
                      >
                        {text(lang, 'editor.remove')}
                      </button>
                    </div>
                  </div>

                  <div className="audit-plan-grid">
                    <div className="audit-plan-field">
                      <label htmlFor={nameId}>{text(lang, 'editor.name')}</label>
                      <input
                        id={nameId}
                        className="form-input"
                        type="text"
                        value={task.name}
                        onChange={(event) => updateTask(index, (current) => patchCommon(current, { name: event.target.value }))}
                        disabled={disabled}
                        {...ariaFor(`${taskPath}.name`, nameId)}
                      />
                      {renderIssue(`${taskPath}.name`, nameId)}
                    </div>
                    <div className="audit-plan-field">
                      <label htmlFor={idId}>{text(lang, 'editor.auditId')}</label>
                      <input
                        id={idId}
                        className="form-input audit-plan-code"
                        type="text"
                        value={task.auditId}
                        spellCheck={false}
                        autoComplete="off"
                        autoCapitalize="none"
                        onChange={(event) => updateTask(index, (current) => patchCommon(current, { auditId: event.target.value }))}
                        disabled={disabled}
                        {...ariaFor(`${taskPath}.audit.id`, idId)}
                      />
                      {renderIssue(`${taskPath}.audit.id`, idId)}
                      <small className="audit-plan-hint">{text(lang, 'editor.auditIdHint')}</small>
                    </div>
                  </div>

                  {task.kind === 'service_status' ? (
                    <div className="audit-plan-field">
                      <label htmlFor={fieldId(`tasks-${index}-unit`)}>{text(lang, 'editor.unit')}</label>
                      <input
                        id={fieldId(`tasks-${index}-unit`)}
                        className="form-input audit-plan-code"
                        type="text"
                        value={task.unit}
                        placeholder={text(lang, 'editor.unitPlaceholder')}
                        spellCheck={false}
                        autoComplete="off"
                        onChange={(event) => updateTask(index, (current) => (
                          current.kind === 'service_status' ? { ...current, unit: event.target.value } : current
                        ))}
                        disabled={disabled}
                        {...ariaFor(`${taskPath}.args.unit`, fieldId(`tasks-${index}-unit`))}
                      />
                      {renderIssue(`${taskPath}.args.unit`, fieldId(`tasks-${index}-unit`))}
                      <small className="audit-plan-hint">{text(lang, 'editor.unitHint')}</small>
                    </div>
                  ) : (
                    <>
                      <div className="audit-plan-checkline">
                        <span>{text(lang, 'editor.check')}</span>
                        <code>args.check: {task.kind}</code>
                      </div>
                      <small className="audit-plan-hint">{builtinCheckMeta(task.kind).description[lang]}</small>
                      {task.kind === 'system_health' && (
                        <>
                          <div className="audit-plan-grid">
                            {HEALTH_THRESHOLD_FIELDS.map((field) => {
                              const thresholdId = fieldId(`tasks-${index}-${field.yaml}`);
                              const thresholdPath = `${taskPath}.args.${field.yaml}`;
                              return (
                                <div className="audit-plan-field" key={field.key}>
                                  <label htmlFor={thresholdId}>{text(lang, HEALTH_LABEL_KEYS[field.key])}</label>
                                  <input
                                    id={thresholdId}
                                    className="form-input audit-plan-code"
                                    type="text"
                                    inputMode="numeric"
                                    autoComplete="off"
                                    value={task[field.key]}
                                    placeholder={text(lang, 'editor.defaultValue', { value: field.defaultValue })}
                                    onChange={(event) => updateTask(index, (current) => applyHealthField(current, field.key, event.target.value))}
                                    disabled={disabled}
                                    {...ariaFor(thresholdPath, thresholdId)}
                                  />
                                  {renderIssue(thresholdPath, thresholdId)}
                                </div>
                              );
                            })}
                          </div>
                          <small className="audit-plan-hint">{text(lang, 'editor.percentHint')}</small>
                        </>
                      )}
                      {task.kind === 'ssh_bruteforce' && (
                        <>
                          <div className="audit-plan-grid">
                            {SSH_BRUTEFORCE_FIELDS.map((field) => {
                              const thresholdId = fieldId(`tasks-${index}-${field.yaml}`);
                              const thresholdPath = `${taskPath}.args.${field.yaml}`;
                              return (
                                <div className="audit-plan-field" key={field.key}>
                                  <label htmlFor={thresholdId}>{text(lang, SSH_BRUTEFORCE_LABEL_KEYS[field.key])}</label>
                                  <input
                                    id={thresholdId}
                                    className="form-input audit-plan-code"
                                    type="text"
                                    inputMode="numeric"
                                    autoComplete="off"
                                    value={task[field.key]}
                                    placeholder={text(lang, 'editor.defaultValue', { value: field.defaultValue })}
                                    onChange={(event) => updateTask(index, (current) => applySshBruteforceField(current, field.key, event.target.value))}
                                    disabled={disabled}
                                    {...ariaFor(thresholdPath, thresholdId)}
                                  />
                                  {renderIssue(thresholdPath, thresholdId)}
                                </div>
                              );
                            })}
                          </div>
                          <small className="audit-plan-hint">{text(lang, 'editor.sshHint')}</small>
                        </>
                      )}
                      {task.kind === 'exposed_ports' && (
                        <>
                          <div className="audit-plan-grid">
                            <div className="audit-plan-field">
                              <label htmlFor={fieldId(`tasks-${index}-allowed-ports`)}>{text(lang, 'editor.allowedPorts')}</label>
                              <input
                                id={fieldId(`tasks-${index}-allowed-ports`)}
                                className="form-input audit-plan-code"
                                type="text"
                                autoComplete="off"
                                spellCheck={false}
                                value={task.allowedPorts}
                                placeholder={text(lang, 'editor.allowedPortsPlaceholder')}
                                onChange={(event) => updateTask(index, (current) => applyExposedPortsField(current, 'allowedPorts', event.target.value))}
                                disabled={disabled}
                                {...ariaFor(`${taskPath}.args.allowed_ports`, fieldId(`tasks-${index}-allowed-ports`))}
                              />
                              {renderIssue(`${taskPath}.args.allowed_ports`, fieldId(`tasks-${index}-allowed-ports`))}
                            </div>
                            <div className="audit-plan-field">
                              <label htmlFor={fieldId(`tasks-${index}-${EXPOSED_PORTS_COUNT_FIELD.yaml}`)}>{text(lang, 'editor.exposedPortsMediumCount')}</label>
                              <input
                                id={fieldId(`tasks-${index}-${EXPOSED_PORTS_COUNT_FIELD.yaml}`)}
                                className="form-input audit-plan-code"
                                type="text"
                                inputMode="numeric"
                                autoComplete="off"
                                value={task[EXPOSED_PORTS_COUNT_FIELD.key]}
                                placeholder={text(lang, 'editor.defaultValue', { value: EXPOSED_PORTS_COUNT_FIELD.defaultValue })}
                                onChange={(event) => updateTask(index, (current) => applyExposedPortsField(current, 'exposedPortsMediumCount', event.target.value))}
                                disabled={disabled}
                                {...ariaFor(`${taskPath}.args.${EXPOSED_PORTS_COUNT_FIELD.yaml}`, fieldId(`tasks-${index}-${EXPOSED_PORTS_COUNT_FIELD.yaml}`))}
                              />
                              {renderIssue(`${taskPath}.args.${EXPOSED_PORTS_COUNT_FIELD.yaml}`, fieldId(`tasks-${index}-${EXPOSED_PORTS_COUNT_FIELD.yaml}`))}
                            </div>
                          </div>
                          <small className="audit-plan-hint">{text(lang, 'editor.exposedPortsHint')}</small>
                        </>
                      )}
                      {task.kind === 'persistence_check' && (
                        <>
                          <div className="audit-plan-grid">
                            <div className="audit-plan-field">
                              <label htmlFor={fieldId(`tasks-${index}-${PERSISTENCE_CPU_FIELD.yaml}`)}>{text(lang, 'editor.cpuPercent')}</label>
                              <input
                                id={fieldId(`tasks-${index}-${PERSISTENCE_CPU_FIELD.yaml}`)}
                                className="form-input audit-plan-code"
                                type="text"
                                inputMode="numeric"
                                autoComplete="off"
                                value={task[PERSISTENCE_CPU_FIELD.key]}
                                placeholder={text(lang, 'editor.defaultValue', { value: PERSISTENCE_CPU_FIELD.defaultValue })}
                                onChange={(event) => updateTask(index, (current) => applyPersistenceCpuField(current, event.target.value))}
                                disabled={disabled}
                                {...ariaFor(`${taskPath}.args.${PERSISTENCE_CPU_FIELD.yaml}`, fieldId(`tasks-${index}-${PERSISTENCE_CPU_FIELD.yaml}`))}
                              />
                              {renderIssue(`${taskPath}.args.${PERSISTENCE_CPU_FIELD.yaml}`, fieldId(`tasks-${index}-${PERSISTENCE_CPU_FIELD.yaml}`))}
                            </div>
                          </div>
                          <small className="audit-plan-hint">{text(lang, 'editor.cpuPercentHint')}</small>
                        </>
                      )}
                      {isProductionCheckId(task.kind) && (() => {
                        const prod = task as ProductionTaskDraft;
                        const contract = PRODUCTION_CHECK_CONTRACTS[prod.kind];
                        const targetId = fieldId(`tasks-${index}-target`);
                        const targetPath = `${taskPath}.args.target`;
                        const expectedId = fieldId(`tasks-${index}-expected`);
                        const expectedPath = `${taskPath}.args.expected`;
                        const limitId = fieldId(`tasks-${index}-limit`);
                        const limitPath = `${taskPath}.args.limit`;
                        return (
                          <>
                            <div className="audit-plan-auth-note" role="note">
                              {text(lang, 'editor.productionAuthNote')}
                            </div>
                            <div className="audit-plan-grid">
                              {contract.hasTarget && (
                                <div className="audit-plan-field">
                                  <label htmlFor={targetId}>{text(lang, 'editor.productionTarget')}</label>
                                  {prod.kind === 'kernel_policy' ? (
                                    <select
                                      id={targetId}
                                      className="form-input audit-plan-code"
                                      value={prod.target}
                                      onChange={(event) => updateTask(index, (current) => applyProductionField(current, 'target', event.target.value))}
                                      disabled={disabled}
                                      {...ariaFor(targetPath, targetId)}
                                    >
                                      <option value="">{text(lang, 'editor.productionSelectPlaceholder')}</option>
                                      {productionTargetOptions(prod.target).map((option) => (
                                        <option key={option} value={option}>{option}</option>
                                      ))}
                                    </select>
                                  ) : (
                                    <input
                                      id={targetId}
                                      className="form-input audit-plan-code"
                                      type="text"
                                      spellCheck={false}
                                      autoComplete="off"
                                      value={prod.target}
                                      placeholder={text(lang, `editor.productionTargetPlaceholder.${prod.kind}`)}
                                      onChange={(event) => updateTask(index, (current) => applyProductionField(current, 'target', event.target.value))}
                                      disabled={disabled}
                                      {...ariaFor(targetPath, targetId)}
                                    />
                                  )}
                                  {renderIssue(targetPath, targetId)}
                                  <small className="audit-plan-hint">
                                    {text(lang, `editor.productionTargetHint.${prod.kind}`)}
                                  </small>
                                </div>
                              )}
                              {contract.hasExpected && (
                                <div className="audit-plan-field">
                                  <label htmlFor={expectedId}>{text(lang, 'editor.productionExpected')}</label>
                                  {prod.kind === 'critical_services' || prod.kind === 'kernel_policy' ? (
                                    <select
                                      id={expectedId}
                                      className="form-input audit-plan-code"
                                      value={prod.expected}
                                      onChange={(event) => updateTask(index, (current) => applyProductionField(current, 'expected', event.target.value))}
                                      disabled={disabled}
                                      {...ariaFor(expectedPath, expectedId)}
                                    >
                                      <option value="">{text(lang, 'editor.productionSelectPlaceholder')}</option>
                                      {productionExpectedOptions(prod.kind, prod.target, prod.expected).map((option) => (
                                        <option key={option} value={option}>{option}</option>
                                      ))}
                                    </select>
                                  ) : (
                                    <input
                                      id={expectedId}
                                      className="form-input audit-plan-code"
                                      type="text"
                                      spellCheck={false}
                                      autoComplete="off"
                                      value={prod.expected}
                                      placeholder={text(lang, 'editor.productionExpectedPlaceholder.digest')}
                                      onChange={(event) => updateTask(index, (current) => applyProductionField(current, 'expected', event.target.value))}
                                      disabled={disabled}
                                      {...ariaFor(expectedPath, expectedId)}
                                    />
                                  )}
                                  {renderIssue(expectedPath, expectedId)}
                                  <small className="audit-plan-hint">
                                    {text(lang, `editor.productionExpectedHint.${prod.kind}`)}
                                  </small>
                                </div>
                              )}
                              {contract.limit && (
                                <div className="audit-plan-field">
                                  <label htmlFor={limitId}>{text(lang, LIMIT_LABEL_KEYS[contract.limit.unitKey])}</label>
                                  <input
                                    id={limitId}
                                    className="form-input audit-plan-code"
                                    type="text"
                                    inputMode="numeric"
                                    autoComplete="off"
                                    value={prod.limit}
                                    placeholder={text(lang, 'editor.defaultValue', { value: contract.limit.defaultValue })}
                                    onChange={(event) => updateTask(index, (current) => applyProductionField(current, 'limit', event.target.value))}
                                    disabled={disabled}
                                    {...ariaFor(limitPath, limitId)}
                                  />
                                  {renderIssue(limitPath, limitId)}
                                  <small className="audit-plan-hint">
                                    {text(lang, 'editor.productionLimitHint', {
                                      min: contract.limit.min,
                                      max: contract.limit.max,
                                      defaultValue: contract.limit.defaultValue,
                                    })}
                                  </small>
                                </div>
                              )}
                            </div>
                          </>
                        );
                      })()}
                    </>
                  )}

                  <div className="audit-plan-field">
                    <label htmlFor={whenId}>{text(lang, 'editor.when')}</label>
                    <textarea
                      id={whenId}
                      className="form-input audit-plan-code audit-plan-textarea"
                      rows={2}
                      value={task.when}
                      placeholder={text(lang, 'editor.whenPlaceholder')}
                      spellCheck={false}
                      onChange={(event) => {
                        const value = event.target.value;
                        updateTask(index, (current) => patchCommon(current, {
                          when: value,
                          whenPresent: value !== '',
                        }));
                      }}
                      disabled={disabled}
                      {...ariaFor(whenPath, whenId)}
                    />
                    {renderIssue(whenPath, whenId)}
                    <small className="audit-plan-hint">
                      {text(lang, 'editor.whenHint')}
                    </small>
                  </div>

                  {task.kind === 'service_status' && (
                    <>
                      <div className="audit-plan-field">
                        <label htmlFor={fieldId(`tasks-${index}-pass-when`)}>{text(lang, 'editor.passWhen')}</label>
                        <textarea
                          id={fieldId(`tasks-${index}-pass-when`)}
                          className="form-input audit-plan-code audit-plan-textarea"
                          rows={2}
                          value={task.passWhen}
                          placeholder={text(lang, 'editor.passWhenPlaceholder')}
                          spellCheck={false}
                          onChange={(event) => updateTask(index, (current) => (
                            current.kind === 'service_status'
                              ? { ...current, passWhen: event.target.value }
                              : current
                          ))}
                          disabled={disabled}
                          {...ariaFor(`${taskPath}.audit.pass_when`, fieldId(`tasks-${index}-pass-when`))}
                        />
                        {renderIssue(`${taskPath}.audit.pass_when`, fieldId(`tasks-${index}-pass-when`))}
                        <small className="audit-plan-hint">{text(lang, 'editor.passWhenHint')}</small>
                      </div>

                      <div className="audit-plan-grid">
                        <div className="audit-plan-field">
                          <label htmlFor={fieldId(`tasks-${index}-severity`)}>{text(lang, 'editor.severity')}</label>
                          <select
                            id={fieldId(`tasks-${index}-severity`)}
                            className="form-input"
                            value={task.severity}
                            onChange={(event) => updateTask(index, (current) => (
                              current.kind === 'service_status'
                                ? { ...current, severity: event.target.value as AuditSeverity }
                                : current
                            ))}
                            disabled={disabled}
                          >
                            {SEVERITIES.map((severity) => (
                              <option key={severity} value={severity}>
                                {text(lang, `editor.severity.${severity}`)}
                              </option>
                            ))}
                          </select>
                          {renderIssue(`${taskPath}.audit.severity`, fieldId(`tasks-${index}-severity`))}
                        </div>
                      </div>

                      <div className="audit-plan-field">
                        <label htmlFor={fieldId(`tasks-${index}-recommendation`)}>{text(lang, 'editor.recommendation')}</label>
                        <textarea
                          id={fieldId(`tasks-${index}-recommendation`)}
                          className="form-input audit-plan-textarea"
                          rows={2}
                          value={task.recommendation}
                          placeholder={text(lang, 'editor.recommendationPlaceholder')}
                          onChange={(event) => updateTask(index, (current) => (
                            current.kind === 'service_status'
                              ? { ...current, recommendation: event.target.value, recommendationPresent: true }
                              : current
                          ))}
                          disabled={disabled}
                          {...ariaFor(`${taskPath}.audit.recommendation`, fieldId(`tasks-${index}-recommendation`))}
                        />
                        {renderIssue(`${taskPath}.audit.recommendation`, fieldId(`tasks-${index}-recommendation`))}
                        <small className="audit-plan-hint">{text(lang, 'editor.recommendationHint')}</small>
                      </div>
                    </>
                  )}
                  </div>
                </section>
              );
            })}
            <div className="audit-plan-add-check">
              <label htmlFor={addSelectId}>{text(lang, 'editor.addCheck')}</label>
              <div className="audit-plan-add-row">
                <select
                  id={addSelectId}
                  className="form-input"
                  value={selectedAddCheck}
                  onChange={(event) => setSelectedAddCheck(event.target.value)}
                  disabled={disabled || draft.tasks.length >= MAX_AUDIT_PLAN_TASKS}
                  aria-describedby={`${addSelectId}-hint`}
                >
                  {BUILTIN_CHECK_CATEGORIES.map((category) => {
                    const checks = builtinChecksInCategory(category.id);
                    const includeServiceStatus = category.id === 'app_business';
                    if (checks.length === 0 && !includeServiceStatus) return null;
                    return (
                      <optgroup key={category.id} label={category.label[lang]}>
                        {checks.map((check) => (
                          <option key={check.id} value={check.id}>
                            {check.label[lang]} ({check.id})
                          </option>
                        ))}
                        {includeServiceStatus && (
                          <option value={ADD_SERVICE_STATUS_OPTION}>
                            {text(lang, 'editor.serviceStatus')} ({SERVICE_STATUS_TYPE})
                          </option>
                        )}
                      </optgroup>
                    );
                  })}
                </select>
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  onClick={handleAddSelected}
                  disabled={disabled || draft.tasks.length >= MAX_AUDIT_PLAN_TASKS}
                >
                  {text(lang, 'editor.addSelected')}
                </button>
              </div>
              <small className="audit-plan-hint" id={`${addSelectId}-hint`}>
                {selectedBuiltinMeta
                  ? selectedBuiltinMeta.description[lang]
                  : text(lang, 'editor.serviceStatusDesc')}
              </small>
            </div>
          </div>
        </div>
      ) : (
        <div
          className="audit-plan-yaml-pane"
          id={yamlPanelId}
          role="tabpanel"
          aria-labelledby={yamlTabId}
        >
          {!parsed.ok && (
            <div className="audit-plan-alert audit-plan-alert-danger" role="alert">
              <strong>{text(lang, 'editor.yamlFallbackTitle')}</strong>
              <p>{text(lang, 'editor.yamlFallbackDesc')}</p>
              <p>{issueText(lang, parsed.error)}</p>
            </div>
          )}
          <div className="audit-plan-field">
            <label htmlFor={yamlInputId}>{text(lang, 'editor.yamlLabel')}</label>
            <textarea
              id={yamlInputId}
              className="form-input audit-plan-code audit-plan-yaml"
              rows={18}
              value={source}
              spellCheck={false}
              autoCapitalize="off"
              autoComplete="off"
              onChange={(event) => onChange(event.target.value)}
              disabled={disabled}
              aria-describedby={`${yamlInputId}-hint`}
            />
            <small className="audit-plan-hint" id={`${yamlInputId}-hint`}>
              {text(lang, 'editor.yamlHint')}
            </small>
          </div>
        </div>
      )}
    </section>
  );
}
