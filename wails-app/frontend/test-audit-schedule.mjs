import assert from 'node:assert/strict';
import fs from 'node:fs';
import {
  formatSecurityAuditTargetRef,
  isLegacyAuditPlaybookTarget,
  parseSecurityAuditTargetRef,
  securityAuditInlineMessage,
  validateSecurityAuditTarget,
} from './src/services/security-audit-utils.ts';
import { api } from './src/services/api.ts';

// 1. 旧版 playbook_id 定时目标检测与拒绝（绝不回退到默认基线）
{
  assert.equal(isLegacyAuditPlaybookTarget(''), false);
  assert.equal(isLegacyAuditPlaybookTarget('{"scope":"all"}'), false);
  assert.equal(isLegacyAuditPlaybookTarget('{"scope":"all","release_id":7}'), false);
  assert.equal(isLegacyAuditPlaybookTarget('{"scope":"all","playbook_id":0}'), false);
  assert.equal(isLegacyAuditPlaybookTarget('{"scope":"all","playbook_id":42}'), true);
  assert.equal(isLegacyAuditPlaybookTarget('{"scope":"groups","group_ids":[1],"playbook_id":9}'), true);
  assert.equal(isLegacyAuditPlaybookTarget('{"scope":"all","playbook_id":2,"release_id":7}'), true);
  assert.equal(isLegacyAuditPlaybookTarget({ scope: 'hosts', host_ids: [1], playbook_id: 3 }), true);
  assert.equal(isLegacyAuditPlaybookTarget({ scope: 'all', playbook_id: 'legacy-1' }), true);
  assert.equal(isLegacyAuditPlaybookTarget({ scope: 'all', release_id: 7 }), false);

  // parseSecurityAuditTargetRef 保留合法目标
  assert.deepEqual(parseSecurityAuditTargetRef(''), { scope: 'all' });
  assert.deepEqual(parseSecurityAuditTargetRef('not-json'), { scope: 'all' });
  assert.deepEqual(parseSecurityAuditTargetRef('{"scope":"all","release_id":7}'), {
    scope: 'all',
    release_id: 7,
  });
  assert.deepEqual(parseSecurityAuditTargetRef('{"scope":"groups","group_ids":[3,1,3],"release_id":9}'), {
    scope: 'groups',
    group_ids: [1, 3],
    release_id: 9,
  });
  assert.deepEqual(parseSecurityAuditTargetRef('{"scope":"hosts","host_ids":[5,2,5]}'), {
    scope: 'hosts',
    host_ids: [2, 5],
  });

  // parseSecurityAuditTargetRef 必须拒绝旧版 playbook_id 目标
  for (const raw of [
    '{"scope":"all","playbook_id":42}',
    '{"scope":"groups","group_ids":[1],"playbook_id":9}',
    '{"scope":"all","playbook_id":2,"release_id":7}',
    '{"scope":"hosts","host_ids":[5],"playbook_id":"abc"}',
  ]) {
    assert.throws(
      () => parseSecurityAuditTargetRef(raw),
      /Legacy playbook_id audit targets are no longer supported/,
      `should reject legacy raw target: ${raw}`,
    );
  }

  // formatSecurityAuditTargetRef 与 validateSecurityAuditTarget 拒绝旧版 playbook_id
  assert.equal(formatSecurityAuditTargetRef({ scope: 'all' }), '{"scope":"all"}');
  assert.equal(formatSecurityAuditTargetRef({ scope: 'all', release_id: 7 }), '{"scope":"all","release_id":7}');
  assert.throws(
    () => formatSecurityAuditTargetRef({ scope: 'all', playbook_id: 42 }),
    /Legacy playbook_id audit targets are no longer supported/,
  );
  assert.equal(
    validateSecurityAuditTarget({ scope: 'all', playbook_id: 42 }),
    'security.errorLegacyPlaybookTarget',
  );
  assert.equal(
    validateSecurityAuditTarget({ scope: 'all', playbook_id: 2, release_id: 7 }),
    'security.errorLegacyPlaybookTarget',
  );
  assert.equal(validateSecurityAuditTarget({ scope: 'all', release_id: 7 }), '');

  const zhMsg = securityAuditInlineMessage('security.errorLegacyPlaybookTarget', false);
  const enMsg = securityAuditInlineMessage('security.errorLegacyPlaybookTarget', true);
  assert.match(zhMsg, /不会自动回退/);
  assert.match(enMsg, /will not fall back/i);
}

