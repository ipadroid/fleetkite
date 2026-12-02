import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  DEFAULT_AUDIT_POLICY,
  filterFindings,
  formatSecurityAuditTargetRef,
  getScoreGrade,
  MAX_SECURITY_AUDIT_HOSTS,
  parseAllowedPortsInput,
  parseSecurityAuditTargetRef,
  sortFindingsBySeverity,
  validateAuditPolicy,
  validateSecurityAuditTarget,
} from './src/services/security-audit-utils.ts';

const frontendDir = path.dirname(fileURLToPath(import.meta.url));

// 1. 风险等级排序与筛选测试
{
  const findings = [
    { id: 'system_health', category: 'system', severity: 'pass', title_key: 'security.finding.system_health', title: '系统健康', summary: '', evidence: '', recommendation: '' },
    { id: 'ssh_config', category: 'ssh', severity: 'high', title_key: 'security.finding.ssh_config', title: 'SSH', summary: '', evidence: '', recommendation: '' },
    { id: 'pending_updates', category: 'system', severity: 'info', title_key: 'security.finding.pending_updates', title: '更新', summary: '', evidence: '', recommendation: '' },
    { id: 'exposed_ports', category: 'network', severity: 'low', title_key: 'security.finding.exposed_ports', title: '端口', summary: '', evidence: '', recommendation: '' },
    { id: 'firewall_fail2ban', category: 'network', severity: 'medium', title_key: 'security.finding.firewall_fail2ban', title: '防火墙', summary: '', evidence: '', recommendation: '' },
  ];
  const sorted = sortFindingsBySeverity(findings);
  assert.deepEqual(
    sorted.map((f) => f.severity),
    ['high', 'medium', 'low', 'info', 'pass'],
  );
  assert.equal(filterFindings(findings, 'risks').length, 3);
  assert.equal(filterFindings(findings, 'high').length, 1);
  assert.equal(filterFindings(findings, 'medium').length, 1);
}

// 2. 评分等级映射测试
{
  assert.equal(getScoreGrade(95, 'scanned'), 'excellent');
  assert.equal(getScoreGrade(80, 'scanned'), 'good');
  assert.equal(getScoreGrade(60, 'scanned'), 'warning');
  assert.equal(getScoreGrade(30, 'scanned'), 'critical');
  assert.equal(getScoreGrade(100, 'unreachable'), 'unreachable');
}

// 3. 目标范围序列化、解析与校验测试
{
  assert.equal(formatSecurityAuditTargetRef({ scope: 'all' }), '{"scope":"all"}');
  assert.equal(validateSecurityAuditTarget({ scope: 'all' }), '');
  assert.equal(validateSecurityAuditTarget({ scope: 'groups', group_ids: [] }), 'security.errorSelectGroup');
  assert.equal(validateSecurityAuditTarget({ scope: 'groups', group_ids: [2, 1, 2] }), '');
  assert.equal(
    formatSecurityAuditTargetRef({ scope: 'groups', group_ids: [3, 1, 3] }),
    '{"scope":"groups","group_ids":[1,3]}',
  );
  assert.deepEqual(parseSecurityAuditTargetRef('{"scope":"hosts","host_ids":[5,2,5]}'), {
    scope: 'hosts',
    host_ids: [2, 5],
  });
  const tooMany = Array.from({ length: MAX_SECURITY_AUDIT_HOSTS + 1 }, (_, i) => i + 1);
  assert.equal(validateSecurityAuditTarget({ scope: 'hosts', host_ids: tooMany }), 'security.errorHostLimit');
  assert.equal(
    formatSecurityAuditTargetRef({ scope: 'all', playbook_id: 42 }),
    '{"scope":"all","playbook_id":42}',
  );
  assert.deepEqual(parseSecurityAuditTargetRef('{"scope":"groups","group_ids":[3,1],"playbook_id":9}'), {
    scope: 'groups',
    group_ids: [1, 3],
    playbook_id: 9,
  });
}

