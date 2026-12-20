export type SecuritySeverity = 'high' | 'medium' | 'low' | 'info' | 'pass';
export type SecurityGrade = 'excellent' | 'good' | 'warning' | 'critical' | 'unreachable';
export type SecurityFindingStatus = 'checked' | 'incomplete' | 'disabled';
export type SecurityAuditScope = 'all' | 'groups' | 'hosts';
export type SecurityFindingFilter = 'all' | 'risks' | 'high' | 'medium';

export const MAX_SECURITY_AUDIT_HOSTS = 32;
export const MAX_ALLOWED_PORTS = 128;
export const NO_SCORE_PLACEHOLDER = '—';

export const BUILTIN_AUDIT_CHECKS = [
  'ssh_config',
  'ssh_bruteforce',
  'exposed_ports',
  'firewall_fail2ban',
  'privileged_accounts',
  'persistence_check',
  'system_health',
  'pending_updates',
] as const;

export interface AuditPolicy {
  disabled_checks: string[];
  allowed_ports: number[];
  ssh_bruteforce_high: number;
  ssh_bruteforce_medium: number;
  disk_high_percent: number;
  disk_medium_percent: number;
  mem_high_percent: number;
  mem_medium_percent: number;
  high_cpu_percent: number;
  exposed_ports_medium_count: number;
}

export const DEFAULT_AUDIT_POLICY: AuditPolicy = {
  disabled_checks: [],
  allowed_ports: [],
  ssh_bruteforce_high: 200,
  ssh_bruteforce_medium: 20,
  disk_high_percent: 90,
  disk_medium_percent: 80,
  mem_high_percent: 95,
  mem_medium_percent: 85,
  high_cpu_percent: 85,
  exposed_ports_medium_count: 8,
};

export interface SecurityAuditTargetRef {
  scope: SecurityAuditScope;
  group_ids?: number[];
  host_ids?: number[];
  release_id?: number;
}

export interface SecurityFinding {
  check_id?: string;
  dimension?: 'security' | 'health';
  status?: SecurityFindingStatus;
  id: string;
  category: string;
  severity: SecuritySeverity;
  title_key: string;
  title: string;
  summary: string;
  evidence: string;
  recommendation: string;
  remediation_template?: string;
}

export interface SecurityHostReport {
  security_score?: number;
  health_score?: number;
  score_version?: string;
  score_unavailable?: boolean;
  completed_checks?: number;
  applicable_checks?: number;
  host_id: number;
  name: string;
  ip: string;
  port: number;
  user: string;
  status: 'scanned' | 'unreachable' | 'error';
  error?: string;
  os?: string;
  hostname?: string;
  score: number;
  grade: SecurityGrade;
  high_count: number;
  medium_count: number;
  low_count: number;
  info_count: number;
  pass_count: number;
  findings: SecurityFinding[];
}

export interface SecurityAuditReport {
  release_digest?: string;
  comparison?: {
    previous_id: number;
    changes: {host_id: number; id: string; state: 'new' | 'persistent' | 'resolved' | 'incomplete' | 'disabled' | 'changed'}[];
  };
  release_id?: number;
  audit_protocol?: number;
  plan_sha256?: string;
  plugin_digests?: Record<string, string>;
  score_unavailable?: boolean;
  scored_hosts?: number;
  id: number;
  trigger_source: string;
  source_type?: string;
  playbook_id?: number;
  playbook_name?: string;
  scheduled_task_id?: number;
  scheduled_task_name?: string;
  target_summary: string;
  started_at: string;
  ended_at: string;
  duration_ms: number;
  status: 'completed' | 'partial' | 'failed';
  total_hosts: number;
  scanned_hosts: number;
  unreachable_hosts: number;
  average_score: number;
  high_count: number;
  medium_count: number;
  low_count: number;
  info_count: number;
  pass_count: number;
  top_risks: string[];
  hosts: SecurityHostReport[];
}