// 2. api.security 与 auditPlans 接口签名及参数校验
{
  assert.equal(api.security.createAuditPlaybook, undefined);
  assert.equal(typeof api.security.createRemediationPlaybook, 'function');

  const calls = [];
  const origWindow = globalThis.window;
  globalThis.window = {
    go: {
      main: {
        App: {
          RunSecurityAuditWithOptions: async (...args) => {
            calls.push(['RunSecurityAuditWithOptions', args]);
            return { id: 1 };
          },
          RunSecurityAuditRelease: async (...args) => {
            calls.push(['RunSecurityAuditRelease', args]);
            return { id: 2 };
          },
          RunSecurityAuditByTarget: async (...args) => {
            calls.push(['RunSecurityAuditByTarget', args]);
            return { id: 3 };
          },
          RunAuditPlanTrial: async () => ({ id: 4 }),
        },
      },
    },
  };

  try {
    assert.equal(api.security.auditPlans().PreviewAuditMigration, undefined);

    await api.security.runByTarget('all', [], []);
    await api.security.runByTarget('groups', [1, 2], [], 0);
    await api.security.runByTarget('hosts', [], [5], 7);

    assert.deepEqual(calls, [
      ['RunSecurityAuditWithOptions', ['all', [], []]],
      ['RunSecurityAuditWithOptions', ['groups', [1, 2], []]],
      ['RunSecurityAuditRelease', ['hosts', [], [5], 7]],
    ]);

    await assert.rejects(() => api.security.runByTarget('all', [], [], -1), /Invalid audit release ID/);
    await assert.rejects(() => api.security.runByTarget('all', [], [], 1.5), /Invalid audit release ID/);
    await assert.rejects(() => api.security.runByTarget('all', [], [], Number.NaN), /Invalid audit release ID/);

    // 当后端仅提供旧 RunSecurityAuditByTarget 时，默认基线仍可回退到三参方法
    delete globalThis.window.go.main.App.RunSecurityAuditWithOptions;
    calls.length = 0;
    await api.security.runByTarget('all', [], []);
    assert.deepEqual(calls, [['RunSecurityAuditByTarget', ['all', [], []]]]);
  } finally {
    if (origWindow === undefined) {
      delete globalThis.window;
    } else {
      globalThis.window = origWindow;
    }
  }
}

// 3. 原位安全体检定时对话框与导航层源码契约检查
{
  const modal = fs.readFileSync(
    new URL('./src/components/Schedule/ScheduledTaskModal.tsx', import.meta.url),
    'utf8',
  );
  assert.doesNotMatch(modal, /auditPlaybookId/);
  assert.doesNotMatch(modal, /playbook:/);
  assert.doesNotMatch(modal, /Legacy playbooks|传统巡检剧本/);
  assert.match(modal, /lockTargetType/);
  assert.match(modal, /isLegacyAuditPlaybookTarget/);
  assert.match(modal, /errorLegacyPlaybookTarget/);
  assert.match(modal, /retryReleases/);
  assert.match(modal, /onRetryChannels/);
  assert.match(modal, /formatSecurityAuditTargetRef\(currentAuditTarget\)/);

  const dialog = fs.readFileSync(
    new URL('./src/components/Schedule/AuditScheduleDialog.tsx', import.meta.url),
    'utf8',
  );
  assert.match(dialog, /export function AuditScheduleDialog\(/);
  assert.match(dialog, /const EMPTY_PROJECTS: Project\[] = \[\]/);
  assert.match(dialog, /api\.schedules\.listChannels\(\)/);
  assert.match(dialog, /open=\{true\}/);
  assert.match(dialog, /task=\{null\}/);
  assert.match(dialog, /defaultTargetType="security_audit"/);
  assert.match(dialog, /defaultSecurityTarget=\{target\}/);
  assert.match(dialog, /lockTargetType=\{true\}/);
  assert.match(dialog, /onRetryChannels=/);

  const page = fs.readFileSync(
    new URL('./src/pages/ScheduledTasks.tsx', import.meta.url),
    'utf8',
  );
  assert.doesNotMatch(page, /securityTarget/);
  assert.doesNotMatch(page, /defaultTargetType/);
  assert.match(page, /export interface ScheduleDestination/);

  const app = fs.readFileSync(new URL('./src/App.tsx', import.meta.url), 'utf8');
  assert.doesNotMatch(app, /onOpenSchedule=/);
  assert.match(app, /destination=\{securityDestination\}/);
  assert.match(app, /onOpenProject=\{/);
  assert.match(app, /onOpenTerminal=\{openTerminal\}/);
}

console.log('audit schedule & legacy playbook removal tests passed.');
