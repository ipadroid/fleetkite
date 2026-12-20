import assert from 'node:assert/strict';
import path from 'node:path';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { previewPluginChange } from './src/services/pluginImpact.ts';
import {
  createRequestTracker,
  entryBlockReason,
  impactTargetMatches,
  loadImpactEntries,
  reviewEntries,
  reviewReport,
} from './src/pages/pluginImpactReview.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

const report = (overrides = {}) => ({
  checked: 2,
  issues: [],
  addedPermissions: [],
  approved: true,
  ...overrides,
});
const projects = [
  { id: 1, name: 'Web', version: '1.0.0', digest: 'a'.repeat(64) },
  { id: 2, name: 'Database', version: '1.0.0', digest: 'b'.repeat(64) },
  { id: 3, name: 'Cache', version: '1.0.0', digest: 'c'.repeat(64) },
];

// 1. error 级问题阻止升级，即使已勾选确认也不能继续。
const errorReport = report({
  issues: [{ location: 'tasks/deploy.yaml:12', severity: 'error', message: 'removed argument "path"' }],
  addedPermissions: ['fs.manage'],
});
const errorReview = reviewReport(errorReport, true);
assert.equal(errorReview.blocked, true);
assert.equal(errorReview.canConfirm, false);
assert.equal(errorReview.errors.length, 1);

// 2. warning / deferred 必须明示并确认后才能继续。
for (const severity of ['warning', 'deferred']) {
  const checkedReport = report({
    issues: [{ location: 'tasks/main.yaml:4', severity, message: 'needs runtime confirmation' }],
  });
  const unacknowledged = reviewReport(checkedReport, false);
  assert.equal(unacknowledged.blocked, false);
  assert.equal(unacknowledged.requiresAcknowledgement, true);
  assert.equal(unacknowledged.canConfirm, false);
  assert.equal(reviewReport(checkedReport, true).canConfirm, true);
}

// 3. 未授权版本允许锁定，但需确认并提示不能运行。
const unapprovedReport = report({ approved: false });
assert.equal(reviewReport(unapprovedReport, false).requiresAcknowledgement, true);
assert.equal(reviewReport(unapprovedReport, false).canConfirm, false);
assert.equal(reviewReport(unapprovedReport, true).canConfirm, true);

// 4. 已授权且无问题的报告可直接确认。
assert.equal(reviewReport(report(), false).requiresAcknowledgement, false);
assert.equal(reviewReport(report(), false).canConfirm, true);

// 5. 批量逐项目汇总：error 只阻止对应项目，预览失败不静默跳过。
const entries = [
  {
    project: projects[0],
    report: report({ issues: [{ location: 'tasks/web.yaml:3', severity: 'error', message: 'bad argument' }] }),
  },
  {
    project: projects[1],
    report: report({
      checked: 4,
      issues: [{ location: 'tasks/db.yaml:9', severity: 'warning', message: 'review later' }],
      addedPermissions: ['pkg.ensure'],
    }),
  },
  { project: projects[2], error: 'digest conflict' },
];
assert.equal(entryBlockReason(entries[0]), 'error-issues');
assert.equal(entryBlockReason(entries[1]), undefined);
assert.equal(entryBlockReason(entries[2]), 'preview-failed');
assert.equal(entryBlockReason({ project: projects[0] }), 'missing-report');
const unackedBatch = reviewEntries(entries, false);
assert.deepEqual(unackedBatch.eligibleIds, [2]);
assert.deepEqual(unackedBatch.blockedIds, [1, 3]);
assert.equal(unackedBatch.requiresAcknowledgement, true);
assert.equal(unackedBatch.canApply, false);
const ackedBatch = reviewEntries(entries, true);
assert.deepEqual(ackedBatch.eligibleIds, [2]);
assert.deepEqual(ackedBatch.blockedIds, [1, 3]);
assert.equal(ackedBatch.canApply, true);
assert.equal(reviewEntries([entries[0], entries[2]], true).canApply, false);
assert.deepEqual(reviewEntries([], false), {
  eligibleIds: [], blockedIds: [], requiresAcknowledgement: false, canApply: false,
});

