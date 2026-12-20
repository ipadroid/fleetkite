import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  DEFAULT_AUDIT_POLICY,
  filterFindings,
  formatReportScore,
  formatSecurityAuditTargetRef,
  getFindingStatus,
  getHostCoverage,
  getHostScoreText,
  getReportGrade,
  getScoredHosts,
  getScoreGrade,
  getSecurityAuditCompletionToast,
  isReportScoreUnavailable,
  MAX_SECURITY_AUDIT_HOSTS,
  NO_SCORE_PLACEHOLDER,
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
  assert.throws(() => formatSecurityAuditTargetRef({ scope:'all',playbook_id:42 }));
  assert.throws(() => parseSecurityAuditTargetRef('{"scope":"groups","group_ids":[3,1],"playbook_id":9}'));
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
    'schedules.targetTypeSecurityAudit',
    'schedules.securityModeLabel',
    'schedules.status.risk',
    'schedules.securityNotifyHint',
    'security.grade.unscored',
    'security.scoreUnavailableNote',
    'security.scoredHostsNote',
    'security.scoredHostsCompact',
    'security.checkCoverage',
    'security.coverageNoApplicable',
    'security.coverageIncomplete',
    'security.checkStatus.incomplete',
    'security.checkStatus.disabled',
    'security.scanCompletedNoScoreToast',
  ]) {
    assert.ok(zhSet.has(requiredKey), `Missing zh key: ${requiredKey}`);
    assert.ok(enSet.has(requiredKey), `Missing en key: ${requiredKey}`);
  }

  for (const rel of [
    'src/pages/SecurityAudit.tsx',
    'src/pages/ScheduledTasks.tsx',
    'src/components/Schedule/ScheduledTaskModal.tsx',
    'src/components/SecurityAudit/AuditPolicyModal.tsx',
  ]) {
    const src = readFileSync(path.join(frontendDir, rel), 'utf8');
    assert.equal(/window\.(confirm|alert|prompt)/.test(src), false, `${rel} must not use window.confirm/alert/prompt`);
  }
}