export interface SecurityAuditReportSummary {
  release_id?: number;
  score_unavailable?: boolean;
  scored_hosts?: number;
  id: number;
  trigger_source: string;
  source_type?: string;
  playbook_id?: number;
  playbook_name?: string;
  scheduled_task_id?: number;
  scheduled_task_name?: string;
  target_summary: string;
  status: 'completed' | 'partial' | 'failed';
  total_hosts: number;
  scanned_hosts: number;
  unreachable_hosts: number;
  average_score: number;
  high_count: number;
  medium_count: number;
  low_count: number;
  info_count: number;
  pass_count: number;
  duration_ms: number;
  started_at: string;
  ended_at: string;
  created_at: string;
}

export interface SecurityAuditProgress {
  total_hosts: number;
  scanned_hosts: number;
  current_host: string;
  host_id: number;
  status: string;
}

const SEVERITY_ORDER: Record<SecuritySeverity, number> = {
  high: 0,
  medium: 1,
  low: 2,
  info: 3,
  pass: 4,
};

export function severityRank(severity: string): number {
  return SEVERITY_ORDER[severity as SecuritySeverity] ?? 5;
}

export function sortFindingsBySeverity(findings: SecurityFinding[]): SecurityFinding[] {
  return [...findings].sort((a, b) => severityRank(a.severity) - severityRank(b.severity));
}

export function getScoreGrade(score: number, status: string = 'scanned'): SecurityGrade {
  if (status !== 'scanned') return 'unreachable';
  if (score >= 90) return 'excellent';
  if (score >= 75) return 'good';
  if (score >= 50) return 'warning';
  return 'critical';
}

export function getFindingStatus(finding: Pick<SecurityFinding, 'status'>): SecurityFindingStatus {
  if (finding.status === 'incomplete' || finding.status === 'disabled') return finding.status;
  return 'checked';
}

export function filterFindings(findings: SecurityFinding[], filter: SecurityFindingFilter): SecurityFinding[] {
  const sorted = sortFindingsBySeverity(findings);
  const enabled = (f: SecurityFinding) => getFindingStatus(f) !== 'disabled';
  switch (filter) {
    case 'risks':
      return sorted.filter(
        (f) => enabled(f) && (f.severity === 'high' || f.severity === 'medium' || f.severity === 'low'),
      );
    case 'high':
      return sorted.filter((f) => enabled(f) && f.severity === 'high');
    case 'medium':
      return sorted.filter((f) => enabled(f) && f.severity === 'medium');
    default:
      return sorted;
  }
}

export interface HostCoverageSummary {
  state: 'unknown' | 'complete' | 'incomplete' | 'no_applicable';
  known: boolean;
  completed: number;
  applicable: number;
}

function nonNegativeCount(value?: number): number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? Math.floor(value) : 0;
}

export function getHostCoverage(
  host: Pick<SecurityHostReport, 'score_unavailable' | 'completed_checks' | 'applicable_checks'>,
): HostCoverageSummary {
  const hasCoverageSignal =
    host.score_unavailable !== undefined ||
    host.completed_checks !== undefined ||
    host.applicable_checks !== undefined;
  if (!hasCoverageSignal) {
    return { state: 'unknown', known: false, completed: 0, applicable: 0 };
  }
  const applicable = nonNegativeCount(host.applicable_checks);
  if (applicable === 0) {
    return { state: 'no_applicable', known: true, completed: 0, applicable: 0 };
  }
  const completed = Math.min(nonNegativeCount(host.completed_checks), applicable);
  return {
    state: completed < applicable ? 'incomplete' : 'complete',
    known: true,
    completed,
    applicable,
  };
}

export function isHostScoreUnavailable(host: Pick<SecurityHostReport, 'score_unavailable'>): boolean {
  return host.score_unavailable === true;
}

export function getHostScoreText(
  host: Pick<SecurityHostReport, 'status' | 'score' | 'score_unavailable'>,
): string | null {
  if (host.status !== 'scanned') return null;
  return isHostScoreUnavailable(host) ? NO_SCORE_PLACEHOLDER : String(host.score);
}