// 6. 逐项目读取报告，保留精确摘要参数，失败逐项保留；未选中不发调用。
const previewCalls = [];
const loadedEntries = await loadImpactEntries(projects, 'demo', 'd'.repeat(64), async (projectID, id, digest) => {
  previewCalls.push([projectID, id, digest]);
  if (projectID === 3) throw new Error('project lock conflict');
  return report({ checked: projectID });
});
assert.deepEqual(previewCalls, [
  [1, 'demo', 'd'.repeat(64)],
  [2, 'demo', 'd'.repeat(64)],
  [3, 'demo', 'd'.repeat(64)],
]);
assert.equal(loadedEntries.length, 3);
assert.equal(loadedEntries[0].report.checked, 1);
assert.equal(loadedEntries[1].report.checked, 2);
assert.equal(loadedEntries[2].error, 'project lock conflict');
assert.equal(loadedEntries.filter(entry => entry.report).length, 2);
let emptyCalls = 0;
assert.deepEqual(await loadImpactEntries([], 'demo', 'd', async () => { emptyCalls++; return report(); }), []);
assert.equal(emptyCalls, 0);

// 7. 取消与旧异步结果隔离。
const tracker = createRequestTracker();
const first = tracker.begin();
assert.equal(tracker.isCurrent(first), true);
tracker.cancel();
assert.equal(tracker.isCurrent(first), false);
const second = tracker.begin();
assert.equal(tracker.isCurrent(second), true);
assert.equal(tracker.isCurrent(first), false);
const snapshot = { pluginId: 'demo', digest: 'new-digest', projectIds: [1, 2] };
assert.equal(impactTargetMatches(snapshot, { pluginId: 'demo', digest: 'new-digest', projectIds: [2, 1] }), true);
assert.equal(impactTargetMatches(snapshot, { pluginId: 'demo', digest: 'old-digest', projectIds: [1, 2] }), false);
assert.equal(impactTargetMatches(snapshot, { pluginId: 'demo', digest: 'new-digest', projectIds: [1] }), false);
assert.equal(impactTargetMatches(snapshot, { pluginId: 'other', digest: 'new-digest', projectIds: [1, 2] }), false);

// 8. 桥接调用参数与缺失桥接错误。
const bridgeCalls = [];
const previousWindow = globalThis.window;
globalThis.window = {
  go: {
    main: {
      App: {
        PreviewPluginChange: async (projectID, id, digest) => {
          bridgeCalls.push([projectID, id, digest]);
          return {
            checked: 3,
            issues: [{ location: 'tasks/a.yaml:2', severity: 'warning', message: 'changed' }],
            addedPermissions: ['net.probe'],
            approved: false,
          };
        },
      },
    },
  },
};
assert.deepEqual(await previewPluginChange(7, 'demo', 'f'.repeat(64)), {
  checked: 3,
  issues: [{ location: 'tasks/a.yaml:2', severity: 'warning', message: 'changed' }],
  addedPermissions: ['net.probe'],
  approved: false,
});
assert.deepEqual(bridgeCalls, [[7, 'demo', 'f'.repeat(64)]]);
globalThis.window = {
  go: { main: { App: { PreviewPluginChange: async () => ({ checked: 0, issues: null, addedPermissions: null, approved: true }) } } },
};
await assert.rejects(() => previewPluginChange(1, 'x', 'y'), /Invalid plugin impact report/);
let active = true;
let dispatched = 0;
await loadImpactEntries(Array.from({length: 10}, (_, id) => ({id})), 'demo', 'd', async () => {
  dispatched++;
  await Promise.resolve();
  active = false;
  return report();
}, () => active);
assert.equal(dispatched, 4);
globalThis.window = { go: { main: { App: {} } } };
await assert.rejects(() => previewPluginChange(1, 'x', 'y'), /desktop backend/);
delete globalThis.window;
if (previousWindow) globalThis.window = previousWindow;