// 6. 无分状态、主机覆盖率与单项状态纯函数测试
{
  const finding = (overrides = {}) => ({
    id: 'ssh_config',
    category: 'ssh',
    severity: 'high',
    title_key: 'security.finding.ssh_config',
    title: 'SSH',
    summary: '',
    evidence: '',
    recommendation: '',
    ...overrides,
  });

  assert.equal(getHostCoverage({ status: 'scanned', score: 0 }).known, false);
  assert.equal(getHostCoverage({ status: 'scanned', score: 0 }).state, 'unknown');
  assert.equal(getHostScoreText({ status: 'scanned', score: 0 }), '0');

  const incompleteHost = {
    status: 'scanned',
    score: 0,
    score_unavailable: true,
    completed_checks: 7,
    applicable_checks: 8,
  };
  assert.equal(getHostScoreText(incompleteHost), NO_SCORE_PLACEHOLDER);
  assert.equal(getHostScoreText(incompleteHost), '—');
  assert.deepEqual(getHostCoverage(incompleteHost), {
    state: 'incomplete',
    known: true,
    completed: 7,
    applicable: 8,
  });

  const zeroCompletedHost = { status: 'scanned', score_unavailable: true, applicable_checks: 8 };
  assert.deepEqual(getHostCoverage(zeroCompletedHost), {
    state: 'incomplete',
    known: true,
    completed: 0,
    applicable: 8,
  });

  const noApplicableHost = { status: 'scanned', score: 0, score_unavailable: true };
  assert.deepEqual(getHostCoverage(noApplicableHost), {
    state: 'no_applicable',
    known: true,
    completed: 0,
    applicable: 0,
  });

  const completeHost = {
    status: 'scanned',
    score: 90,
    completed_checks: 8,
    applicable_checks: 8,
  };
  assert.deepEqual(getHostCoverage(completeHost), {
    state: 'complete',
    known: true,
    completed: 8,
    applicable: 8,
  });
  assert.equal(getHostScoreText(completeHost), '90');
  assert.equal(getHostScoreText({ status: 'unreachable', score: 0, score_unavailable: true }), null);

  const unavailableReport = {
    average_score: 0,
    score_unavailable: true,
    scored_hosts: 0,
    scanned_hosts: 1,
    total_hosts: 2,
  };
  assert.equal(isReportScoreUnavailable(unavailableReport), true);
  assert.equal(formatReportScore(unavailableReport), '—');
  assert.equal(getScoredHosts(unavailableReport), 0);
  assert.equal(getReportGrade(unavailableReport), null);
  assert.deepEqual(getSecurityAuditCompletionToast(unavailableReport), {
    key: 'security.scanCompletedNoScoreToast',
    params: { scanned: 1, total: 2 },
  });

  const partialReport = {
    average_score: 85,
    scored_hosts: 1,
    scanned_hosts: 2,
    total_hosts: 3,
  };
  assert.equal(isReportScoreUnavailable(partialReport), false);
  assert.equal(formatReportScore(partialReport), '85');
  assert.equal(getScoredHosts(partialReport), 1);
  assert.equal(getReportGrade(partialReport), 'good');
  assert.deepEqual(getSecurityAuditCompletionToast(partialReport), {
    key: 'security.scanCompletedToast',
    params: { score: 85, scanned: 2, total: 3, scored: 1 },
  });

  const legacyZeroReport = { average_score: 0, scanned_hosts: 2, total_hosts: 2 };
  assert.equal(isReportScoreUnavailable(legacyZeroReport), false);
  assert.equal(formatReportScore(legacyZeroReport), '0');
  assert.equal(getScoredHosts(legacyZeroReport), 2);
  assert.equal(getScoredHosts({ ...legacyZeroReport, scored_hosts: 0 }), 2);
  assert.equal(getReportGrade(legacyZeroReport), 'critical');
  assert.deepEqual(getSecurityAuditCompletionToast(legacyZeroReport), {
    key: 'security.scanCompletedToast',
    params: { score: 0, scanned: 2, total: 2, scored: 2 },
  });

  const explicitZeroReport = {
    average_score: 0,
    score_unavailable: false,
    scored_hosts: 2,
    scanned_hosts: 2,
    total_hosts: 2,
  };
  assert.equal(isReportScoreUnavailable(explicitZeroReport), false);
  assert.equal(formatReportScore(explicitZeroReport), '0');
  assert.equal(getReportGrade({ average_score: 0, scanned_hosts: 0 }), 'unreachable');

  assert.equal(getFindingStatus({}), 'checked');
  assert.equal(getFindingStatus({ status: 'checked' }), 'checked');
  assert.equal(getFindingStatus({ status: 'incomplete' }), 'incomplete');
  assert.equal(getFindingStatus({ status: 'disabled' }), 'disabled');

  const findings = [
    finding({ id: 'legacy-high', status: undefined, severity: 'high' }),
    finding({ id: 'checked-medium', status: 'checked', severity: 'medium' }),
    finding({ id: 'incomplete-high', status: 'incomplete', severity: 'high' }),
    finding({ id: 'disabled-low', status: 'disabled', severity: 'low' }),
  ];
  assert.deepEqual(filterFindings(findings, 'risks').map((f) => f.id), ['legacy-high', 'incomplete-high', 'checked-medium']);
  assert.deepEqual(filterFindings(findings, 'high').map((f) => f.id), ['legacy-high', 'incomplete-high']);
  assert.deepEqual(filterFindings(findings, 'medium').map((f) => f.id), ['checked-medium']);
  assert.equal(filterFindings(findings, 'all').length, 4);
}

