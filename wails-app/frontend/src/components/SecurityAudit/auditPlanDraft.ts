import * as yaml from 'js-yaml';

// 生产方案八项按需检查（§7.3）的契约常量、类型与纯校验工具。
// 内联在 auditPlanDraft.ts 以同时兼容 tsconfig moduleResolution: "Node"
// 与 Node 26 原生 ESM 类型剥离直接导入。
export const PRODUCTION_CHECK_IDS = [
  'certificate_expiry',
  'container_policy',
  'critical_services',
  'backup_freshness',
  'kernel_policy',
  'startup_drift',
  'log_anomalies',
  'ssh_authorization_drift',
] as const;

export type ProductionCheckId = typeof PRODUCTION_CHECK_IDS[number];

export const KERNEL_POLICY_TARGETS = [
  'kernel.randomize_va_space',
  'kernel.kptr_restrict',
  'net.ipv4.ip_forward',
  'fs.protected_symlinks',
  'fs.protected_hardlinks',
] as const;

export type KernelPolicyTarget = typeof KERNEL_POLICY_TARGETS[number];

export const KERNEL_POLICY_ALLOWED_EXPECTED: Record<KernelPolicyTarget, readonly string[]> = {
  'kernel.randomize_va_space': ['0', '1', '2'],
  'kernel.kptr_restrict': ['0', '1', '2'],
  'net.ipv4.ip_forward': ['0', '1'],
  'fs.protected_symlinks': ['0', '1'],
  'fs.protected_hardlinks': ['0', '1'],
};

export const CRITICAL_SERVICE_EXPECTED_VALUES = ['active', 'inactive'] as const;

export interface ProductionCheckContract {
  id: ProductionCheckId;
  hasTarget: boolean;
  targetRequiredWhenEnabled: boolean;
  hasExpected: boolean;
  expectedRequiredWhenEnabled: boolean;
  limit?: {
    min: number;
    max: number;
    defaultValue: number;
    unitKey: 'days' | 'hours' | 'minutes';
  };
}

export const PRODUCTION_CHECK_CONTRACTS: Record<ProductionCheckId, ProductionCheckContract> = {
  certificate_expiry: {
    id: 'certificate_expiry',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: false,
    expectedRequiredWhenEnabled: false,
    limit: { min: 1, max: 3650, defaultValue: 30, unitKey: 'days' },
  },
  container_policy: {
    id: 'container_policy',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: false,
    expectedRequiredWhenEnabled: false,
  },
  critical_services: {
    id: 'critical_services',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: true,
    expectedRequiredWhenEnabled: true,
  },
  backup_freshness: {
    id: 'backup_freshness',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: false,
    expectedRequiredWhenEnabled: false,
    limit: { min: 1, max: 87600, defaultValue: 24, unitKey: 'hours' },
  },
  kernel_policy: {
    id: 'kernel_policy',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: true,
    expectedRequiredWhenEnabled: true,
  },
  startup_drift: {
    id: 'startup_drift',
    hasTarget: false,
    targetRequiredWhenEnabled: false,
    hasExpected: true,
    expectedRequiredWhenEnabled: false,
  },
  log_anomalies: {
    id: 'log_anomalies',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: false,
    expectedRequiredWhenEnabled: false,
    limit: { min: 1, max: 1440, defaultValue: 60, unitKey: 'minutes' },
  },
  ssh_authorization_drift: {
    id: 'ssh_authorization_drift',
    hasTarget: true,
    targetRequiredWhenEnabled: true,
    hasExpected: true,
    expectedRequiredWhenEnabled: false,
  },
};

const PRODUCTION_CHECK_ID_SET = new Set<string>(PRODUCTION_CHECK_IDS);
const KERNEL_POLICY_TARGET_SET = new Set<string>(KERNEL_POLICY_TARGETS);
const CRITICAL_SERVICE_EXPECTED_SET = new Set<string>(CRITICAL_SERVICE_EXPECTED_VALUES);

