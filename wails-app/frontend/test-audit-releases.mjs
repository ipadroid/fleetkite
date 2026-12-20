import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { api } from './src/services/api.ts';
import {
  findAuditPlanRelease,
  formatSecurityAuditTargetRef,
  parseSecurityAuditTargetRef,
  securityAuditInlineMessage,
  validateAuditPlanReleaseSelection,
  validateSecurityAuditTarget,
} from './src/services/security-audit-utils.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

// 1. Target references transmit release_id and keep playbook_id mutually exclusive.
{
  assert.equal(
    formatSecurityAuditTargetRef({ scope: 'all', release_id: 7 }),
    '{"scope":"all","release_id":7}',
  );
  assert.equal(
    formatSecurityAuditTargetRef({ scope: 'hosts', host_ids: [5, 2], release_id: 7 }),
    '{"scope":"hosts","host_ids":[2,5],"release_id":7}',
  );
  assert.deepEqual(
    parseSecurityAuditTargetRef('{"scope":"groups","group_ids":[3,1],"release_id":7}'),
    { scope: 'groups', group_ids: [1, 3], release_id: 7 },
  );
  assert.equal(validateSecurityAuditTarget({ scope: 'all', release_id: 7 }), '');
  assert.equal(
    validateSecurityAuditTarget({ scope: 'all', playbook_id: 2, release_id: 7 }),
    'security.errorTargetModeConflict',
  );
  assert.throws(
    () => formatSecurityAuditTargetRef({ scope: 'all', playbook_id: 2, release_id: 7 }),
    /mutually exclusive/,
  );
  // Parsing keeps both conflicting fields so validation blocks submission instead of falling back.
  assert.deepEqual(
    parseSecurityAuditTargetRef('{"scope":"all","playbook_id":2,"release_id":7}'),
    { scope: 'all', playbook_id: 2, release_id: 7 },
  );
  // Existing legacy playbook serialization stays unchanged.
  assert.equal(
    formatSecurityAuditTargetRef({ scope: 'all', playbook_id: 42 }),
    '{"scope":"all","playbook_id":42}',
  );
  assert.deepEqual(
    parseSecurityAuditTargetRef('{"scope":"hosts","host_ids":[9],"playbook_id":4}'),
    { scope: 'hosts', host_ids: [9], playbook_id: 4 },
  );
}

// 2. Missing, loading, error and available release states never resolve to builtin fallback.
{
  const releases = [{ id: 5, plan_id: 2, name: 'Web baseline', digest: 'a'.repeat(64) }];
  assert.equal(findAuditPlanRelease(releases, 5), releases[0]);
  assert.equal(findAuditPlanRelease(releases, 9), undefined);
  assert.equal(findAuditPlanRelease(releases, 0), undefined);
  assert.equal(findAuditPlanRelease(null, 5), undefined);

  assert.equal(validateAuditPlanReleaseSelection(0, releases, 'loaded', true), 'security.errorSelectRelease');
  assert.equal(validateAuditPlanReleaseSelection(0, releases, 'loaded', false), '');
  assert.equal(validateAuditPlanReleaseSelection(5, releases, 'loading', true), 'security.errorReleaseLoading');
  assert.equal(validateAuditPlanReleaseSelection(5, releases, 'error', true), 'security.errorReleaseMissing');
  assert.equal(validateAuditPlanReleaseSelection(9, releases, 'loaded', true), 'security.errorReleaseMissing');
  assert.equal(validateAuditPlanReleaseSelection(5, releases, 'loaded', true), '');

  for (const key of [
    'security.errorSelectRelease',
    'security.errorReleaseLoading',
    'security.errorReleaseMissing',
    'security.errorTargetModeConflict',
  ]) {
    const zh = securityAuditInlineMessage(key, false);
    const en = securityAuditInlineMessage(key, true);
    assert.ok(zh.length > 0 && en.length > 0, key + ' must have inline bilingual copy');
    assert.notEqual(zh, en, key + ' must localize English and Chinese');
  }
}

// 3. Save choices keep release pins for new rollback copies and never change existing locks.
async function loadBundle(contents) {
  const result = await esbuild.build({
    stdin: { contents, resolveDir: frontendDir, loader: 'tsx' },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server', 'js-yaml'],
    jsx: 'transform',
    plugins: [{
      name: 'stub-css',
      setup(build) {
        build.onResolve({ filter: /\.css$/ }, args => ({ path: args.path, namespace: 'stub-css' }));
        build.onLoad({ filter: /.*/, namespace: 'stub-css' }, () => ({ contents: '' }));
      },
    }],
  });
  const mod = { exports: {} };
  new Function('exports', 'require', 'module', result.outputFiles[0].text)(mod.exports, require, mod);
  return mod.exports;
}