// 9. 弹窗渲染：拦截、警告确认、未授权锁定提示、取消及双语。
async function loadUiBundle() {
  const result = await esbuild.build({
    stdin: {
      contents: `
        export { PluginImpactDialog } from './src/pages/PluginImpactDialog.tsx';
        export { PluginUpgradeDialog } from './src/pages/PluginUpgradeDialog.tsx';
      `,
      resolveDir: frontendDir,
      loader: 'tsx',
    },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server', 'js-yaml'],
    loader: { '.svg': 'dataurl' },
  });
  const mod = { exports: {} };
  const fn = new Function('exports', 'require', 'module', result.outputFiles[0].text);
  fn(mod.exports, require, mod);
  return mod.exports;
}
const { PluginImpactDialog, PluginUpgradeDialog } = await loadUiBundle();
function findButton(html, label) {
  const buttons = [...html.matchAll(/<button[^>]*>.*?<\/button>/g)].map(match => match[0]);
  const found = buttons.find(button => button.includes('>' + label + '<'));
  assert.ok(found, `button "${label}" was not rendered`);
  return found;
}
const dialogProps = (overrides = {}) => ({
  zh: true,
  mode: 'switch',
  name: 'demo',
  version: '2.0.0',
  digest: 'e'.repeat(64),
  projects: [projects[0]],
  entries: [],
  loading: false,
  busy: false,
  acknowledged: false,
  onAcknowledge: () => {},
  onConfirm: () => {},
  onClose: () => {},
  ...overrides,
});

const errorHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  entries: [{ project: projects[0], report: errorReport }],
  acknowledged: true,
})));
assert.match(errorHtml, /Web/);
assert.match(errorHtml, /受影响任务：2/);
assert.match(errorHtml, /已授权/);
assert.match(errorHtml, /权限增量/);
assert.match(errorHtml, /fs\.manage/);
assert.match(errorHtml, /tasks\/deploy\.yaml:12/);
assert.match(errorHtml, /removed argument/);
assert.match(errorHtml, /已阻止此项目升级/);
assert.match(findButton(errorHtml, '切换版本'), /disabled/);
assert.doesNotMatch(errorHtml, /type="checkbox"/, 'blocked error report must not offer acknowledgement');
assert.match(findButton(errorHtml, '取消'), /^<button(?![^>]*disabled)/);

const warningReport = report({
  issues: [{ location: 'tasks/main.yaml:4', severity: 'warning', message: 'needs runtime confirmation' }],
});
const warningHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  entries: [{ project: projects[0], report: warningReport }],
})));
assert.match(warningHtml, /警告/);
assert.match(warningHtml, /tasks\/main\.yaml:4/);
assert.match(warningHtml, /type="checkbox"/);
assert.match(findButton(warningHtml, '切换版本'), /disabled/);
const warningAckHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  entries: [{ project: projects[0], report: warningReport }],
  acknowledged: true,
})));
assert.doesNotMatch(findButton(warningAckHtml, '切换版本'), /disabled/);

const unapprovedHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  entries: [{ project: projects[0], report: report({ approved: false }) }],
})));
assert.match(unapprovedHtml, /未授权/);
assert.match(unapprovedHtml, /可以先锁定版本，但授权前项目无法运行/);
assert.match(findButton(unapprovedHtml, '切换版本'), /disabled/);
const unapprovedAckHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  entries: [{ project: projects[0], report: report({ approved: false }) }],
  acknowledged: true,
})));
assert.doesNotMatch(findButton(unapprovedAckHtml, '切换版本'), /disabled/);

const loadingHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  mode: 'upgrade', projects, loading: true, entries: [],
})));
assert.match(loadingHtml, /正在读取变更影响报告/);
assert.doesNotMatch(findButton(loadingHtml, '取消'), /disabled/, 'cancel must stay available while reading reports');
assert.match(findButton(loadingHtml, '升级所选项目'), /disabled/);

const batchHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  mode: 'upgrade', projects, entries,
})));
assert.match(batchHtml, /Database/);
assert.match(batchHtml, /Cache/);
assert.match(batchHtml, /digest conflict/);
assert.match(batchHtml, /tasks\/web\.yaml:3/);
assert.match(batchHtml, /bad argument/);
assert.match(batchHtml, /pkg\.ensure/);
assert.match(findButton(batchHtml, '升级所选项目（1）'), /disabled/);
const batchAckHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  mode: 'upgrade', projects, entries, acknowledged: true,
})));
assert.doesNotMatch(findButton(batchAckHtml, '升级所选项目（1）'), /disabled/);

const englishHtml = renderToStaticMarkup(React.createElement(PluginImpactDialog, dialogProps({
  zh: false,
  entries: [{ project: projects[0], report: report({ checked: 5, addedPermissions: ['fs.read'], approved: false }) }],
  acknowledged: true,
})));
assert.match(englishHtml, /Switch version/);
assert.match(englishHtml, /Affected tasks: 5/);
assert.match(englishHtml, /Added permissions/);
assert.match(englishHtml, /fs\.read/);
assert.match(englishHtml, /Approval needed/);
assert.match(englishHtml, /cannot run it until it is approved/);
assert.match(findButton(englishHtml, 'Cancel'), /^<button/);

const upgradeProps = {
  zh: true, name: 'demo', version: '2.0.0', digest: 'e'.repeat(64), projects: [projects[0]],
  approved: false, selected: [], busy: false, error: '',
  onSelect: () => {}, onApprove: () => {}, onApply: () => {}, onClose: () => {},
};
const unapprovedUpgradeHtml = renderToStaticMarkup(React.createElement(PluginUpgradeDialog, upgradeProps));
assert.match(unapprovedUpgradeHtml, /请先审查并批准/);
assert.doesNotMatch(unapprovedUpgradeHtml, /升级所选项目/);
assert.doesNotMatch(findButton(unapprovedUpgradeHtml, '审查并授权新版'), /disabled/);
const selectedUpgradeHtml = renderToStaticMarkup(React.createElement(PluginUpgradeDialog, {
  ...upgradeProps, approved: true, selected: [1],
}));
assert.doesNotMatch(findButton(selectedUpgradeHtml, '升级所选项目（1）'), /disabled/);

// 10. 源码约束：首次绑定/解除保留，切换与升级前读取报告，取消不写入。
const managerSource = readFileSync(path.join(frontendDir, 'src/pages/PluginManager.tsx'), 'utf8');
assert.equal(/window\.(confirm|alert|prompt)/.test(managerSource), false);
assert.match(managerSource, /previewPluginChange/);
assert.match(managerSource, /api\.plugins\.changeProject\(target\.id, id, '', digest\)/, 'first link must stay direct');
assert.match(managerSource, /api\.plugins\.changeProject\(project\.id, id, digest, ''\)/, 'unlink must be preserved');
assert.match(managerSource, /api\.plugins\.changeProject\(project\.id, snapshot\.pluginId, project\.digest, snapshot\.digest\)/);
assert.match(managerSource, /api\.plugins\.upgradeProject\(entry\.project\.id, snapshot\.pluginId, entry\.project\.digest, snapshot\.digest\)/);
const clearBlock = managerSource.slice(managerSource.indexOf('function clearImpact()'), managerSource.indexOf('function closeImpact()'));
const closeBlock = managerSource.slice(managerSource.indexOf('function closeImpact()'), managerSource.indexOf('function blockedEntryMessage'));
assert.match(clearBlock, /impactRequests\.cancel\(\)/);
assert.equal(clearBlock.includes('changeProject'), false, 'cancel must not write project changes');
assert.match(closeBlock, /clearImpact\(\)/);
assert.equal(closeBlock.includes('changeProject'), false, 'cancel must not write project changes');

console.log('Plugin impact preview blocking, confirmation, cancellation, and rendering tests passed.');