export const MAX_PRODUCTION_ARG_RUNES = 512;
const SHA256_LOWER_HEX_PATTERN = /^[0-9a-f]{64}$/;
const CONTAINER_TARGET_PATTERN = /^(?:docker|podman):[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;
const SERVICE_UNIT_PATTERN = /^[A-Za-z0-9][A-Za-z0-9@._:-]{0,246}\.service$/;
const SSH_SERVICE_UNIT_PATTERN = /^(?:sshd?|openssh-server)(?:@.*)?\.service$/i;

export function isProductionCheckId(value: string): value is ProductionCheckId {
  return PRODUCTION_CHECK_ID_SET.has(value);
}

function isKernelPolicyTarget(value: string): value is KernelPolicyTarget {
  return KERNEL_POLICY_TARGET_SET.has(value);
}

export function allowedKernelExpectedValues(target: string): readonly string[] {
  if (isKernelPolicyTarget(target)) {
    return KERNEL_POLICY_ALLOWED_EXPECTED[target];
  }
  return ['0', '1', '2'];
}

function productionAllowedArgs(id: ProductionCheckId): Set<string> {
  const contract = PRODUCTION_CHECK_CONTRACTS[id];
  const fields = new Set<string>(['check']);
  if (contract.hasTarget) fields.add('target');
  if (contract.hasExpected) fields.add('expected');
  if (contract.limit) fields.add('limit');
  return fields;
}

function isValidAbsolutePath(value: string): boolean {
  return value.startsWith('/') && value.trim() === value
    && !/^\/(proc|sys|dev)(\/|$)/.test(value)
    && !hasControlCharacter(value)
    && value.slice(1).split('/').every(segment => segment !== '' && segment !== '.' && segment !== '..');
}

function isValidCertificatePemPath(value: string): boolean {
  return isValidAbsolutePath(value) && /\.(pem|crt)$/i.test(value);
}

function isValidAuthorizedKeysPath(value: string): boolean {
  return isValidAbsolutePath(value) && value.endsWith('/authorized_keys');
}

function isValidContainerTarget(value: string): boolean {
  return CONTAINER_TARGET_PATTERN.test(value);
}

function isValidServiceUnit(value: string): boolean {
  return SERVICE_UNIT_PATTERN.test(value) && !value.includes('..') && !value.endsWith('@.service');
}

function isSshServiceUnit(value: string): boolean {
  return SSH_SERVICE_UNIT_PATTERN.test(value);
}

function isValidCriticalServiceExpected(value: string): boolean {
  return CRITICAL_SERVICE_EXPECTED_SET.has(value);
}

function isValidSha256LowerHex(value: string): boolean {
  return SHA256_LOWER_HEX_PATTERN.test(value);
}

export type AuditSeverity = 'high' | 'medium' | 'low';

export interface AuditPlanIssue {
  path: string;
  code: string;
  params?: Record<string, string | number>;
}

export interface AuditTaskCommon {
  name: string;
  auditId: string;
  enabled: boolean;
  enabledPresent: boolean;
  when: string;
  whenPresent: boolean;
}

export const BUILTIN_CHECK_IDS = [
  'ssh_config',
  'ssh_bruteforce',
  'exposed_ports',
  'firewall_fail2ban',
  'privileged_accounts',
  'persistence_check',
  'system_health',
  'pending_updates',
  'file_permissions',
  'account_policy',
  'os_lifecycle',
  'time_sync',
  'mandatory_access',
  'audit_logging',
  'filesystem_health',
  'reboot_required',
  ...PRODUCTION_CHECK_IDS,
] as const;

export type BuiltinCheckId = typeof BUILTIN_CHECK_IDS[number];
export type SimpleBuiltinCheckId = Exclude<
  BuiltinCheckId,
  'system_health' | 'ssh_bruteforce' | 'exposed_ports' | 'persistence_check' | ProductionCheckId
>;

export interface SystemHealthTaskDraft extends AuditTaskCommon {
  kind: 'system_health';
  diskMediumPercent: string;
  diskHighPercent: string;
  memMediumPercent: string;
  memHighPercent: string;
}

export interface SshBruteforceTaskDraft extends AuditTaskCommon {
  kind: 'ssh_bruteforce';
  sshBruteforceMedium: string;
  sshBruteforceHigh: string;
}

export interface ExposedPortsTaskDraft extends AuditTaskCommon {
  kind: 'exposed_ports';
  allowedPorts: string;
  allowedPortsPresent: boolean;
  exposedPortsMediumCount: string;
}

export interface PersistenceCheckTaskDraft extends AuditTaskCommon {
  kind: 'persistence_check';
  highCpuPercent: string;
}

export interface ProductionTaskDraft extends AuditTaskCommon {
  kind: ProductionCheckId;
  target: string;
  targetPresent: boolean;
  expected: string;
  expectedPresent: boolean;
  limit: string;
}

export interface SimpleBuiltinTaskDraft extends AuditTaskCommon {
  kind: SimpleBuiltinCheckId;
}

export type BuiltinTaskDraft =
  | SystemHealthTaskDraft
  | SshBruteforceTaskDraft
  | ExposedPortsTaskDraft
  | PersistenceCheckTaskDraft
  | ProductionTaskDraft
  | SimpleBuiltinTaskDraft;

export interface ServiceStatusTaskDraft extends AuditTaskCommon {
  kind: 'service_status';
  unit: string;
  passWhen: string;
  severity: AuditSeverity;
  recommendation: string;
  recommendationPresent: boolean;
}

export type AuditPlanTaskDraft = BuiltinTaskDraft | ServiceStatusTaskDraft;

export interface AuditPlanDraft {
  name: string;
  tasks: AuditPlanTaskDraft[];
}

export type AuditPlanParseResult =
  | { ok: true; draft: AuditPlanDraft }
  | { ok: false; error: AuditPlanIssue };

export type SerializeAuditPlanResult =
  | { ok: true; source: string }
  | { ok: false; issues: AuditPlanIssue[] };

export const MAX_AUDIT_PLAN_SOURCE_BYTES = 1 << 20;
export const MAX_AUDIT_PLAN_TASKS = 128;
export const MAX_CEL_BYTES = 4096;
export const MAX_NAME_RUNES = 256;
export const MAX_RECOMMENDATION_RUNES = 1024;
export const MAX_UNIT_RUNES = 256;
export const MAX_ALLOWED_PORTS = 128;
export const AUDIT_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;
export const SYSTEM_HEALTH_TYPE = 'audit_check';
export const SERVICE_STATUS_TYPE = 'fleetkite/service-status';
export const DEFAULT_SERVICE_STATUS_UNIT = 'nginx.service';
export const DEFAULT_SERVICE_STATUS_PASS_WHEN = "result.exists && result.activeState == 'active'";
export const DEFAULT_SERVICE_STATUS_SEVERITY: AuditSeverity = 'medium';
export const ALLOWED_WHEN_HOST_FIELDS = ['host.name', 'host.id', 'host.ip', 'host.port', 'host.user'] as const;
export const ALLOWED_WHEN_HOST_FIELD_NAMES = new Set<string>(['name', 'id', 'ip', 'port', 'user']);
export const SEVERITIES: readonly AuditSeverity[] = ['high', 'medium', 'low'];

export const HEALTH_THRESHOLD_FIELDS = [
  { key: 'diskMediumPercent', yaml: 'disk_medium_percent', defaultValue: 80 },
  { key: 'diskHighPercent', yaml: 'disk_high_percent', defaultValue: 90 },
  { key: 'memMediumPercent', yaml: 'mem_medium_percent', defaultValue: 85 },
  { key: 'memHighPercent', yaml: 'mem_high_percent', defaultValue: 95 },
] as const;

export type HealthThresholdKey = typeof HEALTH_THRESHOLD_FIELDS[number]['key'];

export const SSH_BRUTEFORCE_FIELDS = [
  { key: 'sshBruteforceMedium', yaml: 'ssh_bruteforce_medium', defaultValue: 20 },
  { key: 'sshBruteforceHigh', yaml: 'ssh_bruteforce_high', defaultValue: 200 },
] as const;

export type SshBruteforceFieldKey = typeof SSH_BRUTEFORCE_FIELDS[number]['key'];

export const EXPOSED_PORTS_COUNT_FIELD = {
  key: 'exposedPortsMediumCount',
  yaml: 'exposed_ports_medium_count',
  defaultValue: 8,
} as const;

export const PERSISTENCE_CPU_FIELD = {
  key: 'highCpuPercent',
  yaml: 'high_cpu_percent',
  defaultValue: 85,
} as const;

const BUILTIN_CHECK_ID_SET = new Set<string>(BUILTIN_CHECK_IDS);

export function isBuiltinCheckId(value: string): value is BuiltinCheckId {
  return BUILTIN_CHECK_ID_SET.has(value);
}

type PlainRecord = Record<string, unknown>;
type Outcome<T> = { ok: true; value: T } | { ok: false; error: AuditPlanIssue };

type YamlEventRecord = Record<string, unknown>;
interface YamlRuntime {
  load(input: string, options?: Record<string, unknown>): unknown;
  dump(value: unknown, options?: Record<string, unknown>): string;
  parseEvents?: (input: string, options?: Record<string, unknown>) => YamlEventRecord[];
  EVENT_ID?: Record<string, unknown>;
}

const yamlRuntime = yaml as unknown as YamlRuntime;

const ROOT_FIELDS = new Set(['plays']);
const PLAY_FIELDS = new Set(['name', 'hosts', 'gather_facts', 'tasks']);
const TASK_FIELDS = new Set(['name', 'type', 'args', 'audit', 'when']);
const SIMPLE_BUILTIN_ARGS_FIELDS = new Set(['check']);
const BUILTIN_ARGS_FIELDS: Record<BuiltinCheckId, Set<string>> = {
  ssh_config: SIMPLE_BUILTIN_ARGS_FIELDS,
  ssh_bruteforce: new Set([
    'check',
    ...SSH_BRUTEFORCE_FIELDS.map((field) => field.yaml),
  ]),
  exposed_ports: new Set([
    'check',
    'allowed_ports',
    EXPOSED_PORTS_COUNT_FIELD.yaml,
  ]),
  firewall_fail2ban: SIMPLE_BUILTIN_ARGS_FIELDS,
  privileged_accounts: SIMPLE_BUILTIN_ARGS_FIELDS,
  persistence_check: new Set(['check', PERSISTENCE_CPU_FIELD.yaml]),
  system_health: new Set([
    'check',
    ...HEALTH_THRESHOLD_FIELDS.map((field) => field.yaml),
  ]),
  pending_updates: SIMPLE_BUILTIN_ARGS_FIELDS,
  file_permissions: SIMPLE_BUILTIN_ARGS_FIELDS,
  account_policy: SIMPLE_BUILTIN_ARGS_FIELDS,
  os_lifecycle: SIMPLE_BUILTIN_ARGS_FIELDS,
  time_sync: SIMPLE_BUILTIN_ARGS_FIELDS,
  mandatory_access: SIMPLE_BUILTIN_ARGS_FIELDS,
  audit_logging: SIMPLE_BUILTIN_ARGS_FIELDS,
  filesystem_health: SIMPLE_BUILTIN_ARGS_FIELDS,
  reboot_required: SIMPLE_BUILTIN_ARGS_FIELDS,
  certificate_expiry: productionAllowedArgs('certificate_expiry'),
  container_policy: productionAllowedArgs('container_policy'),
  critical_services: productionAllowedArgs('critical_services'),
  backup_freshness: productionAllowedArgs('backup_freshness'),
  kernel_policy: productionAllowedArgs('kernel_policy'),
  startup_drift: productionAllowedArgs('startup_drift'),
  log_anomalies: productionAllowedArgs('log_anomalies'),
  ssh_authorization_drift: productionAllowedArgs('ssh_authorization_drift'),
};
const SERVICE_ARGS_FIELDS = new Set(['unit']);
const BUILTIN_AUDIT_FIELDS = new Set(['id', 'enabled']);
const SERVICE_AUDIT_FIELDS = new Set(['id', 'enabled', 'pass_when', 'severity', 'recommendation']);
const BUILTIN_FORBIDDEN_AUDIT_FIELDS = new Set(['pass_when', 'severity', 'recommendation']);

const CEL_KEYWORDS = new Set(['true', 'false', 'null', 'in']);
const CEL_GLOBAL_FUNCTIONS = new Set([
  'has', 'size', 'all', 'exists', 'exists_one', 'map', 'filter',
  'int', 'uint', 'double', 'string', 'bytes', 'bool', 'timestamp', 'duration',
  'matches', 'type', 'dyn', 'list', 'map', 'optional',
]);

function isPlainRecord(value: unknown): value is PlainRecord {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

function hasKey(record: PlainRecord, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(record, key);
}

function firstUnknownKey(record: PlainRecord, allowed: Set<string>): string | null {
  for (const key of Object.keys(record)) {
    if (!allowed.has(key)) return key;
  }
  return null;
}

function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

function runeLength(value: string): number {
  return Array.from(value).length;
}

function containsTemplate(value: string): boolean {
  return value.includes('{{') || value.includes('{%');
}

function hasControlCharacter(value: string): boolean {
  return /[\u0000-\u001f\u007f-\u009f]/.test(value);
}

function failure(path: string, code: string, params?: Record<string, string | number>): Outcome<never> {
  return { ok: false, error: params ? { path, code, params } : { path, code } };
}

function parseFailure(path: string, code: string, params?: Record<string, string | number>): AuditPlanParseResult {
  return { ok: false, error: params ? { path, code, params } : { path, code } };
}

function errorLocation(error: unknown): { line: number; column: number } | null {
  if (typeof error !== 'object' || error === null) return null;
  const mark = (error as { mark?: { line?: unknown; column?: unknown } }).mark;
  if (mark && typeof mark.line === 'number' && typeof mark.column === 'number') {
    return { line: mark.line + 1, column: mark.column + 1 };
  }
  return null;
}

function yamlFailure(error: unknown): AuditPlanParseResult {
  const message = error instanceof Error ? error.message : '';
  let code = 'yaml.syntax';
  if (/duplicat(?:e|ed).*key|mapping key/i.test(message)) code = 'yaml.duplicateKey';
  else if (/single document|multiple document/i.test(message)) code = 'yaml.multipleDocuments';
  else if (/alias|anchor/i.test(message)) code = 'yaml.anchorsOrAliases';
  else if (/nesting|depth|maxDepth/i.test(message)) code = 'yaml.tooDeep';
  else if (/empty|no content/i.test(message)) code = 'yaml.empty';
  const location = errorLocation(error);
  if (location) return parseFailure('plan', code, location);
  return parseFailure('plan', code);
}

function assertNoTemplate(value: string, path: string): Outcome<null> {
  if (containsTemplate(value)) return failure(path, 'text.template');
  return { ok: true, value: null };
}

function parseThresholdScalar(value: unknown, path: string, field: string): Outcome<string> {
  if (typeof value !== 'number' || !Number.isFinite(value) || !Number.isInteger(value)) {
    return failure(path, 'task.thresholdType', { field });
  }
  return { ok: true, value: String(value) };
}

function parsePortListScalar(value: unknown, path: string): Outcome<{ text: string; present: boolean }> {
  if (!Array.isArray(value)) {
    return failure(path, 'task.portsType', { field: 'allowed_ports' });
  }
  const ports: string[] = [];
  for (const entry of value) {
    if (typeof entry !== 'number' || !Number.isFinite(entry) || !Number.isInteger(entry)) {
      return failure(path, 'task.portsType', { field: 'allowed_ports' });
    }
    ports.push(String(entry));
  }
  return { ok: true, value: { text: ports.join(', '), present: true } };
}

function checkBuiltinAuditFields(audit: PlainRecord, basePath: string): Outcome<null> {
  const unknownAudit = firstUnknownKey(audit, BUILTIN_AUDIT_FIELDS);
  if (unknownAudit !== null) {
    const code = BUILTIN_FORBIDDEN_AUDIT_FIELDS.has(unknownAudit)
      ? 'task.auditBuiltinField'
      : 'task.auditUnknownField';
    return failure(`${basePath}.audit`, code, { field: unknownAudit });
  }
  return { ok: true, value: null };
}

function parseTask(raw: unknown, index: number): Outcome<AuditPlanTaskDraft> {
  const basePath = `tasks.${index}`;
  if (!isPlainRecord(raw)) return failure(basePath, 'task.notMapping');
  const unknownTask = firstUnknownKey(raw, TASK_FIELDS);
  if (unknownTask !== null) return failure(basePath, 'task.unknownField', { field: unknownTask });

  if (!hasKey(raw, 'name')) return failure(`${basePath}.name`, 'task.missing', { field: 'name' });
  if (typeof raw.name !== 'string') return failure(`${basePath}.name`, 'task.nameType');
  const nameTemplate = assertNoTemplate(raw.name, `${basePath}.name`);
  if (!nameTemplate.ok) return nameTemplate;
  const name = raw.name;

  if (!hasKey(raw, 'type')) return failure(`${basePath}.type`, 'task.missing', { field: 'type' });
  if (typeof raw.type !== 'string') return failure(`${basePath}.type`, 'task.typeType');
  const typeTemplate = assertNoTemplate(raw.type, `${basePath}.type`);
  if (!typeTemplate.ok) return typeTemplate;
  const taskType = raw.type;
  const builtin = taskType === SYSTEM_HEALTH_TYPE;
  const service = taskType === SERVICE_STATUS_TYPE;
  if (!builtin && !service) return failure(`${basePath}.type`, 'task.typeUnsupported');

  if (!hasKey(raw, 'args')) return failure(`${basePath}.args`, 'task.missing', { field: 'args' });
  if (!isPlainRecord(raw.args)) return failure(`${basePath}.args`, 'task.argsMapping');
  const args = raw.args;

  if (!hasKey(raw, 'audit')) return failure(`${basePath}.audit`, 'task.missing', { field: 'audit' });
  if (!isPlainRecord(raw.audit)) return failure(`${basePath}.audit`, 'task.auditMapping');
  const audit = raw.audit;

  const whenPresent = hasKey(raw, 'when');
  let when = '';
  if (whenPresent) {
    if (typeof raw.when !== 'string') return failure(`${basePath}.when`, 'task.whenType');
    const whenTemplate = assertNoTemplate(raw.when, `${basePath}.when`);
    if (!whenTemplate.ok) return whenTemplate;
    when = raw.when;
  }

  if (!hasKey(audit, 'id')) return failure(`${basePath}.audit.id`, 'task.missing', { field: 'audit.id' });
  if (typeof audit.id !== 'string') return failure(`${basePath}.audit.id`, 'task.auditIdType');
  const idTemplate = assertNoTemplate(audit.id, `${basePath}.audit.id`);
  if (!idTemplate.ok) return idTemplate;
  const auditId = audit.id;

  let enabled = true;
  let enabledPresent = false;
  if (hasKey(audit, 'enabled')) {
    if (typeof audit.enabled !== 'boolean') return failure(`${basePath}.audit.enabled`, 'task.enabledType');
    enabled = audit.enabled;
    enabledPresent = true;
  }

  if (builtin) {
    if (!hasKey(args, 'check')) return failure(`${basePath}.args.check`, 'task.checkMissing');
    if (typeof args.check !== 'string') {
      return failure(`${basePath}.args.check`, 'task.checkUnsupported', { check: typeof args.check });
    }
    const checkTemplate = assertNoTemplate(args.check, `${basePath}.args.check`);
    if (!checkTemplate.ok) return checkTemplate;
    const checkId = args.check;
    if (!isBuiltinCheckId(checkId)) {
      const shownCheck = checkId.length > 128 ? `${checkId.slice(0, 128)}…` : checkId;
      return failure(`${basePath}.args.check`, 'task.checkUnsupported', { check: shownCheck });
    }
    const unknownArg = firstUnknownKey(args, BUILTIN_ARGS_FIELDS[checkId]);
    if (unknownArg !== null) return failure(`${basePath}.args`, 'task.unsupportedArg', { field: unknownArg });

    const common: AuditTaskCommon = { name, auditId, enabled, enabledPresent, when, whenPresent };

    switch (checkId) {
      case 'system_health': {
        const thresholds: Record<HealthThresholdKey, string> = {
          diskMediumPercent: '',
          diskHighPercent: '',
          memMediumPercent: '',
          memHighPercent: '',
        };
        for (const field of HEALTH_THRESHOLD_FIELDS) {
          if (!hasKey(args, field.yaml)) continue;
          const parsed = parseThresholdScalar(args[field.yaml], `${basePath}.args.${field.yaml}`, field.yaml);
          if (!parsed.ok) return parsed;
          thresholds[field.key] = parsed.value;
        }
        const auditCheck = checkBuiltinAuditFields(audit, basePath);
        if (!auditCheck.ok) return auditCheck;
        return {
          ok: true,
          value: { ...common, kind: 'system_health', ...thresholds },
        };
      }
      case 'ssh_bruteforce': {
        const values: Record<SshBruteforceFieldKey, string> = {
          sshBruteforceMedium: '',
          sshBruteforceHigh: '',
        };
        for (const field of SSH_BRUTEFORCE_FIELDS) {
          if (!hasKey(args, field.yaml)) continue;
          const parsed = parseThresholdScalar(args[field.yaml], `${basePath}.args.${field.yaml}`, field.yaml);
          if (!parsed.ok) return parsed;
          values[field.key] = parsed.value;
        }
        const auditCheck = checkBuiltinAuditFields(audit, basePath);
        if (!auditCheck.ok) return auditCheck;
        return {
          ok: true,
          value: { ...common, kind: 'ssh_bruteforce', ...values },
        };
      }
      case 'exposed_ports': {
        let allowedPorts = '';
        let allowedPortsPresent = false;
        if (hasKey(args, 'allowed_ports')) {
          const parsed = parsePortListScalar(args.allowed_ports, `${basePath}.args.allowed_ports`);
          if (!parsed.ok) return parsed;
          allowedPorts = parsed.value.text;
          allowedPortsPresent = parsed.value.present;
        }
        let exposedPortsMediumCount = '';
        if (hasKey(args, EXPOSED_PORTS_COUNT_FIELD.yaml)) {
          const parsed = parseThresholdScalar(
            args[EXPOSED_PORTS_COUNT_FIELD.yaml],
            `${basePath}.args.${EXPOSED_PORTS_COUNT_FIELD.yaml}`,
            EXPOSED_PORTS_COUNT_FIELD.yaml,
          );
          if (!parsed.ok) return parsed;
          exposedPortsMediumCount = parsed.value;
        }
        const auditCheck = checkBuiltinAuditFields(audit, basePath);
        if (!auditCheck.ok) return auditCheck;
        return {
          ok: true,
          value: {
            ...common,
            kind: 'exposed_ports',
            allowedPorts,
            allowedPortsPresent,
            exposedPortsMediumCount,
          },
        };
      }
      case 'persistence_check': {
        let highCpuPercent = '';
        if (hasKey(args, PERSISTENCE_CPU_FIELD.yaml)) {
          const parsed = parseThresholdScalar(
            args[PERSISTENCE_CPU_FIELD.yaml],
            `${basePath}.args.${PERSISTENCE_CPU_FIELD.yaml}`,
            PERSISTENCE_CPU_FIELD.yaml,
          );
          if (!parsed.ok) return parsed;
          highCpuPercent = parsed.value;
        }
        const auditCheck = checkBuiltinAuditFields(audit, basePath);
        if (!auditCheck.ok) return auditCheck;
        return {
          ok: true,
          value: { ...common, kind: 'persistence_check', highCpuPercent },
        };
      }
      default: {
        if (isProductionCheckId(checkId)) {
          const contract = PRODUCTION_CHECK_CONTRACTS[checkId];
          let target = '';
          let targetPresent = false;
          if (contract.hasTarget && hasKey(args, 'target')) {
            if (typeof args.target !== 'string') {
              return failure(`${basePath}.args.target`, 'task.argStringType', { field: 'target' });
            }
            const targetTemplate = assertNoTemplate(args.target, `${basePath}.args.target`);
            if (!targetTemplate.ok) return targetTemplate;
            target = args.target;
            targetPresent = true;
          }
          let expected = '';
          let expectedPresent = false;
          if (contract.hasExpected && hasKey(args, 'expected')) {
            if (typeof args.expected !== 'string') {
              return failure(`${basePath}.args.expected`, 'task.argStringType', { field: 'expected' });
            }
            const expectedTemplate = assertNoTemplate(args.expected, `${basePath}.args.expected`);
            if (!expectedTemplate.ok) return expectedTemplate;
            expected = args.expected;
            expectedPresent = true;
          }
          let limit = '';
          if (contract.limit && hasKey(args, 'limit')) {
            const parsed = parseThresholdScalar(args.limit, `${basePath}.args.limit`, 'limit');
            if (!parsed.ok) return parsed;
            limit = parsed.value;
          }
          const auditCheck = checkBuiltinAuditFields(audit, basePath);
          if (!auditCheck.ok) return auditCheck;
          return {
            ok: true,
            value: {
              ...common,
              kind: checkId,
              target,
              targetPresent,
              expected,
              expectedPresent,
              limit,
            },
          };
        }
        const auditCheck = checkBuiltinAuditFields(audit, basePath);
        if (!auditCheck.ok) return auditCheck;
        return {
          ok: true,
          value: { ...common, kind: checkId },
        };
      }
    }
  }

  const unknownArg = firstUnknownKey(args, SERVICE_ARGS_FIELDS);
  if (unknownArg !== null) return failure(`${basePath}.args`, 'task.unsupportedArg', { field: unknownArg });
  if (!hasKey(args, 'unit')) return failure(`${basePath}.args.unit`, 'task.unitMissing');
  if (typeof args.unit !== 'string') return failure(`${basePath}.args.unit`, 'task.unitType');
  const unitTemplate = assertNoTemplate(args.unit, `${basePath}.args.unit`);
  if (!unitTemplate.ok) return unitTemplate;
  const unit = args.unit;

  const unknownAudit = firstUnknownKey(audit, SERVICE_AUDIT_FIELDS);
  if (unknownAudit !== null) return failure(`${basePath}.audit`, 'task.auditUnknownField', { field: unknownAudit });

  if (!hasKey(audit, 'pass_when')) return failure(`${basePath}.audit.pass_when`, 'task.passWhenMissing');
  if (typeof audit.pass_when !== 'string') return failure(`${basePath}.audit.pass_when`, 'task.passWhenType');
  const passTemplate = assertNoTemplate(audit.pass_when, `${basePath}.audit.pass_when`);
  if (!passTemplate.ok) return passTemplate;
  const passWhen = audit.pass_when;

  if (!hasKey(audit, 'severity')) return failure(`${basePath}.audit.severity`, 'task.severityMissing');
  if (typeof audit.severity !== 'string') return failure(`${basePath}.audit.severity`, 'task.severityType');
  if (audit.severity !== 'high' && audit.severity !== 'medium' && audit.severity !== 'low') {
    return failure(`${basePath}.audit.severity`, 'task.severityUnsupported');
  }
  const severity = audit.severity as AuditSeverity;

  let recommendation = '';
  let recommendationPresent = false;
  if (hasKey(audit, 'recommendation')) {
    if (typeof audit.recommendation !== 'string') {
      return failure(`${basePath}.audit.recommendation`, 'task.recommendationType');
    }
    const recommendationTemplate = assertNoTemplate(audit.recommendation, `${basePath}.audit.recommendation`);
    if (!recommendationTemplate.ok) return recommendationTemplate;
    recommendation = audit.recommendation;
    recommendationPresent = true;
  }

  return {
    ok: true,
    value: {
      kind: 'service_status',
      name,
      auditId,
      enabled,
      enabledPresent,
      when,
      whenPresent,
      unit,
      passWhen,
      severity,
      recommendation,
      recommendationPresent,
    },
  };
}

export function parseAuditPlanSource(source: string): AuditPlanParseResult {
  if (typeof source !== 'string') return parseFailure('plan', 'yaml.empty');
  if (utf8ByteLength(source) > MAX_AUDIT_PLAN_SOURCE_BYTES) return parseFailure('plan', 'yaml.tooLarge');
  if (source.trim() === '') return parseFailure('plan', 'yaml.empty');

  const eventIds = yamlRuntime.EVENT_ID ?? {};
  const aliasType = eventIds.ALIAS ?? 5;
  const documentType = eventIds.DOCUMENT ?? 1;
  let documentCount = 0;
  try {
    const events = yamlRuntime.parseEvents
      ? yamlRuntime.parseEvents(source, { maxDepth: 16 })
      : [];
    for (const event of events) {
      if (event.type === aliasType) return parseFailure('plan', 'yaml.anchorsOrAliases');
      if (typeof event.anchorStart === 'number' && event.anchorStart >= 0) {
        return parseFailure('plan', 'yaml.anchorsOrAliases');
      }
      if (typeof event.tagStart === 'number' && event.tagStart >= 0) {
        return parseFailure('plan', 'yaml.tagsUnsupported');
      }
      if (event.type === documentType) {
        documentCount += 1;
        if (Array.isArray(event.directives) && event.directives.length > 0) {
          return parseFailure('plan', 'yaml.directivesUnsupported');
        }
      }
    }
  } catch (error) {
    return yamlFailure(error);
  }
  if (documentCount > 1) return parseFailure('plan', 'yaml.multipleDocuments');
  if (documentCount === 0) return parseFailure('plan', 'yaml.empty');

  let raw: unknown;
  try {
    raw = yamlRuntime.load(source, { json: false, maxAliases: 0, maxDepth: 16 });
  } catch (error) {
    return yamlFailure(error);
  }
  if (raw === undefined || raw === null) return parseFailure('plan', 'yaml.empty');

  if (!isPlainRecord(raw)) return parseFailure('plan', 'plan.rootMapping');
  const unknownRoot = firstUnknownKey(raw, ROOT_FIELDS);
  if (unknownRoot !== null) return parseFailure('plan', 'plan.unknownField', { field: unknownRoot });
  if (!hasKey(raw, 'plays')) return parseFailure('plays', 'plan.missingPlays');
  if (!Array.isArray(raw.plays)) return parseFailure('plays', 'plan.playsSequence');
  if (raw.plays.length !== 1) return parseFailure('plays', 'plan.singlePlay');

  const rawPlay = raw.plays[0];
  if (!isPlainRecord(rawPlay)) return parseFailure('play', 'play.notMapping');
  const unknownPlay = firstUnknownKey(rawPlay, PLAY_FIELDS);
  if (unknownPlay !== null) return parseFailure('play', 'play.unknownField', { field: unknownPlay });

  let name = '';
  if (hasKey(rawPlay, 'name')) {
    if (typeof rawPlay.name !== 'string') return parseFailure('play.name', 'play.nameType');
    const nameTemplate = assertNoTemplate(rawPlay.name, 'play.name');
    if (!nameTemplate.ok) return parseFailure(nameTemplate.error.path, nameTemplate.error.code);
    name = rawPlay.name;
  }

  if (!hasKey(rawPlay, 'hosts')) return parseFailure('play.hosts', 'play.hostsMissing');
  if (typeof rawPlay.hosts !== 'string') return parseFailure('play.hosts', 'play.hostsType');
  const hostsTemplate = assertNoTemplate(rawPlay.hosts, 'play.hosts');
  if (!hostsTemplate.ok) return parseFailure(hostsTemplate.error.path, hostsTemplate.error.code);
  if (rawPlay.hosts !== 'all') return parseFailure('play.hosts', 'play.hostsUnsupported');

  if (!hasKey(rawPlay, 'gather_facts')) return parseFailure('play.gather_facts', 'play.gatherFactsMissing');
  if (typeof rawPlay.gather_facts !== 'boolean') return parseFailure('play.gather_facts', 'play.gatherFactsType');
  if (rawPlay.gather_facts !== false) return parseFailure('play.gather_facts', 'play.gatherFactsTrue');

  if (!hasKey(rawPlay, 'tasks')) return parseFailure('play.tasks', 'play.tasksMissing');
  if (!Array.isArray(rawPlay.tasks)) return parseFailure('play.tasks', 'play.tasksSequence');
  if (rawPlay.tasks.length > MAX_AUDIT_PLAN_TASKS) {
    return parseFailure('play.tasks', 'play.tasksTooMany', { max: MAX_AUDIT_PLAN_TASKS });
  }

  const tasks: AuditPlanTaskDraft[] = [];
  for (let index = 0; index < rawPlay.tasks.length; index += 1) {
    const parsed = parseTask(rawPlay.tasks[index], index);
    if (!parsed.ok) return { ok: false, error: parsed.error };
    tasks.push(parsed.value);
  }

  return { ok: true, draft: { name, tasks } };
}

interface CelToken {
  kind: 'ident' | 'number' | 'string' | 'op' | 'punct';
  value: string;
}

type CelTokenizeResult = { ok: true; tokens: CelToken[] } | { ok: false };
type CelRuleFailure =
  | { kind: 'hostField'; field: string }
  | { kind: 'unknownIdentifier'; identifier: string }
  | { kind: 'binding'; identifier: string }
  | { kind: 'invalid' };

function scanCelString(expression: string, start: number): number | null {
  const quote = expression[start];
  if (quote !== '"' && quote !== "'") return null;
  const triple = expression.slice(start, start + 3) === quote + quote + quote;
  const delimiter = triple ? quote + quote + quote : quote;
  let index = start + delimiter.length;
  while (index < expression.length) {
    const char = expression[index];
    if (char === '\\') {
      index += 2;
      continue;
    }
    if (expression.startsWith(delimiter, index)) return index + delimiter.length;
    index += 1;
  }
  return null;
}

function tokenizeCel(expression: string): CelTokenizeResult {
  const tokens: CelToken[] = [];
  const stack: string[] = [];
  let index = 0;
  while (index < expression.length) {
    const char = expression[index];
    if (/\s/.test(char)) {
      index += 1;
      continue;
    }
    if (char === '/' && expression[index + 1] === '/') {
      while (index < expression.length && expression[index] !== '\n') index += 1;
      continue;
    }
    if ((char === 'r' || char === 'R' || char === 'b' || char === 'B')
      && (expression[index + 1] === '"' || expression[index + 1] === "'")) {
      const end = scanCelString(expression, index + 1);
      if (end === null) return { ok: false };
      tokens.push({ kind: 'string', value: expression.slice(index, end) });
      index = end;
      continue;
    }
    if (char === '"' || char === "'") {
      const end = scanCelString(expression, index);
      if (end === null) return { ok: false };
      tokens.push({ kind: 'string', value: expression.slice(index, end) });
      index = end;
      continue;
    }
    if (/[0-9]/.test(char)) {
      const match = /^[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/.exec(expression.slice(index));
      if (!match) return { ok: false };
      tokens.push({ kind: 'number', value: match[0] });
      index += match[0].length;
      continue;
    }
    if (/[A-Za-z_]/.test(char)) {
      const match = /^[A-Za-z_][A-Za-z0-9_]*/.exec(expression.slice(index));
      if (!match) return { ok: false };
      tokens.push({ kind: 'ident', value: match[0] });
      index += match[0].length;
      continue;
    }
    const two = expression.slice(index, index + 2);
    if (two === '&&' || two === '||' || two === '==' || two === '!=' || two === '<=' || two === '>=') {
      tokens.push({ kind: 'op', value: two });
      index += 2;
      continue;
    }
    if ('+-*/%!<>?:'.includes(char)) {
      tokens.push({ kind: 'op', value: char });
      index += 1;
      continue;
    }
    if ('()[]{}.,'.includes(char)) {
      tokens.push({ kind: 'punct', value: char });
      index += 1;
      if (char === '(' || char === '[' || char === '{') {
        stack.push(char);
      } else if (char === ')' || char === ']' || char === '}') {
        const open = char === ')' ? '(' : char === ']' ? '[' : '{';
        if (stack.pop() !== open) return { ok: false };
      }
      continue;
    }
    return { ok: false };
  }
  if (stack.length > 0 || tokens.length === 0) return { ok: false };
  const binaryOps = new Set(['&&', '||', '==', '!=', '<=', '>=', '<', '>', '+', '-', '*', '/', '%', '?', ':']);
  const first = tokens[0];
  const last = tokens[tokens.length - 1];
  if (binaryOps.has(first.value) || binaryOps.has(last.value)) return { ok: false };
  return { ok: true, tokens };
}

function checkCelTokenRules(tokens: CelToken[], binding: 'host' | 'result'): CelRuleFailure | null {
  for (let index = 0; index < tokens.length; index += 1) {
    const token = tokens[index];
    if (token.kind !== 'ident') continue;
    const previous = tokens[index - 1];
    const next = tokens[index + 1];
    if (previous && previous.value === '.') continue;
    if (CEL_KEYWORDS.has(token.value)) continue;
    if (token.value === binding) {
      if (binding === 'host') {
        if (!next || next.value !== '.') return { kind: 'hostField', field: 'host' };
        const fieldToken = tokens[index + 2];
        if (!fieldToken || fieldToken.kind !== 'ident' || !ALLOWED_WHEN_HOST_FIELD_NAMES.has(fieldToken.value)) {
          return { kind: 'hostField', field: fieldToken ? fieldToken.value : 'host' };
        }
      } else if (!next || (next.value !== '.' && next.value !== '[')) {
        return { kind: 'binding', identifier: token.value };
      }
      continue;
    }
    if (next && next.value === '(') {
      if (!CEL_GLOBAL_FUNCTIONS.has(token.value)) return { kind: 'invalid' };
      continue;
    }
    if (binding === 'result') return { kind: 'binding', identifier: token.value };
    return { kind: 'unknownIdentifier', identifier: token.value };
  }
  return null;
}

function looksLikeNonBooleanLiteral(tokens: CelToken[], binding: 'host' | 'result'): boolean {
  if (tokens.length === 1) {
    const token = tokens[0];
    if (token.kind === 'ident' && (token.value === 'true' || token.value === 'false')) return false;
    return true;
  }
  if (binding === 'host' && tokens.length === 3
    && tokens[0].value === 'host' && tokens[1].value === '.' && tokens[2].kind === 'ident') {
    return true;
  }
  const hasBooleanOperator = tokens.some((token) => (
    token.value === '&&' || token.value === '||' || token.value === '!'
    || token.value === '==' || token.value === '!=' || token.value === '<'
    || token.value === '<=' || token.value === '>' || token.value === '>=' || token.value === 'in'
  ));
  const hasValueIdentifier = tokens.some((token) => token.kind === 'ident' && !CEL_KEYWORDS.has(token.value));
  return !hasBooleanOperator && !hasValueIdentifier;
}

function validateExpression(expression: string, binding: 'host' | 'result', path: string): AuditPlanIssue[] {
  const prefix = binding === 'host' ? 'when' : 'pass_when';
  if (expression.trim() === '') return [{ path, code: `${prefix}.blank` }];
  if (utf8ByteLength(expression) > MAX_CEL_BYTES) {
    return [{ path, code: `${prefix}.tooLong`, params: { max: MAX_CEL_BYTES } }];
  }
  if (containsTemplate(expression)) return [{ path, code: `${prefix}.template` }];
  const tokenized = tokenizeCel(expression);
  if (!tokenized.ok) return [{ path, code: `${prefix}.invalid` }];
  const ruleFailure = checkCelTokenRules(tokenized.tokens, binding);
  if (ruleFailure) {
    if (ruleFailure.kind === 'hostField') {
      return [{ path, code: 'when.hostField', params: { field: ruleFailure.field } }];
    }
    if (ruleFailure.kind === 'unknownIdentifier') {
      return [{ path, code: 'when.unknownIdentifier', params: { identifier: ruleFailure.identifier } }];
    }
    if (ruleFailure.kind === 'binding') {
      return [{ path, code: 'pass_when.binding', params: { identifier: ruleFailure.identifier } }];
    }
    return [{ path, code: `${prefix}.invalid` }];
  }
  if (looksLikeNonBooleanLiteral(tokenized.tokens, binding)) {
    return [{ path, code: 'expression.notBoolean' }];
  }
  return [];
}

export function validateWhenExpression(expression: string): AuditPlanIssue[] {
  return validateExpression(expression, 'host', 'when');
}

export function validatePassWhenExpression(expression: string): AuditPlanIssue[] {
  return validateExpression(expression, 'result', 'pass_when');
}

type PercentParse =
  | { kind: 'empty' }
  | { kind: 'invalid' }
  | { kind: 'value'; value: number };

function parsePercentField(text: string): PercentParse {
  const trimmed = text.trim();
  if (trimmed === '') return { kind: 'empty' };
  if (!/^[0-9]+$/.test(trimmed)) return { kind: 'invalid' };
  const value = Number(trimmed);
  if (!Number.isSafeInteger(value)) return { kind: 'invalid' };
  return { kind: 'value', value };
}

const PORT_TOKEN_PATTERN = /^[0-9]+$/;

function splitPortTokens(text: string): string[] {
  const trimmed = text.trim();
  if (trimmed === '') return [];
  return trimmed.split(/[\s,]+/).filter((token) => token !== '');
}

function parseAllowedPorts(text: string): number[] | null {
  const ports: number[] = [];
  for (const token of splitPortTokens(text)) {
    if (!PORT_TOKEN_PATTERN.test(token)) return null;
    const value = Number(token);
    if (!Number.isSafeInteger(value) || value < 1 || value > 65535) return null;
    ports.push(value);
  }
  return ports;
}

function validateAllowedPorts(issues: AuditPlanIssue[], text: string, path: string): void {
  const tokens = splitPortTokens(text);
  const uniquePorts = new Set<number>();
  for (const token of tokens) {
    const shown = token.length > 32 ? `${token.slice(0, 32)}…` : token;
    if (!PORT_TOKEN_PATTERN.test(token)) {
      issues.push({ path, code: 'exposed_ports.ports.integer', params: { value: shown } });
      continue;
    }
    const value = Number(token);
    if (!Number.isSafeInteger(value) || value < 1 || value > 65535) {
      issues.push({ path, code: 'exposed_ports.ports.range', params: { port: shown } });
      continue;
    }
    uniquePorts.add(value);
  }
  if (uniquePorts.size > MAX_ALLOWED_PORTS) {
    issues.push({ path, code: 'exposed_ports.ports.tooMany', params: { max: MAX_ALLOWED_PORTS } });
  }
}

function validateProductionTarget(
  issues: AuditPlanIssue[],
  task: ProductionTaskDraft,
  path: string,
): void {
  const value = task.target;
  if (value === '') {
    if (task.targetPresent || (task.enabled && PRODUCTION_CHECK_CONTRACTS[task.kind].targetRequiredWhenEnabled)) {
      issues.push({ path, code: 'production.target.required' });
    }
    return;
  }
  if (value.trim() === '') {
    issues.push({ path, code: 'production.target.blank' });
    return;
  }
  if (runeLength(value) > MAX_PRODUCTION_ARG_RUNES) {
    issues.push({ path, code: 'text.tooLong', params: { max: MAX_PRODUCTION_ARG_RUNES } });
    return;
  }
  if (hasControlCharacter(value)) {
    issues.push({ path, code: 'text.control' });
    return;
  }
  if (containsTemplate(value)) {
    issues.push({ path, code: 'text.template' });
    return;
  }
  switch (task.kind) {
    case 'certificate_expiry':
      if (!isValidCertificatePemPath(value)) {
        issues.push({ path, code: 'production.target.pemPath' });
      }
      break;
    case 'backup_freshness':
      if (!isValidAbsolutePath(value)) {
        issues.push({ path, code: 'production.target.absDir' });
      }
      break;
    case 'container_policy':
      if (!isValidContainerTarget(value)) {
        issues.push({ path, code: 'production.target.container' });
      }
      break;
    case 'critical_services':
      if (!isValidServiceUnit(value)) {
        issues.push({ path, code: 'production.target.serviceUnit' });
      }
      break;
    case 'kernel_policy':
      if (!isKernelPolicyTarget(value)) {
        issues.push({ path, code: 'production.target.kernelParam' });
      }
      break;
    case 'ssh_authorization_drift':
      if (!isValidAuthorizedKeysPath(value)) {
        issues.push({ path, code: 'production.target.authorizedKeys' });
      }
      break;
    case 'log_anomalies':
      if (!isValidServiceUnit(value)) {
        issues.push({ path, code: 'production.target.serviceUnit' });
      } else if (isSshServiceUnit(value)) {
        issues.push({ path, code: 'production.target.nonSshService' });
      }
      break;
    default:
      break;
  }
}

function validateProductionExpected(
  issues: AuditPlanIssue[],
  task: ProductionTaskDraft,
  path: string,
): void {
  const contract = PRODUCTION_CHECK_CONTRACTS[task.kind];
  const value = task.expected;
  if (value === '') {
    if (task.expectedPresent || (task.enabled && contract.expectedRequiredWhenEnabled)) {
      issues.push({ path, code: 'production.expected.required' });
    }
    return;
  }
  if (value.trim() === '') {
    issues.push({ path, code: 'production.expected.blank' });
    return;
  }
  if (runeLength(value) > MAX_PRODUCTION_ARG_RUNES) {
    issues.push({ path, code: 'text.tooLong', params: { max: MAX_PRODUCTION_ARG_RUNES } });
    return;
  }
  if (hasControlCharacter(value)) {
    issues.push({ path, code: 'text.control' });
    return;
  }
  if (containsTemplate(value)) {
    issues.push({ path, code: 'text.template' });
    return;
  }
  switch (task.kind) {
    case 'critical_services':
      if (!isValidCriticalServiceExpected(value)) {
        issues.push({ path, code: 'production.expected.serviceState' });
      }
      break;
    case 'kernel_policy': {
      const allowed = allowedKernelExpectedValues(task.target);
      if (!allowed.includes(value)) {
        issues.push({
          path,
          code: 'production.expected.kernelValue',
          params: { allowed: allowed.join(', ') },
        });
      }
      break;
    }
    case 'startup_drift':
    case 'ssh_authorization_drift':
      if (!isValidSha256LowerHex(value)) {
        issues.push({ path, code: 'production.expected.sha256' });
      }
      break;
    default:
      break;
  }
}

function validateProductionTask(issues: AuditPlanIssue[], task: ProductionTaskDraft, basePath: string): void {
  const contract = PRODUCTION_CHECK_CONTRACTS[task.kind];
  if (contract.hasTarget) {
    validateProductionTarget(issues, task, `${basePath}.args.target`);
  }
  if (contract.hasExpected) {
    validateProductionExpected(issues, task, `${basePath}.args.expected`);
  }
  if (contract.limit) {
    const path = `${basePath}.args.limit`;
    const parsed = parsePercentField(task.limit);
    if (parsed.kind === 'invalid') {
      issues.push({ path, code: 'check.integer', params: { field: 'limit' } });
    } else if (parsed.kind === 'value' && (parsed.value < contract.limit.min || parsed.value > contract.limit.max)) {
      issues.push({
        path,
        code: 'production.limit.range',
        params: { min: contract.limit.min, max: contract.limit.max },
      });
    }
  }
}

function validateBuiltinTask(issues: AuditPlanIssue[], task: BuiltinTaskDraft, basePath: string): void {
  if (task.kind === 'system_health') {
    const values: Record<string, number | undefined> = {};
    for (const field of HEALTH_THRESHOLD_FIELDS) {
      const path = `${basePath}.args.${field.yaml}`;
      const parsed = parsePercentField(task[field.key]);
      if (parsed.kind === 'empty') {
        values[field.yaml] = field.defaultValue;
      } else if (parsed.kind === 'invalid') {
        issues.push({ path, code: 'health.percent.integer', params: { field: field.yaml } });
      } else {
        values[field.yaml] = parsed.value;
        if (parsed.value < 1 || parsed.value > 100) {
          issues.push({ path, code: 'health.percent.range', params: { field: field.yaml } });
        }
      }
    }
    const diskMedium = values.disk_medium_percent;
    const diskHigh = values.disk_high_percent;
    if (diskMedium !== undefined && diskHigh !== undefined && diskMedium >= diskHigh) {
      issues.push({ path: `${basePath}.args.disk_medium_percent`, code: 'health.order.disk' });
    }
    const memMedium = values.mem_medium_percent;
    const memHigh = values.mem_high_percent;
    if (memMedium !== undefined && memHigh !== undefined && memMedium >= memHigh) {
      issues.push({ path: `${basePath}.args.mem_medium_percent`, code: 'health.order.mem' });
    }
    return;
  }

  if (task.kind === 'ssh_bruteforce') {
    const values: Record<string, number | undefined> = {};
    for (const field of SSH_BRUTEFORCE_FIELDS) {
      const path = `${basePath}.args.${field.yaml}`;
      const parsed = parsePercentField(task[field.key]);
      if (parsed.kind === 'empty') {
        values[field.yaml] = field.defaultValue;
      } else if (parsed.kind === 'invalid') {
        issues.push({ path, code: 'check.integer', params: { field: field.yaml } });
      } else {
        values[field.yaml] = parsed.value;
        if (parsed.value < 1) {
          issues.push({ path, code: 'ssh_bruteforce.range', params: { field: field.yaml } });
        }
      }
    }
    const medium = values.ssh_bruteforce_medium;
    const high = values.ssh_bruteforce_high;
    if (medium !== undefined && high !== undefined && medium >= high) {
      issues.push({ path: `${basePath}.args.ssh_bruteforce_medium`, code: 'ssh_bruteforce.order' });
    }
    return;
  }

  if (task.kind === 'exposed_ports') {
    validateAllowedPorts(issues, task.allowedPorts, `${basePath}.args.allowed_ports`);
    const field = EXPOSED_PORTS_COUNT_FIELD;
    const path = `${basePath}.args.${field.yaml}`;
    const parsed = parsePercentField(task[field.key]);
    if (parsed.kind === 'invalid') {
      issues.push({ path, code: 'check.integer', params: { field: field.yaml } });
    } else if (parsed.kind === 'value' && parsed.value < 1) {
      issues.push({ path, code: 'exposed_ports.count.range', params: { field: field.yaml } });
    }
    return;
  }

  if (task.kind === 'persistence_check') {
    const field = PERSISTENCE_CPU_FIELD;
    const path = `${basePath}.args.${field.yaml}`;
    const parsed = parsePercentField(task[field.key]);
    if (parsed.kind === 'invalid') {
      issues.push({ path, code: 'check.integer', params: { field: field.yaml } });
    } else if (parsed.kind === 'value' && (parsed.value < 1 || parsed.value > 100)) {
      issues.push({ path, code: 'persistence.percent.range', params: { field: field.yaml } });
    }
    return;
  }

  if (isProductionCheckId(task.kind)) {
    validateProductionTask(issues, task as ProductionTaskDraft, basePath);
  }
}

function validateText(
  issues: AuditPlanIssue[],
  value: string,
  path: string,
  maxRunes: number,
  requireNonBlank: boolean,
): void {
  if (requireNonBlank && value.trim() === '') {
    issues.push({ path, code: 'text.blank' });
  }
  if (runeLength(value) > maxRunes) {
    issues.push({ path, code: 'text.tooLong', params: { max: maxRunes } });
  }
  if (hasControlCharacter(value)) {
    issues.push({ path, code: 'text.control' });
  }
  if (containsTemplate(value)) {
    issues.push({ path, code: 'text.template' });
  }
}

export function validateAuditPlanDraft(draft: AuditPlanDraft): AuditPlanIssue[] {
  const issues: AuditPlanIssue[] = [];
  if (draft.name !== '') validateText(issues, draft.name, 'play.name', MAX_NAME_RUNES, false);
  if (draft.tasks.length === 0) issues.push({ path: 'tasks', code: 'tasks.empty' });
  if (draft.tasks.length > MAX_AUDIT_PLAN_TASKS) {
    issues.push({ path: 'tasks', code: 'tasks.tooMany', params: { max: MAX_AUDIT_PLAN_TASKS } });
  }

  const enabledTargets = new Set<string>();
  const idCounts = new Map<string, number>();
  for (const task of draft.tasks) {
    if (task.auditId.trim() !== '') idCounts.set(task.auditId, (idCounts.get(task.auditId) ?? 0) + 1);
  }

  for (let index = 0; index < draft.tasks.length; index += 1) {
    const task = draft.tasks[index];
    const basePath = `tasks.${index}`;
    validateText(issues, task.name, `${basePath}.name`, MAX_NAME_RUNES, true);

    if (task.auditId.trim() === '') {
      issues.push({ path: `${basePath}.audit.id`, code: 'audit.id.blank' });
    } else if (!AUDIT_ID_PATTERN.test(task.auditId)) {
      issues.push({ path: `${basePath}.audit.id`, code: 'audit.id.invalid' });
    }
    if (task.auditId.trim() !== '' && (idCounts.get(task.auditId) ?? 0) > 1) {
      issues.push({ path: `${basePath}.audit.id`, code: 'audit.id.duplicate', params: { id: task.auditId } });
    }

    if (isProductionCheckId(task.kind)) {
      if (!task.enabledPresent) issues.push({ path: `${basePath}.audit.enabled`, code: 'production.explicit' });
      const scope = JSON.stringify([task.kind, (task as ProductionTaskDraft).target]);
      if (task.enabled && enabledTargets.has(scope)) {
        issues.push({ path: `${basePath}.args.target`, code: 'production.duplicate' });
      }
      if (task.enabled) enabledTargets.add(scope);
    }
    if (typeof task.enabled !== 'boolean') {
      issues.push({ path: `${basePath}.audit.enabled`, code: 'task.enabledType' });
    }

    if (task.whenPresent) {
      issues.push(...validateExpression(task.when, 'host', `${basePath}.when`));
    }

    if (task.kind !== 'service_status') {
      validateBuiltinTask(issues, task, basePath);
      continue;
    }

    validateText(issues, task.unit, `${basePath}.args.unit`, MAX_UNIT_RUNES, true);
    issues.push(...validateExpression(task.passWhen, 'result', `${basePath}.audit.pass_when`));
    if (task.severity !== 'high' && task.severity !== 'medium' && task.severity !== 'low') {
      issues.push({ path: `${basePath}.audit.severity`, code: 'task.severityUnsupported' });
    }
    if (task.recommendationPresent) {
      validateText(
        issues,
        task.recommendation,
        `${basePath}.audit.recommendation`,
        MAX_RECOMMENDATION_RUNES,
        false,
      );
    }
  }
  return issues;
}

function serializeBuiltinArgs(task: BuiltinTaskDraft, basePath: string, issues: AuditPlanIssue[]): Record<string, unknown> {
  if (task.kind === 'system_health') {
    const args: Record<string, unknown> = { check: 'system_health' };
    for (const field of HEALTH_THRESHOLD_FIELDS) {
      const parsed = parsePercentField(task[field.key]);
      if (parsed.kind === 'empty') continue;
      if (parsed.kind === 'invalid') {
        issues.push({ path: `${basePath}.args.${field.yaml}`, code: 'health.percent.integer', params: { field: field.yaml } });
        continue;
      }
      args[field.yaml] = parsed.value;
    }
    return args;
  }

  const args: Record<string, unknown> = { check: task.kind };

  if (task.kind === 'ssh_bruteforce') {
    for (const field of SSH_BRUTEFORCE_FIELDS) {
      const parsed = parsePercentField(task[field.key]);
      if (parsed.kind === 'empty') continue;
      if (parsed.kind === 'invalid') {
        issues.push({ path: `${basePath}.args.${field.yaml}`, code: 'check.integer', params: { field: field.yaml } });
        continue;
      }
      args[field.yaml] = parsed.value;
    }
    return args;
  }

  if (task.kind === 'exposed_ports') {
    if (task.allowedPortsPresent || task.allowedPorts.trim() !== '') {
      const ports = parseAllowedPorts(task.allowedPorts);
      if (ports === null) {
        const shown = task.allowedPorts.length > 32 ? `${task.allowedPorts.slice(0, 32)}…` : task.allowedPorts;
        issues.push({ path: `${basePath}.args.allowed_ports`, code: 'exposed_ports.ports.integer', params: { value: shown } });
      } else {
        args.allowed_ports = ports;
      }
    }
    const field = EXPOSED_PORTS_COUNT_FIELD;
    const parsed = parsePercentField(task[field.key]);
    if (parsed.kind === 'value') {
      args[field.yaml] = parsed.value;
    } else if (parsed.kind === 'invalid') {
      issues.push({ path: `${basePath}.args.${field.yaml}`, code: 'check.integer', params: { field: field.yaml } });
    }
    return args;
  }

  if (task.kind === 'persistence_check') {
    const field = PERSISTENCE_CPU_FIELD;
    const parsed = parsePercentField(task[field.key]);
    if (parsed.kind === 'value') {
      args[field.yaml] = parsed.value;
    } else if (parsed.kind === 'invalid') {
      issues.push({ path: `${basePath}.args.${field.yaml}`, code: 'check.integer', params: { field: field.yaml } });
    }
    return args;
  }

  if (isProductionCheckId(task.kind)) {
    const prod = task as ProductionTaskDraft;
    const contract = PRODUCTION_CHECK_CONTRACTS[prod.kind];
    if (contract.hasTarget && (prod.targetPresent || prod.target !== '')) {
      args.target = prod.target;
    }
    if (contract.hasExpected && (prod.expectedPresent || prod.expected !== '')) {
      args.expected = prod.expected;
    }
    if (contract.limit) {
      const parsed = parsePercentField(prod.limit);
      if (parsed.kind === 'value') {
        args.limit = parsed.value;
      } else if (parsed.kind === 'invalid') {
        issues.push({ path: `${basePath}.args.limit`, code: 'check.integer', params: { field: 'limit' } });
      }
    }
  }
  return args;
}

export function serializeAuditPlanDraft(draft: AuditPlanDraft): SerializeAuditPlanResult {
  const issues = validateAuditPlanDraft(draft);
  if (issues.length > 0) return { ok: false, issues };

  const play: Record<string, unknown> = {};
  if (draft.name !== '') play.name = draft.name;
  play.hosts = 'all';
  play.gather_facts = false;

  const tasks = draft.tasks.map((task, index) => {
    const basePath = `tasks.${index}`;
    const taskObject: Record<string, unknown> = { name: task.name };
    if (task.kind === 'service_status') {
      taskObject.type = SERVICE_STATUS_TYPE;
      taskObject.args = { unit: task.unit };
      const audit: Record<string, unknown> = { id: task.auditId };
      if (task.enabledPresent || !task.enabled) audit.enabled = task.enabled;
      audit.pass_when = task.passWhen;
      audit.severity = task.severity;
      if (task.recommendationPresent) audit.recommendation = task.recommendation;
      taskObject.audit = audit;
    } else {
      taskObject.type = SYSTEM_HEALTH_TYPE;
      taskObject.args = serializeBuiltinArgs(task, basePath, issues);
      const audit: Record<string, unknown> = { id: task.auditId };
      if (task.enabledPresent || !task.enabled) audit.enabled = task.enabled;
      taskObject.audit = audit;
    }
    if (task.whenPresent) taskObject.when = task.when;
    return taskObject;
  });
  if (issues.length > 0) return { ok: false, issues };

  play.tasks = tasks;
  const source = yamlRuntime.dump(
    { plays: [play] },
    { indent: 2, lineWidth: -1, noRefs: true },
  );
  return { ok: true, source };
}

export function sanitizeAuditIdBase(raw: string): string {
  let value = raw.replace(/[^A-Za-z0-9._-]/g, '_');
  value = value.replace(/^[^A-Za-z0-9]+/, '');
  if (value === '') value = 'check';
  if (value.length > 128) value = value.slice(0, 128);
  return value;
}

export function nextUniqueAuditId(base: string, usedIds: Iterable<string>): string {
  const used = new Set(usedIds);
  const clean = sanitizeAuditIdBase(base);
  if (!used.has(clean)) return clean;
  for (let number = 2; number < 100000; number += 1) {
    const suffix = `_${number}`;
    const prefix = clean.slice(0, 128 - suffix.length);
    const candidate = `${prefix}${suffix}`;
    if (!used.has(candidate)) return candidate;
  }
  return clean;
}

export function createSystemHealthTask(
  usedIds: Iterable<string> = [],
  name = '系统资源',
): SystemHealthTaskDraft {
  return {
    kind: 'system_health',
    name,
    auditId: nextUniqueAuditId('host_health', usedIds),
    enabled: true,
    enabledPresent: false,
    when: '',
    whenPresent: false,
    diskMediumPercent: '80',
    diskHighPercent: '90',
    memMediumPercent: '85',
    memHighPercent: '95',
  };
}

export function createServiceStatusTask(
  usedIds: Iterable<string> = [],
  name = 'Nginx 服务',
): ServiceStatusTaskDraft {
  return {
    kind: 'service_status',
    name,
    auditId: nextUniqueAuditId('nginx_running', usedIds),
    enabled: true,
    enabledPresent: false,
    when: '',
    whenPresent: false,
    unit: DEFAULT_SERVICE_STATUS_UNIT,
    passWhen: DEFAULT_SERVICE_STATUS_PASS_WHEN,
    severity: DEFAULT_SERVICE_STATUS_SEVERITY,
    recommendation: '',
    recommendationPresent: false,
  };
}

export function createBuiltinCheckTask(
  checkId: BuiltinCheckId,
  usedIds: Iterable<string> = [],
  name?: string,
): BuiltinTaskDraft {
  const common = (auditIdBase: string, fallbackName: string): AuditTaskCommon => ({
    name: name ?? fallbackName,
    auditId: nextUniqueAuditId(auditIdBase, usedIds),
    enabled: true,
    enabledPresent: false,
    when: '',
    whenPresent: false,
  });

  switch (checkId) {
    case 'system_health':
      return {
        ...common('host_health', '系统资源'),
        kind: 'system_health',
        diskMediumPercent: '80',
        diskHighPercent: '90',
        memMediumPercent: '85',
        memHighPercent: '95',
      };
    case 'ssh_bruteforce':
      return {
        ...common('ssh_bruteforce', 'ssh_bruteforce'),
        kind: 'ssh_bruteforce',
        sshBruteforceMedium: '20',
        sshBruteforceHigh: '200',
      };
    case 'exposed_ports':
      return {
        ...common('exposed_ports', 'exposed_ports'),
        kind: 'exposed_ports',
        allowedPorts: '',
        allowedPortsPresent: false,
        exposedPortsMediumCount: '8',
      };
    case 'persistence_check':
      return {
        ...common('persistence_check', 'persistence_check'),
        kind: 'persistence_check',
        highCpuPercent: '85',
      };
    default:
      if (isProductionCheckId(checkId)) {
        return {
          ...common(checkId, checkId),
          enabled: false,
          enabledPresent: true,
          kind: checkId,
          target: '',
          targetPresent: false,
          expected: '',
          expectedPresent: false,
          limit: '',
        };
      }
      return {
        ...common(checkId, checkId),
        kind: checkId,
      };
  }
}

export function duplicateAuditTask<T extends AuditPlanTaskDraft>(
  task: T,
  usedIds: Iterable<string>,
): T {
  const sourceBase = task.auditId.trim() === '' ? 'check' : sanitizeAuditIdBase(task.auditId);
  const copyBase = sourceBase.slice(0, 128 - '_copy'.length) + '_copy';
  const auditId = nextUniqueAuditId(copyBase, usedIds);
  return { ...task, auditId } as T;
}

export function removeAuditTask(draft: AuditPlanDraft, index: number): AuditPlanDraft {
  return {
    ...draft,
    tasks: draft.tasks.filter((_, taskIndex) => taskIndex !== index),
  };
}