// 7. 报告、历史与明细真实渲染测试（中英文）
{
  const require = createRequire(import.meta.url);
  const esbuild = require('esbuild');
  const result = await esbuild.build({
    stdin: {
      contents: `
        export { I18nProvider } from './src/i18n/index.tsx';
        export { SecurityAuditReportView, SecurityAuditHistoryTable } from './src/components/SecurityAudit/SecurityAuditReportView.tsx';
      `,
      resolveDir: frontendDir,
      loader: 'tsx',
    },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server'],
    plugins: [{
      name: 'stub-css',
      setup(build) {
        build.onResolve({ filter: /\.css$/ }, (args) => ({ path: args.path, namespace: 'stub-css' }));
        build.onLoad({ filter: /.*/, namespace: 'stub-css' }, () => ({ contents: '' }));
      },
    }],
  });
  const mod = { exports: {} };
  new Function('exports', 'require', 'module', result.outputFiles[0].text)(mod.exports, require, mod);
  const { I18nProvider, SecurityAuditReportView, SecurityAuditHistoryTable } = mod.exports;

  const withLocale = (lang, render) => {
    const storage = { getItem: () => lang, setItem: () => {} };
    globalThis.localStorage = storage;
    globalThis.window = { localStorage: storage };
    try {
      return render();
    } finally {
      delete globalThis.window;
      delete globalThis.localStorage;
    }
  };

  const finding = (overrides = {}) => ({
    id: 'ssh_config',
    category: 'ssh',
    severity: 'high',
    title_key: 'security.finding.ssh_config',
    title: 'SSH',
    summary: 'summary text',
    evidence: '',
    recommendation: '',
    ...overrides,
  });

  const host = (overrides = {}) => ({
    host_id: 1,
    name: 'Noble',
    ip: '10.0.0.1',
    port: 22,
    user: 'ops',
    status: 'scanned',
    score: 0,
    grade: 'critical',
    high_count: 0,
    medium_count: 0,
    low_count: 0,
    info_count: 0,
    pass_count: 0,
    findings: [],
    ...overrides,
  });

  const report = (overrides = {}) => ({
    id: 7,
    trigger_source: 'manual',
    source_type: 'builtin',
    target_summary: 'all hosts',
    started_at: '2026-12-20T01:00:00Z',
    ended_at: '2026-12-20T01:00:05Z',
    duration_ms: 5000,
    status: 'completed',
    total_hosts: 2,
    scanned_hosts: 2,
    unreachable_hosts: 0,
    average_score: 0,
    high_count: 0,
    medium_count: 0,
    low_count: 0,
    info_count: 0,
    pass_count: 0,
    top_risks: [],
    hosts: [],
    ...overrides,
  });

  const renderReportHtml = (lang, currentReport, selectedHostId, findingFilter = 'all') => withLocale(lang, () =>
    renderToStaticMarkup(
      React.createElement(
        I18nProvider,
        null,
        React.createElement(SecurityAuditReportView, {
          report: currentReport,
          selectedHostId: selectedHostId ?? currentReport.hosts[0]?.host_id ?? null,
          findingFilter,
          expandedEvidence: {},
          creatingTemplate: '',
          onSelectHost: () => {},
          onFindingFilterChange: () => {},
          onSetEvidenceOpen: () => {},
          onCreateRemediation: () => {},
          onOpenTerminal: () => {},
        }),
      ),
    ),
  );

  const release = report({
    source_type: 'audit_plan', release_id: 11, audit_protocol: 1, plan_sha256: 'pinned', release_digest: 'digest',
    hosts: [host({host_id: 8})], comparison: {previous_id: 7, changes: [
      {host_id: 8, id: 'sshd', state: 'resolved'}, {host_id: 8, id: 'updates', state: 'changed'},
      {host_id: 99, id: 'other-host-risk', state: 'new'},
    ]},
  });
  assert.match(renderReportHtml('zh', release), /只读体检方案 #11.*发布快照.*digest.*对比报告 #7.*已确认解决.*sshd.*口径变化或已移除/s);
  assert.match(renderReportHtml('en', release), /Published snapshot.*Compared with report #7.*Confirmed resolved/s);
  assert.doesNotMatch(renderReportHtml('en', release), /other-host-risk/);
  const dimensions = report({ hosts: [host({ score_version: 'baseline-v1', health_score: 0, findings: [{id:'clock', dimension:'health', title:'Clock', status:'checked', severity:'pass'}] })] });
  assert.match(renderReportHtml('zh', dimensions), /平均综合分.*>健康<.*Clock/s);
  assert.match(renderReportHtml('en', dimensions), />Health<.*Clock/s);
  assert.match(renderReportHtml('zh', dimensions), /安全分 —.*健康分 0/s);
  assert.match(renderReportHtml('en', dimensions), /Security —.*Health 0/s);

  // 7.1 无分报告：所有已扫描主机都无正式分数，但仍保留风险、单项状态与覆盖原因
  const unavailableReport = report({
    score_unavailable: true,
    scored_hosts: 0,
    average_score: 0,
    total_hosts: 2,
    scanned_hosts: 2,
    high_count: 1,
    medium_count: 1,
    top_risks: ['SSH root login enabled'],
    hosts: [
      host({
        host_id: 1,
        name: 'Noble',
        score: 0,
        grade: 'excellent',
        score_unavailable: true,
        completed_checks: 7,
        applicable_checks: 8,
        high_count: 1,
        findings: [
          finding({ id: 'ssh_config', status: 'checked', severity: 'high' }),
          finding({
            id: 'pending_updates',
            status: 'incomplete',
            severity: 'high',
            title_key: 'security.finding.pending_updates',
          }),
          finding({
            id: 'exposed_ports',
            status: 'disabled',
            severity: 'low',
            title_key: 'security.finding.exposed_ports',
          }),
        ],
      }),
      host({
        host_id: 2,
        name: 'Rocky',
        ip: '10.0.0.2',
        score: 0,
        grade: 'excellent',
        score_unavailable: true,
      }),
    ],
  });

  const planReport = { ...unavailableReport, source_type: 'audit_plan', playbook_name: 'Web <demo>',
    playbook_id: 9, audit_protocol: 1, plan_sha256: 'a'.repeat(64), plugin_digests: {'fleetkite/service-status': 'b'.repeat(64)} };
  const planMarkup = renderReportHtml('zh', planReport);
  assert.ok(planMarkup.includes('只读体检方案') && planMarkup.includes('Web &lt;demo&gt;'));
  assert.ok(planMarkup.includes(planReport.plan_sha256) && planMarkup.includes('fleetkite/service-status') && planMarkup.includes('b'.repeat(64)));
  assert.ok(renderReportHtml('en', planReport).includes('Plan version and plugin digests'));
  const zhUnavailable = renderReportHtml('zh', unavailableReport);
  assert.ok(zhUnavailable.includes('—'), 'unavailable score must render em dash');
  assert.ok(zhUnavailable.includes('>—<'), 'unavailable score number must be em dash');
  assert.ok(zhUnavailable.includes('未评分'), 'unavailable report/host must show not scored badge');
  assert.ok(zhUnavailable.includes('无可用评分'), 'report must explain score unavailable');
  assert.ok(zhUnavailable.includes('已扫描 2/2 台主机'), 'report must keep host coverage');
  assert.ok(zhUnavailable.includes('SSH root login enabled'), 'partial/no-score report must keep risks');
  assert.ok(zhUnavailable.includes('已完成 7/8 项'), 'host coverage must show completed/applicable');
  assert.ok(zhUnavailable.includes('未完成'), 'incomplete coverage/check status must be shown');
  assert.ok(zhUnavailable.includes('无适用项'), 'no applicable checks must be distinguished');
  assert.ok(zhUnavailable.includes('不适用'), 'disabled finding must be marked not applicable');
  assert.equal(zhUnavailable.includes('优秀'), false, 'unavailable score must not show excellent');
  assert.equal(/security-score-number">0</.test(zhUnavailable), false, 'unavailable score must not show 0');

  const zhHigh = renderReportHtml('zh', unavailableReport, 1, 'high');
  assert.ok(zhHigh.includes('系统待修复安全更新'));
  assert.match(zhHigh, /badge-danger">高危<\/span><span class="badge badge-warning">未完成<\/span>/);
  assert.equal(zhHigh.match(/security-finding-card sev-high/g)?.length, 2);

  const enUnavailable = renderReportHtml('en', unavailableReport);
  assert.ok(enUnavailable.includes('>—<'));
  assert.ok(enUnavailable.includes('Not scored'));
  assert.ok(enUnavailable.includes('Score unavailable'));
  assert.ok(enUnavailable.includes('2/2 hosts scanned'));
  assert.ok(enUnavailable.includes('SSH root login enabled'));
  assert.ok(enUnavailable.includes('7/8 checks completed'));
  assert.ok(enUnavailable.includes('Incomplete'));
  assert.ok(enUnavailable.includes('No applicable checks'));
  assert.ok(enUnavailable.includes('Not applicable'));
  assert.equal(enUnavailable.includes('Excellent'), false);
  assert.equal(/security-score-number">0</.test(enUnavailable), false);

  // 7.2 部分结果：有 1 台参与平均，同时保留覆盖率、风险与未完成主机
  const partialReport = report({
    id: 8,
    status: 'partial',
    total_hosts: 3,
    scanned_hosts: 2,
    unreachable_hosts: 1,
    average_score: 82,
    scored_hosts: 1,
    score_unavailable: false,
    high_count: 1,
    medium_count: 2,
    top_risks: ['Exposed port 22'],
    hosts: [
      host({
        host_id: 1,
        name: 'Noble',
        score: 86,
        grade: 'good',
        completed_checks: 8,
        applicable_checks: 8,
        high_count: 1,
        findings: [finding({ id: 'ssh_config', status: 'checked', severity: 'high' })],
      }),
      host({
        host_id: 2,
        name: 'Rocky',
        ip: '10.0.0.2',
        score: 0,
        grade: 'excellent',
        score_unavailable: true,
        completed_checks: 6,
        applicable_checks: 8,
        findings: [finding({
          id: 'pending_updates',
          status: 'incomplete',
          severity: 'medium',
          title_key: 'security.finding.pending_updates',
        })],
      }),
      host({
        host_id: 3,
        name: 'Down',
        ip: '10.0.0.3',
        status: 'unreachable',
        grade: 'unreachable',
      }),
    ],
  });

  const zhPartial = renderReportHtml('zh', partialReport);
  assert.ok(/security-score-number">82</.test(zhPartial), 'available average must show 82');
  assert.ok(zhPartial.includes('良好'));
  assert.ok(zhPartial.includes('平均分基于 1/3 台主机'));
  assert.ok(zhPartial.includes('已扫描 2/3 台主机'));
  assert.ok(zhPartial.includes('不可达 1 台'));
  assert.ok(zhPartial.includes('Exposed port 22'));
  assert.ok(zhPartial.includes('已完成 8/8 项'));
  assert.ok(zhPartial.includes('已完成 6/8 项'));
  assert.ok(zhPartial.includes('未完成'));
  assert.ok(zhPartial.includes('86'), 'scored host keeps numeric score');

  const enPartial = renderReportHtml('en', partialReport);
  assert.ok(/security-score-number">82</.test(enPartial));
  assert.ok(enPartial.includes('Average based on 1/3 hosts'));
  assert.ok(enPartial.includes('2/3 hosts scanned'));
  assert.ok(enPartial.includes('1 unreachable'));
  assert.ok(enPartial.includes('8/8 checks completed'));
  assert.ok(enPartial.includes('6/8 checks completed'));
  assert.ok(enPartial.includes('Exposed port 22'));

  // 7.3 旧报告与真正 0 分保持数值展示，不误判为无分
  const legacyReport = report({
    id: 1,
    total_hosts: 1,
    scanned_hosts: 1,
    average_score: 0,
    pass_count: 1,
    hosts: [
      host({
        host_id: 1,
        score: 0,
        grade: 'critical',
        pass_count: 1,
        findings: [finding({
          id: 'system_health',
          severity: 'pass',
          title_key: 'security.finding.system_health',
        })],
      }),
    ],
  });

  const zhLegacy = renderReportHtml('zh', legacyReport);
  assert.ok(/security-score-number">0</.test(zhLegacy), 'legacy zero score must stay 0');
  assert.ok(zhLegacy.includes('平均分基于 1/1 台主机'));
  assert.ok(zhLegacy.includes('安全'));
  assert.equal(zhLegacy.includes('未评分'), false);
  assert.equal(zhLegacy.includes('无可用评分'), false);
  assert.equal(zhLegacy.includes('无适用项'), false);
  assert.equal(/已完成 \d+\/\d+ 项/.test(zhLegacy), false, 'legacy host has no coverage fields');

  const enLegacy = renderReportHtml('en', legacyReport);
  assert.ok(/security-score-number">0</.test(enLegacy));
  assert.ok(enLegacy.includes('Average based on 1/1 hosts'));
  assert.equal(enLegacy.includes('Not scored'), false);

  // 7.4 历史列表：无分显示 —，真正 0 分保留 0，并说明参与平均台数与覆盖率
  const summary = (overrides = {}) => ({
    id: 1,
    trigger_source: 'manual',
    source_type: 'builtin',
    target_summary: 'target',
    status: 'completed',
    total_hosts: 2,
    scanned_hosts: 2,
    unreachable_hosts: 0,
    average_score: 0,
    high_count: 0,
    medium_count: 0,
    low_count: 0,
    info_count: 0,
    pass_count: 0,
    duration_ms: 1000,
    started_at: '2026-12-20T01:00:00Z',
    ended_at: '2026-12-20T01:00:01Z',
    created_at: '2026-12-20T01:00:01Z',
    ...overrides,
  });

  const history = [
    summary({
      id: 10,
      target_summary: 'Unavailable Target',
      total_hosts: 2,
      scanned_hosts: 1,
      average_score: 0,
      score_unavailable: true,
      scored_hosts: 0,
      high_count: 1,
    }),
    summary({
      id: 11,
      source_type: 'audit_plan',
      playbook_name: 'Web check',
      target_summary: 'Partial Target',
      total_hosts: 3,
      scanned_hosts: 2,
      average_score: 85,
      scored_hosts: 1,
      medium_count: 1,
    }),
    summary({
      id: 12,
      target_summary: 'Legacy Target',
      total_hosts: 2,
      scanned_hosts: 2,
      average_score: 0,
      low_count: 1,
    }),
  ];

  const renderHistoryHtml = (lang) => withLocale(lang, () =>
    renderToStaticMarkup(
      React.createElement(
        I18nProvider,
        null,
        React.createElement(SecurityAuditHistoryTable, {
          reports: history,
          onOpenReport: () => {},
          onExportHtml: () => {},
          onDeleteReport: () => {},
        }),
      ),
    ),
  );

  const zhHistory = renderHistoryHtml('zh');
  assert.ok(zhHistory.includes('只读体检方案') && zhHistory.includes('Web check'));
  const zhRows = zhHistory.split('<tr>');
  const zhUnavailableRow = zhRows.find((row) => row.includes('Unavailable Target'));
  const zhPartialRow = zhRows.find((row) => row.includes('Partial Target'));
  const zhLegacyRow = zhRows.find((row) => row.includes('Legacy Target'));
  assert.ok(zhUnavailableRow && zhPartialRow && zhLegacyRow);
  assert.ok(zhUnavailableRow.includes('>—<'), 'unavailable history score must be em dash');
  assert.ok(zhUnavailableRow.includes('未评分'));
  assert.ok(zhUnavailableRow.includes('已扫描 1/2 台主机'));
  assert.ok(zhUnavailableRow.includes('高危 1'));
  assert.equal(/>0</.test(zhUnavailableRow), false, 'unavailable history must not show average 0');
  assert.ok(zhUnavailableRow.includes('Unavailable Target'));
  assert.ok(zhPartialRow.includes('>85<'));
  assert.ok(zhPartialRow.includes('1/3 台参与平均'));
  assert.ok(zhPartialRow.includes('已扫描 2/3 台主机'));
  assert.ok(zhPartialRow.includes('中危 1'));
  assert.ok(zhLegacyRow.includes('>0<'), 'legacy history zero score must stay 0');
  assert.ok(zhLegacyRow.includes('2/2 台参与平均'));
  assert.ok(zhLegacyRow.includes('低危 1'));
  assert.equal(zhLegacyRow.includes('未评分'), false);

  const enHistory = renderHistoryHtml('en');
  const enRows = enHistory.split('<tr>');
  const enUnavailableRow = enRows.find((row) => row.includes('Unavailable Target'));
  const enPartialRow = enRows.find((row) => row.includes('Partial Target'));
  const enLegacyRow = enRows.find((row) => row.includes('Legacy Target'));
  assert.ok(enUnavailableRow && enPartialRow && enLegacyRow);
  assert.ok(enUnavailableRow.includes('>—<'));
  assert.ok(enUnavailableRow.includes('Not scored'));
  assert.ok(enUnavailableRow.includes('1/2 hosts scanned'));
  assert.equal(/>0</.test(enUnavailableRow), false);
  assert.ok(enPartialRow.includes('>85<'));
  assert.ok(enPartialRow.includes('1/3 hosts scored'));
  assert.ok(enLegacyRow.includes('>0<'));
  assert.ok(enLegacyRow.includes('2/2 hosts scored'));

  // 7.5 页面确实走新组件与无分/覆盖率 toast 路径
  const securityPageSource = readFileSync(path.join(frontendDir, 'src/pages/SecurityAudit.tsx'), 'utf8');
  assert.match(securityPageSource, /getSecurityAuditCompletionToast\(rep\)/);
  assert.match(securityPageSource, /<SecurityAuditReportView/);
  assert.match(securityPageSource, /<SecurityAuditHistoryTable/);
  assert.doesNotMatch(securityPageSource, /toast\.success\(t\('security\.scanCompletedToast'/);

  // 7.6 完成 toast 的双语模板包含覆盖率、参与平均台数与无分文案
  const i18nSource = readFileSync(path.join(frontendDir, 'src/i18n/index.tsx'), 'utf8');
  const zhStart = i18nSource.indexOf('  zh: {');
  const enStart = i18nSource.indexOf('  en: {');
  const zhBlock = i18nSource.slice(zhStart, enStart);
  const enBlock = i18nSource.slice(enStart);
  assert.ok(zhBlock.includes("'security.scoredHostsNote': '平均分基于 {scored}/{total} 台主机'"));
  assert.ok(zhBlock.includes("'security.scoredHostsCompact': '{scored}/{total} 台参与平均'"));
  assert.ok(zhBlock.includes("'security.scanCompletedNoScoreToast': '安全体检结束，无可用评分（已扫描 {scanned}/{total} 台主机）'"));
  assert.ok(zhBlock.includes("'security.scanCompletedToast': '安全体检完成，平均综合分 {score} 分（已扫描 {scanned}/{total} 台主机，{scored} 台参与平均）'"));
  assert.ok(enBlock.includes("'security.scoredHostsNote': 'Average based on {scored}/{total} hosts'"));
  assert.ok(enBlock.includes("'security.scoredHostsCompact': '{scored}/{total} hosts scored'"));
  assert.ok(enBlock.includes("'security.scanCompletedNoScoreToast': 'Security audit finished. No score available ({scanned}/{total} hosts scanned)'"));
  assert.ok(enBlock.includes("'security.scanCompletedToast': 'Security audit finished. Average score: {score} ({scanned}/{total} hosts scanned, {scored} scored)'"));
  for (const block of [zhBlock, enBlock]) {
    const noScoreLine = block.split('\n').find((line) => line.includes("'security.scanCompletedNoScoreToast'"));
    assert.ok(noScoreLine);
    assert.equal(noScoreLine.includes('{score}'), false);
    assert.equal(noScoreLine.includes('优秀'), false);
    assert.equal(noScoreLine.includes('Excellent'), false);
  }
}

// 8. 安全体检运行状态组件与进度纯函数测试（中英文、无虚构百分比、可访问性）
{
  const require = createRequire(import.meta.url);
  const esbuild = require('esbuild');
  const result = await esbuild.build({
    stdin: {
      contents: `
        export { I18nProvider } from './src/i18n/index.tsx';
        export { AuditRunStatus, formatElapsedTime, getAuditProgressState } from './src/components/SecurityAudit/AuditRunStatus.tsx';
      `,
      resolveDir: frontendDir,
      loader: 'tsx',
    },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server'],
    plugins: [{
      name: 'stub-css',
      setup(build) {
        build.onResolve({ filter: /\.css$/ }, (args) => ({ path: args.path, namespace: 'stub-css' }));
        build.onLoad({ filter: /.*/, namespace: 'stub-css' }, () => ({ contents: '' }));
      },
    }],
  });
  const mod = { exports: {} };
  new Function('exports', 'require', 'module', result.outputFiles[0].text)(mod.exports, require, mod);
  const { I18nProvider, AuditRunStatus, formatElapsedTime, getAuditProgressState } = mod.exports;

  // 8.1 已用时间格式化
  assert.equal(formatElapsedTime(-1000), '0:00');
  assert.equal(formatElapsedTime(0), '0:00');
  assert.equal(formatElapsedTime(5400), '0:05');
  assert.equal(formatElapsedTime(65000), '1:05');
  assert.equal(formatElapsedTime(3661000), '1:01:01');

  // 8.2 进度状态：无真实进度时不得虚构百分比
  assert.deepEqual(getAuditProgressState(null), {
    determinate: false,
    scanned: 0,
    total: 0,
    percent: null,
    currentHost: '',
  });
  assert.deepEqual(getAuditProgressState({ total_hosts: 0, scanned_hosts: 0, current_host: '' }), {
    determinate: false,
    scanned: 0,
    total: 0,
    percent: null,
    currentHost: '',
  });
  assert.deepEqual(getAuditProgressState({ total_hosts: 4, scanned_hosts: 0, current_host: 'web-1' }), {
    determinate: false,
    scanned: 0,
    total: 4,
    percent: null,
    currentHost: 'web-1',
  });
  assert.deepEqual(getAuditProgressState({ total_hosts: 3, scanned_hosts: 1, current_host: 'web-1' }), {
    determinate: true,
    scanned: 1,
    total: 3,
    percent: 33,
    currentHost: 'web-1',
  });
  assert.deepEqual(getAuditProgressState({ total_hosts: 2, scanned_hosts: 5, current_host: 'web-2' }), {
    determinate: true,
    scanned: 2,
    total: 2,
    percent: 100,
    currentHost: 'web-2',
  });

  const withLocale = (lang, render) => {
    const storage = { getItem: () => lang, setItem: () => {} };
    globalThis.localStorage = storage;
    globalThis.window = { localStorage: storage };
    try {
      return render();
    } finally {
      delete globalThis.window;
      delete globalThis.localStorage;
    }
  };

  const renderStatus = (lang, props) => withLocale(lang, () =>
    renderToStaticMarkup(
      React.createElement(
        I18nProvider,
        null,
        React.createElement(AuditRunStatus, props),
      ),
    ),
  );

  // 8.3 准备阶段 / SSH 检查阶段 / 信任阶段（中英文）
  const zhPreparing = renderStatus('zh', {
    phase: 'preparing_plan',
    planName: '标准体检',
    hostCount: 3,
    elapsedMs: 2000,
  });
  assert.match(zhPreparing, /role="status"/);
  assert.match(zhPreparing, /aria-live="polite"/);
  assert.match(zhPreparing, /aria-busy="true"/);
  assert.ok(zhPreparing.includes('正在准备体检方案…'));
  assert.ok(zhPreparing.includes('标准体检 · 3 台主机'));
  assert.ok(zhPreparing.includes('0:02'));
  assert.equal(zhPreparing.includes('role="progressbar"'), false);

  const enChecking = renderStatus('en', {
    phase: 'checking_keys',
    planName: 'Standard audit',
    hostCount: 2,
    elapsedMs: 4000,
  });
  assert.ok(enChecking.includes('Checking SSH host keys…'));
  assert.ok(enChecking.includes('Standard audit · 2 hosts'));
  assert.ok(enChecking.includes('0:04'));

  const zhTrusting = renderStatus('zh', {
    phase: 'trusting_keys',
    planName: '生产体检',
    hostCount: 1,
    elapsedMs: 1000,
  });
  assert.ok(zhTrusting.includes('正在保存 SSH 主机密钥信任…'));

  // 8.4 执行中且无真实进度：不确定态进度条，不虚构百分比
  const zhIndeterminate = renderStatus('zh', {
    phase: 'running',
    planName: '标准体检',
    hostCount: 4,
    elapsedMs: 12000,
    progress: null,
  });
  assert.ok(zhIndeterminate.includes('正在执行安全体检…'));
  assert.ok(zhIndeterminate.includes('标准体检 · 4 台主机'));
  assert.ok(zhIndeterminate.includes('0:12'));
  assert.ok(zhIndeterminate.includes('等待首台主机返回结果…'));
  assert.ok(zhIndeterminate.includes('security-progress-fill indeterminate'));
  assert.equal(zhIndeterminate.includes('aria-valuenow='), false);
  assert.equal(/\d+%/.test(zhIndeterminate), false, 'must not fabricate percentage before real progress');

  const enIndeterminate = renderStatus('en', {
    phase: 'running',
    planName: 'Standard audit',
    hostCount: 4,
    elapsedMs: 65000,
    progress: { total_hosts: 4, scanned_hosts: 0, current_host: '' },
  });
  assert.ok(enIndeterminate.includes('Running security audit…'));
  assert.ok(enIndeterminate.includes('1:05'));
  assert.ok(enIndeterminate.includes('Waiting for the first host result…'));
  assert.equal(/\d+%/.test(enIndeterminate), false);

  // 8.5 执行中且有真实进度：复用真实 scanned/total 和 current_host
  const zhDeterminate = renderStatus('zh', {
    phase: 'running',
    planName: '标准体检',
    hostCount: 4,
    elapsedMs: 18000,
    progress: { total_hosts: 4, scanned_hosts: 2, current_host: 'app-02' },
  });
  assert.ok(zhDeterminate.includes('已完成 2 / 4 台（最近：app-02）'));
  assert.ok(zhDeterminate.includes('50%'));
  assert.match(zhDeterminate, /aria-valuenow="2"/);
  assert.match(zhDeterminate, /aria-valuemax="4"/);
  assert.equal(zhDeterminate.includes('indeterminate'), false);

  const enDeterminate = renderStatus('en', {
    phase: 'running',
    planName: 'Standard audit',
    hostCount: 4,
    elapsedMs: 18000,
    progress: { total_hosts: 4, scanned_hosts: 2, current_host: 'app-02' },
  });
  assert.ok(enDeterminate.includes('Scanned 2 / 4 hosts (latest: app-02)'));
  assert.ok(enDeterminate.includes('50%'));

  // 8.6 错误恢复态
  const zhError = renderStatus('zh', {
    phase: null,
    error: 'SSH connection timed out',
    onDismissError: () => {},
  });
  assert.match(zhError, /role="alert"/);
  assert.ok(zhError.includes('安全体检未能完成'));
  assert.ok(zhError.includes('SSH connection timed out'));
  assert.ok(zhError.includes('关闭'));

  const enError = renderStatus('en', {
    phase: null,
    error: 'SSH connection timed out',
    onDismissError: () => {},
  });
  assert.ok(enError.includes('Audit could not complete'));
  assert.ok(enError.includes('Dismiss'));

  // 8.7 页面接线与样式断言：避免重复进度条、无虚构 12%、滚动可见与减少动态效果
  const pageSrc = readFileSync(path.join(frontendDir, 'src/pages/SecurityAudit.tsx'), 'utf8');
  const cssSrc = readFileSync(path.join(frontendDir, 'src/pages/SecurityAudit.css'), 'utf8');
  assert.match(pageSrc, /<AuditRunStatus/);
  assert.match(pageSrc, /scrollIntoView/);
  assert.match(pageSrc, /prefers-reduced-motion: reduce/);
  assert.equal(pageSrc.includes('security-progress-box'), false, 'legacy duplicate bottom progress box must be removed');
  assert.equal(pageSrc.includes("'12%'"), false, 'must not contain fabricated 12% bar width');
  assert.match(cssSrc, /\.security-progress-fill\.indeterminate/);
  assert.match(cssSrc, /@media \(prefers-reduced-motion: reduce\)/);
  assert.match(cssSrc, /\.audit-workspace\.audit-busy/);
}

console.log('security-audit frontend utils & i18n parity tests passed.');