// 4. 白名单端口解析与基线策略阈值校验测试
{
  assert.deepEqual(parseAllowedPortsInput(''), { ports: [], errorKey: '' });
  assert.deepEqual(parseAllowedPortsInput('6379, 80, 443 80'), {
    ports: [80, 443, 6379],
    errorKey: '',
  });
  assert.equal(parseAllowedPortsInput('80, abc').errorKey, 'security.policyErrorInvalidPort');
  assert.equal(parseAllowedPortsInput('70000').errorKey, 'security.policyErrorPortRange');
  const overLimitPorts = Array.from({ length: 129 }, (_, i) => i + 1).join(',');
  assert.equal(parseAllowedPortsInput(overLimitPorts).errorKey, 'security.policyErrorPortsLimit');

  assert.equal(validateAuditPolicy(DEFAULT_AUDIT_POLICY).errorKey, '');
  assert.equal(
    validateAuditPolicy({ ...DEFAULT_AUDIT_POLICY, ssh_bruteforce_high: 10, ssh_bruteforce_medium: 20 }).errorKey,
    'security.policyErrorBruteOrder',
  );
  assert.equal(
    validateAuditPolicy({ ...DEFAULT_AUDIT_POLICY, disk_high_percent: 70, disk_medium_percent: 80 }).errorKey,
    'security.policyErrorDiskOrder',
  );
  assert.equal(
    validateAuditPolicy({ ...DEFAULT_AUDIT_POLICY, mem_high_percent: 80, mem_medium_percent: 85 }).errorKey,
    'security.policyErrorMemOrder',
  );
  assert.equal(
    validateAuditPolicy({ ...DEFAULT_AUDIT_POLICY, high_cpu_percent: 120 }).errorKey,
    'security.policyErrorPercentRange',
  );
}

// 5. 校验新增安全体检与定时任务 i18n 中英文键 100% 对等，且页面不含 window.confirm/alert/prompt
{
  const i18nSource = readFileSync(path.join(frontendDir, 'src/i18n/index.tsx'), 'utf8');
  const zhStart = i18nSource.indexOf('  zh: {');
  const enStart = i18nSource.indexOf('  en: {');
  assert.ok(zhStart >= 0 && enStart > zhStart);

  const extractKeys = (block) => [...block.matchAll(/'([^']+)':/g)].map((m) => m[1]);
  const zhKeys = extractKeys(i18nSource.slice(zhStart, enStart));
  const enKeys = extractKeys(i18nSource.slice(enStart));
  const zhSet = new Set(zhKeys);
  const enSet = new Set(enKeys);
  assert.deepEqual(zhKeys.filter((k) => !enSet.has(k)), [], 'Missing English translation keys');
  assert.deepEqual(enKeys.filter((k) => !zhSet.has(k)), [], 'Missing Chinese translation keys');

  for (const requiredKey of [
    'nav.security',
    'security.title',
    'security.generateRemediationBtn',
    'security.policyBtn',
    'security.viewScriptBtn',
    'security.saveAsPlaybookBtn',
    'security.auditModePlaybook',
    'schedules.targetTypeSecurityAudit',
    'schedules.securityModeLabel',
    'schedules.status.risk',
    'schedules.securityNotifyHint',
  ]) {
    assert.ok(zhSet.has(requiredKey), `Missing zh key: ${requiredKey}`);
    assert.ok(enSet.has(requiredKey), `Missing en key: ${requiredKey}`);
  }

  for (const rel of [
    'src/pages/SecurityAudit.tsx',
    'src/pages/ScheduledTasks.tsx',
    'src/components/Schedule/ScheduledTaskModal.tsx',
    'src/components/SecurityAudit/AuditPolicyModal.tsx',
    'src/components/SecurityAudit/AuditScriptModal.tsx',
  ]) {
    const src = readFileSync(path.join(frontendDir, rel), 'utf8');
    assert.equal(/window\.(confirm|alert|prompt)/.test(src), false, `${rel} must not use window.confirm/alert/prompt`);
  }
}

console.log('security-audit frontend utils & i18n parity tests passed.');