export function isReportScoreUnavailable(
  report: Pick<SecurityAuditReport, 'score_unavailable'>,
): boolean {
  return report.score_unavailable === true;
}

export function getScoredHosts(
  report: Pick<
    SecurityAuditReport,
    'scored_hosts' | 'scanned_hosts' | 'total_hosts' | 'score_unavailable'
  >,
): number {
  if (isReportScoreUnavailable(report)) return 0;
  // Migrated history rows have a zero count but still carry their original score.
  if (typeof report.scored_hosts === 'number' && report.scored_hosts > 0 && Number.isFinite(report.scored_hosts)) {
    return nonNegativeCount(report.scored_hosts);
  }
  if (typeof report.scanned_hosts === 'number' && Number.isFinite(report.scanned_hosts)) {
    return nonNegativeCount(report.scanned_hosts);
  }
  return nonNegativeCount(report.total_hosts);
}

export function formatReportScore(
  report: Pick<SecurityAuditReport, 'average_score' | 'score_unavailable'>,
): string {
  return isReportScoreUnavailable(report) ? NO_SCORE_PLACEHOLDER : String(report.average_score);
}

export function getReportGrade(
  report: Pick<SecurityAuditReport, 'average_score' | 'scanned_hosts' | 'score_unavailable'>,
): SecurityGrade | null {
  if (isReportScoreUnavailable(report)) return null;
  if (report.scanned_hosts === 0) return 'unreachable';
  return getScoreGrade(report.average_score, 'scanned');
}

export interface SecurityAuditCompletionToast {
  key: 'security.scanCompletedToast' | 'security.scanCompletedNoScoreToast';
  params: Record<string, number>;
}

export function getSecurityAuditCompletionToast(
  report: Pick<
    SecurityAuditReport,
    'average_score' | 'score_unavailable' | 'scored_hosts' | 'scanned_hosts' | 'total_hosts'
  >,
): SecurityAuditCompletionToast {
  const scanned = nonNegativeCount(report.scanned_hosts);
  const total = nonNegativeCount(report.total_hosts);
  if (isReportScoreUnavailable(report)) {
    return {
      key: 'security.scanCompletedNoScoreToast',
      params: { scanned, total },
    };
  }
  return {
    key: 'security.scanCompletedToast',
    params: {
      score: report.average_score,
      scanned,
      total,
      scored: getScoredHosts(report),
    },
  };
}