const { buildAuditPlanSaveChoices, sanitizeAuditPins, AuditReleasePanel } = await loadBundle(`
  export { buildAuditPlanSaveChoices, sanitizeAuditPins } from './src/components/SecurityAudit/auditPlanReleases.ts';
  export { AuditReleasePanel } from './src/components/SecurityAudit/AuditReleasePanel.tsx';
`);

// auditPlanChoices self-imported via auditPlanReleases bundle; source mirrors the plan dependency parser.
function planSource(pluginIds) {
  return [
    'plays:',
    '  - name: Web audit',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    ...pluginIds.flatMap((id, index) => [
      `      - name: Check ${index}`,
      `        type: ${id}`,
      '        args: {}',
      `        audit: {id: check_${index}, pass_when: "result.ok", severity: medium}`,
    ]),
    '',
  ].join('\n');
}

{
  const source = planSource(['fleetkite/service-status', 'acme/extra']);
  assert.deepEqual(sanitizeAuditPins({ a: 'digest', '': 'bad', b: '  ', c: 3 }), { a: 'digest' });
  assert.deepEqual(sanitizeAuditPins(null), {});
  assert.deepEqual(sanitizeAuditPins(['x']), {});

  // Existing plan: immutable base pins stay server-side; only unlocked explicit choices are sent.
  assert.deepEqual(
    buildAuditPlanSaveChoices(
      source,
      7,
      { 'fleetkite/service-status': 'pinned-a' },
      { 'fleetkite/service-status': 'pinned-a' },
      { 'fleetkite/service-status': 'override-attempt', 'acme/extra': 'chosen-b' },
    ),
    { 'acme/extra': 'chosen-b' },
  );

  // New rollback copy: preserved release pins become exact choices for referenced plugins only.
  assert.deepEqual(
    buildAuditPlanSaveChoices(
      source,
      0,
      {},
      {
        'fleetkite/service-status': 'release-pin-a',
        'unused/plugin': 'release-pin-z',
      },
      { 'acme/extra': 'chosen-b' },
    ),
    {
      'fleetkite/service-status': 'release-pin-a',
      'acme/extra': 'chosen-b',
    },
  );

  // Existing "Make a copy" path stores prior pins in choices for a new draft.
  assert.deepEqual(
    buildAuditPlanSaveChoices(source, 0, {}, {}, { 'fleetkite/service-status': 'copied-pin' }),
    { 'fleetkite/service-status': 'copied-pin' },
  );

  // Working pins take precedence over a stale conflicting choice.
  assert.deepEqual(
    buildAuditPlanSaveChoices(
      source,
      0,
      {},
      { 'fleetkite/service-status': 'release-pin-a' },
      { 'fleetkite/service-status': 'stale-choice' },
    ),
    { 'fleetkite/service-status': 'release-pin-a' },
  );
}

// 4. Release details always show name, version ID, plan ID and full digest in both languages.
{
  const release = {
    id: 12,
    plan_id: 3,
    name: 'Web <baseline>',
    digest: 'f'.repeat(64),
  };
  const zh = renderToStaticMarkup(
    React.createElement(AuditReleasePanel, { en: false, release, hint: '固定版本说明' }),
  );
  assert.ok(zh.includes('Web &lt;baseline&gt;'));
  assert.ok(zh.includes('#12'));
  assert.ok(zh.includes('方案 #3'));
  assert.ok(zh.includes('固定版本 ID'));
  assert.ok(zh.includes('摘要'));
  assert.ok(zh.includes('f'.repeat(64)));
  assert.ok(zh.includes('固定版本说明'));

  const en = renderToStaticMarkup(
    React.createElement(AuditReleasePanel, { en: true, release, hint: 'Fixed version hint' }),
  );
  assert.ok(en.includes('Web &lt;baseline&gt;'));
  assert.ok(en.includes('#12'));
  assert.ok(en.includes('plan #3'));
  assert.ok(en.includes('Fixed version ID'));
  assert.ok(en.includes('Digest'));
  assert.ok(en.includes('f'.repeat(64)));

  const missing = renderToStaticMarkup(
    React.createElement(AuditReleasePanel, {
      en: false,
      missingId: 99,
      errorMessage: securityAuditInlineMessage('security.errorReleaseMissing', false),
    }),
  );
  assert.ok(missing.includes('role="alert"'));
  assert.ok(missing.includes('#99'));
  assert.ok(missing.includes('不会自动回退'));
}

// 5. API bridge forwards exact arguments for releases and migration preview.
{
  const calls = [];
  const fakeApp = {
    ListAuditPlans: async () => { calls.push(['ListAuditPlans']); return []; },
    NewAuditBaseline: async (...args) => { calls.push(['NewAuditBaseline', ...args]); return ''; },
    NewAuditPlanTemplate: async (...args) => { calls.push(['NewAuditPlanTemplate', ...args]); return ''; },
    GetAuditPlan: async (...args) => { calls.push(['GetAuditPlan', ...args]); return {}; },
    SaveAuditPlan: async (...args) => { calls.push(['SaveAuditPlan', ...args]); return {}; },
    DeleteAuditPlan: async (...args) => { calls.push(['DeleteAuditPlan', ...args]); },
    RunAuditPlanTrial: async (...args) => { calls.push(['RunAuditPlanTrial', ...args]); return {}; },
    PublishAuditPlan: async (base) => {
      calls.push(['PublishAuditPlan', base]);
      return { id: 4, plan_id: base.id, name: base.name, digest: 'd'.repeat(64) };
    },
    ListAuditPlanReleases: async () => {
      calls.push(['ListAuditPlanReleases']);
      return [{ id: 4, plan_id: 7, name: 'Web', digest: 'd'.repeat(64) }];
    },
    GetAuditPlanRelease: async (id) => {
      calls.push(['GetAuditPlanRelease', id]);
      return { id: 0, name: 'Web', source: 'plays: []', pins: { 'acme/extra': 'a'.repeat(64) } };
    },
    PreviewAuditMigration: async (projectID, english) => {
      calls.push(['PreviewAuditMigration', projectID, english]);
      return { source: 'plays: []', mapped: 3, pending: 1 };
    },
    RunSecurityAuditRelease: async (...args) => {
      calls.push(['RunSecurityAuditRelease', ...args]);
      return {};
    },
    RunSecurityAuditWithOptions: async (...args) => {
      calls.push(['RunSecurityAuditWithOptions', ...args]);
      return { id: 1 };
    },
    RunSecurityAuditByTarget: async (...args) => {
      calls.push(['RunSecurityAuditByTarget', ...args]);
      return { id: 2 };
    },
  };
  const storage = { getItem: () => 'zh', setItem: () => {} };
  globalThis.localStorage = storage;
  globalThis.window = { localStorage: storage, go: { main: { App: fakeApp } } };

  const bridge = api.security.auditPlans();
  const base = { id: 7, name: 'Web', source: 'plays: []', pins: {} };
  calls.length = 0;
  const release = await bridge.PublishAuditPlan(base);
  assert.deepEqual(release, { id: 4, plan_id: 7, name: 'Web', digest: 'd'.repeat(64) });
  assert.deepEqual(calls, [['PublishAuditPlan', base]]);

  calls.length = 0;
  const releases = await bridge.ListAuditPlanReleases();
  assert.equal(releases.length, 1);
  assert.equal(releases[0].id, 4);
  assert.deepEqual(calls, [['ListAuditPlanReleases']]);

  calls.length = 0;
  const releasedDoc = await bridge.GetAuditPlanRelease(4);
  assert.equal(releasedDoc.pins['acme/extra'], 'a'.repeat(64));
  assert.deepEqual(calls, [['GetAuditPlanRelease', 4]]);

  calls.length = 0;
  const preview = await bridge.PreviewAuditMigration(11, true);
  assert.deepEqual(preview, { source: 'plays: []', mapped: 3, pending: 1 });
  assert.deepEqual(calls, [['PreviewAuditMigration', 11, true]]);

  // Published runs require the dedicated four-argument Wails method.
  calls.length = 0;
  await api.security.runByTarget('hosts', [2], [5, 6], 0, 4);
  assert.deepEqual(calls, [['RunSecurityAuditRelease', 'hosts', [2], [5, 6], 4]]);

  calls.length = 0;
  await api.security.runByTarget('all', [], [], 9);
  assert.deepEqual(calls, [['RunSecurityAuditWithOptions', 'all', [], [], 9]]);

  calls.length = 0;
  await assert.rejects(
    () => api.security.runByTarget('all', [], [], 9, 4),
    /mutually exclusive/,
  );
  assert.equal(calls.length, 0, 'conflicting playbook/release must not invoke backend');

  calls.length = 0;
  delete fakeApp.RunSecurityAuditRelease;
  await assert.rejects(() => api.security.runByTarget('all', [], [], 0, 4), /requires the current desktop backend/);
  assert.equal(calls.length, 0, 'an older options method would ignore the release ID');
  delete fakeApp.RunSecurityAuditWithOptions;
  await api.security.runByTarget('groups', [3], [], 0, 0);
  assert.deepEqual(calls, [['RunSecurityAuditByTarget', 'groups', [3], []]]);
  calls.length = 0;
  await assert.rejects(
    () => api.security.runByTarget('groups', [3], [], 0, 4),
    /requires the current desktop backend/,
  );
  assert.equal(calls.length, 0, 'missing release-capable options must not fall back to legacy target run');
}