export function normalizePositiveIds(ids?: number[]): number[] {
  if (!ids || ids.length === 0) return [];
  const seen = new Set<number>();
  const out: number[] = [];
  for (const id of ids) {
    if (Number.isInteger(id) && id > 0 && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  out.sort((a, b) => a - b);
  return out;
}

export function parseAllowedPortsInput(raw: string): { ports: number[]; errorKey: string; errorValue?: string } {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { ports: [], errorKey: '' };
  }
  const tokens = trimmed.split(/[\s,，;；]+/).filter(Boolean);
  const seen = new Set<number>();
  const ports: number[] = [];
  for (const token of tokens) {
    if (!/^\d+$/.test(token)) {
      return { ports: [], errorKey: 'security.policyErrorInvalidPort', errorValue: token };
    }
    const num = Number(token);
    if (!Number.isInteger(num) || num < 1 || num > 65535) {
      return { ports: [], errorKey: 'security.policyErrorPortRange', errorValue: token };
    }
    if (!seen.has(num)) {
      seen.add(num);
      ports.push(num);
    }
  }
  if (ports.length > MAX_ALLOWED_PORTS) {
    return { ports: [], errorKey: 'security.policyErrorPortsLimit' };
  }
  ports.sort((a, b) => a - b);
  return { ports, errorKey: '' };
}

export function validateAuditPolicy(policy: AuditPolicy): { errorKey: string; params?: Record<string, number> } {
  if (!Number.isInteger(policy.ssh_bruteforce_medium) || policy.ssh_bruteforce_medium < 1) {
    return { errorKey: 'security.policyErrorBruteMin' };
  }
  if (!Number.isInteger(policy.ssh_bruteforce_high) || policy.ssh_bruteforce_high <= policy.ssh_bruteforce_medium) {
    return { errorKey: 'security.policyErrorBruteOrder' };
  }
  if (
    !Number.isInteger(policy.disk_medium_percent) ||
    !Number.isInteger(policy.disk_high_percent) ||
    policy.disk_medium_percent < 1 ||
    policy.disk_medium_percent > 100 ||
    policy.disk_high_percent < 1 ||
    policy.disk_high_percent > 100
  ) {
    return { errorKey: 'security.policyErrorPercentRange' };
  }
  if (policy.disk_high_percent <= policy.disk_medium_percent) {
    return { errorKey: 'security.policyErrorDiskOrder' };
  }
  if (
    !Number.isInteger(policy.mem_medium_percent) ||
    !Number.isInteger(policy.mem_high_percent) ||
    policy.mem_medium_percent < 1 ||
    policy.mem_medium_percent > 100 ||
    policy.mem_high_percent < 1 ||
    policy.mem_high_percent > 100
  ) {
    return { errorKey: 'security.policyErrorPercentRange' };
  }
  if (policy.mem_high_percent <= policy.mem_medium_percent) {
    return { errorKey: 'security.policyErrorMemOrder' };
  }
  if (!Number.isInteger(policy.high_cpu_percent) || policy.high_cpu_percent < 1 || policy.high_cpu_percent > 100) {
    return { errorKey: 'security.policyErrorPercentRange' };
  }
  if (!Number.isInteger(policy.exposed_ports_medium_count) || policy.exposed_ports_medium_count < 1) {
    return { errorKey: 'security.policyErrorPortsCountMin' };
  }
  if (policy.allowed_ports.length > MAX_ALLOWED_PORTS) {
    return { errorKey: 'security.policyErrorPortsLimit', params: { max: MAX_ALLOWED_PORTS } };
  }
  for (const p of policy.allowed_ports) {
    if (!Number.isInteger(p) || p < 1 || p > 65535) {
      return { errorKey: 'security.policyErrorPortRange' };
    }
  }
  return { errorKey: '' };
}

function positiveAuditId(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isInteger(value) && value > 0 ? value : undefined;
}

function hasLegacyPlaybookId(value: unknown): boolean {
  return value !== undefined && value !== null && value !== '' && value !== 0 && value !== false;
}

/**
 * 判断定时巡检目标（原始 JSON 字符串或对象）是否包含已废弃的旧版 playbook_id 字段。
 * 用于拒绝旧版巡检剧本目标，防止静默回退到内置默认基线。
 */
export function isLegacyAuditPlaybookTarget(input: unknown): boolean {
  if (typeof input === 'string') {
    const trimmed = input.trim();
    if (!trimmed) return false;
    try {
      const parsed = JSON.parse(trimmed) as Record<string, unknown>;
      return Boolean(parsed && typeof parsed === 'object' && hasLegacyPlaybookId(parsed.playbook_id));
    } catch {
      return false;
    }
  }
  return Boolean(input && typeof input === 'object' && hasLegacyPlaybookId((input as Record<string, unknown>).playbook_id));
}

function auditTargetReleaseField(ref: Partial<SecurityAuditTargetRef>): Pick<SecurityAuditTargetRef, 'release_id'> {
  const releaseId = positiveAuditId(ref.release_id);
  return releaseId ? { release_id: releaseId } : {};
}

export function parseSecurityAuditTargetRef(raw: string): SecurityAuditTargetRef {
  if (!raw || !raw.trim()) {
    return { scope: 'all' };
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return { scope: 'all' };
  }
  if (!parsed || typeof parsed !== 'object') {
    return { scope: 'all' };
  }
  if (hasLegacyPlaybookId((parsed as Record<string, unknown>).playbook_id)) {
    throw new Error('Legacy playbook_id audit targets are no longer supported');
  }
  const ref = parsed as Partial<SecurityAuditTargetRef>;
  const scope = ref.scope;
  const mode = auditTargetReleaseField(ref);
  if (scope === 'groups') {
    return {
      scope: 'groups',
      group_ids: normalizePositiveIds(ref.group_ids),
      ...mode,
    };
  }
  if (scope === 'hosts') {
    return {
      scope: 'hosts',
      host_ids: normalizePositiveIds(ref.host_ids),
      ...mode,
    };
  }
  return { scope: 'all', ...mode };
}

export function formatSecurityAuditTargetRef(ref: SecurityAuditTargetRef): string {
  if (isLegacyAuditPlaybookTarget(ref)) {
    throw new Error('Legacy playbook_id audit targets are no longer supported');
  }
  const releaseId = positiveAuditId(ref.release_id);
  const mode = releaseId ? { release_id: releaseId } : {};
  if (ref.scope === 'groups') {
    return JSON.stringify({
      scope: 'groups',
      group_ids: normalizePositiveIds(ref.group_ids),
      ...mode,
    });
  }
  if (ref.scope === 'hosts') {
    return JSON.stringify({
      scope: 'hosts',
      host_ids: normalizePositiveIds(ref.host_ids),
      ...mode,
    });
  }
  return JSON.stringify({
    scope: 'all',
    ...mode,
  });
}

export function validateSecurityAuditTarget(ref: SecurityAuditTargetRef): string {
  if (isLegacyAuditPlaybookTarget(ref)) {
    return 'security.errorLegacyPlaybookTarget';
  }
  if (ref.scope === 'all') return '';
  if (ref.scope === 'groups') {
    const gids = normalizePositiveIds(ref.group_ids);
    return gids.length > 0 ? '' : 'security.errorSelectGroup';
  }
  if (ref.scope === 'hosts') {
    const hids = normalizePositiveIds(ref.host_ids);
    if (hids.length === 0) return 'security.errorSelectHost';
    if (hids.length > MAX_SECURITY_AUDIT_HOSTS) return 'security.errorHostLimit';
    return '';
  }
  return 'security.errorSelectHost';
}

export type SecurityAuditReleaseState = 'loading' | 'loaded' | 'error';

export function findAuditPlanRelease<T extends { id: number }>(
  releases: readonly T[] | null | undefined,
  id: number | null | undefined,
): T | undefined {
  if (!Array.isArray(releases)) return undefined;
  const target = positiveAuditId(id);
  if (!target) return undefined;
  return releases.find((item) => item && item.id === target);
}

export function validateAuditPlanReleaseSelection(
  releaseId: number | null | undefined,
  releases: readonly { id: number }[] | null | undefined,
  state: SecurityAuditReleaseState,
  required = false,
): string {
  const id = positiveAuditId(releaseId);
  if (!id) return required ? 'security.errorSelectRelease' : '';
  if (state === 'loading') return 'security.errorReleaseLoading';
  if (state !== 'loaded') return 'security.errorReleaseMissing';
  return findAuditPlanRelease(releases, id) ? '' : 'security.errorReleaseMissing';
}

export function securityAuditInlineMessage(key: string, en: boolean): string {
  switch (key) {
    case 'security.errorSelectRelease':
      return en ? 'Select a published audit plan version.' : '请选择一个已发布体检方案版本。';
    case 'security.errorReleaseLoading':
      return en
        ? 'Published audit plan versions are still loading. Please wait.'
        : '已发布体检方案版本正在加载，请稍候。';
    case 'security.errorReleaseMissing':
      return en
        ? 'The selected published plan version is missing or unavailable. Choose an available version; it will not fall back automatically.'
        : '所选已发布体检方案版本缺失或不可用，请选择可用版本；不会自动回退到内置基线或其他版本。';
    case 'security.errorLegacyPlaybookTarget':
      return en
        ? 'Legacy playbook audit targets are no longer supported. Delete this task or create a new task with the built-in baseline or a published audit plan version; it will not fall back automatically.'
        : '不再支持旧版巡检剧本定时目标。请删除此任务，或改用内置基线、已发布体检方案版本新建任务；不会自动回退到默认基线。';
    default:
      return '';
  }
}