// 6. Missing release bridge methods fail clearly instead of returning empty data.
{
  const storage = { getItem: () => 'zh', setItem: () => {} };
  globalThis.localStorage = storage;
  globalThis.window = {
    localStorage: storage,
    go: { main: { App: { RunAuditPlanTrial: async () => ({}) } } },
  };
  const bridge = api.security.auditPlans();
  await assert.rejects(() => bridge.PublishAuditPlan({ id: 1, name: 'x', source: '', pins: {} }), /PublishAuditPlan|Publishing audit plans/);
  await assert.rejects(() => bridge.ListAuditPlanReleases(), /ListAuditPlanReleases|Published audit plans/);
  await assert.rejects(() => bridge.GetAuditPlanRelease(1), /GetAuditPlanRelease|Published audit plans/);
  await assert.rejects(() => bridge.PreviewAuditMigration(1, false), /PreviewAuditMigration|migration preview/);
}

// 7. UI sources enforce explicit confirmation, missing-version blocking and no native dialogs/i18n edits.
{
  const read = rel => readFileSync(path.join(frontendDir, rel), 'utf8');
  const dialog = read('src/components/SecurityAudit/AuditPlanDialog.tsx');
  const page = read('src/pages/SecurityAudit.tsx');
  const modal = read('src/components/Schedule/ScheduledTaskModal.tsx');
  for (const [name, source] of [['AuditPlanDialog', dialog], ['SecurityAudit', page], ['ScheduledTaskModal', modal]]) {
    assert.equal(/window\.(confirm|alert|prompt)/.test(source), false, name + ' must use in-app confirmation');
  }

  assert.match(dialog, /PublishAuditPlan\(base\)/);
  assert.match(dialog, /disabled=\{locked \|\| dirty \|\| invalidEdit\}/);
  assert.match(dialog, /确认发布固定版本/);
  assert.match(dialog, /Confirm publishing a fixed version/);
  assert.match(dialog, /ListAuditPlanReleases\(\)/);
  assert.match(dialog, /GetAuditPlanRelease\(release\.id\)/);
  assert.match(dialog, /buildAuditPlanSaveChoices\(source, base\.id, base\.pins, pins, choices\)/);
  assert.match(dialog, /sanitizeAuditPins\(doc\.pins\)/);
  assert.match(dialog, /api\.projects\.list\(\)/);
  assert.match(dialog, /PreviewAuditMigration\(legacyProjectId, en\)/);
  assert.match(dialog, /已映射/);
  assert.match(dialog, /待处理/);
  assert.match(dialog, /不会运行任何命令/);
  assert.match(dialog, /不会被覆盖/);
  assert.match(dialog, /does not modify or overwrite/);

  assert.match(page, /ListAuditPlanReleases\(\)/);
  assert.match(page, /release_id: effectiveReleaseId/);
  assert.match(page, /auditMode === 'release' \? selectedReleaseId : 0/);
  assert.match(page, /pendingReleaseRun/);
  assert.match(page, /确认运行已发布固定版本/);
  assert.match(page, /Confirm fixed published version run/);
  assert.match(page, /不会自动回退/);
  assert.match(page, /不会使用草稿/);
  assert.match(page, /validateAuditPlanReleaseSelection\(selectedReleaseId, releases, releaseState, true\)/);
  assert.match(page, /disabled=\{scanning \|\| hosts\.length === 0 \|\| Boolean\(releaseValidationKey\)\}/);
  assert.match(page, /onOpenSchedule\(currentTargetRef\)/);

  assert.match(modal, /ListAuditPlanReleases\(\)/);
  assert.match(modal, /setAuditReleaseId\(parsed\.release_id \?\? 0\)/);
  assert.match(modal, /release_id: auditReleaseId/);
  assert.match(modal, /modeConflict = auditPlaybookId > 0 && auditReleaseId > 0/);
  assert.match(modal, /setAuditReleaseId\(0\)/);
  assert.match(modal, /validateAuditPlanReleaseSelection\(auditReleaseId, releases, releasesState, false\)/);
  assert.match(modal, /auditPlaybookId\.slice|playbook:/);
  assert.match(modal, /<AuditReleasePanel/);
  assert.match(modal, /release=\{selectedRelease\}/);
  assert.match(modal, /不会自动回退/);
  assert.match(read('src/components/SecurityAudit/AuditReleasePanel.tsx'), /Fixed version ID/);
  assert.match(read('src/components/SecurityAudit/AuditReleasePanel.tsx'), /固定版本 ID/);
  assert.match(read('src/components/SecurityAudit/AuditReleasePanel.tsx'), /Digest/);
  assert.match(read('src/components/SecurityAudit/AuditReleasePanel.tsx'), /摘要/);
  assert.match(modal, /formatSecurityAuditTargetRef\(currentAuditTarget\)/);
}

console.log('audit releases frontend tests passed.');
