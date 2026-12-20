import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

async function loadHelpers() {
  const result = await esbuild.build({
    entryPoints: [path.join(frontendDir, 'src/components/SecurityAudit/auditPlanReleases.ts')],
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['js-yaml'],
  });
  const mod = { exports: {} };
  new Function('exports', 'require', 'module', result.outputFiles[0].text)(mod.exports, require, mod);
  return mod.exports;
}

const {
  resolveAuditPlanDialogInitMode,
  extractAuditPlanPlayName,
  makeUniqueAuditPlanName,
  rewriteAuditPlanPlayName,
  formatAuditPlanError,
  saveAndPublishAuditPlan,
} = await loadHelpers();

const SAMPLE_PLUGIN_YAML = [
  'plays:',
  '  - name: 标准体检',
  '    hosts: all',
  '    gather_facts: false',
  '    tasks:',
  '      - name: Check nginx',
  '        type: fleetkite/service-status',
  '        args:',
  '          unit: nginx.service',
  '        audit:',
  '          id: svc-nginx',
  "          pass_when: result.state == 'active'",
  '          severity: medium',
].join('\n');

// 1. 初始化模式解析：planId > releaseId > template（默认 standard）
{
  assert.deepEqual(resolveAuditPlanDialogInitMode({}), { mode: 'template', template: 'standard' });
  assert.deepEqual(resolveAuditPlanDialogInitMode({ template: 'quick' }), { mode: 'template', template: 'quick' });
  assert.deepEqual(resolveAuditPlanDialogInitMode({ template: 'production' }), { mode: 'template', template: 'production' });
  assert.deepEqual(resolveAuditPlanDialogInitMode({ releaseId: 9, template: 'quick' }), { mode: 'release', id: 9 });
  assert.deepEqual(resolveAuditPlanDialogInitMode({ planId: 4, releaseId: 9, template: 'quick' }), { mode: 'plan', id: 4 });
  assert.deepEqual(resolveAuditPlanDialogInitMode({ planId: 0, releaseId: 0 }), { mode: 'template', template: 'standard' });
}

// 2. 副本命名与 YAML 剧本名重写（避免同名冲突，保留布尔字段）
{
  assert.equal(extractAuditPlanPlayName(SAMPLE_PLUGIN_YAML), '标准体检');
  assert.equal(extractAuditPlanPlayName('not: [valid'), '');
  assert.equal(extractAuditPlanPlayName('plays: []'), '');

  assert.equal(makeUniqueAuditPlanName('标准体检', [], false), '标准体检 · 副本');
  assert.equal(makeUniqueAuditPlanName('标准体检', ['标准体检 · 副本'], false), '标准体检 · 副本 2');
  assert.equal(
    makeUniqueAuditPlanName('标准体检', ['标准体检 · 副本', '标准体检 · 副本 2'], false),
    '标准体检 · 副本 3',
  );
  assert.equal(makeUniqueAuditPlanName('Standard Audit', [], true), 'Standard Audit · Copy');
  assert.equal(makeUniqueAuditPlanName('Web', ['Web · v7'], false, 'v7'), 'Web · v7 2');
  assert.equal(makeUniqueAuditPlanName('', [], false), '体检方案 · 副本');

  const rewritten = rewriteAuditPlanPlayName(SAMPLE_PLUGIN_YAML, '标准体检 · 副本');
  assert.equal(extractAuditPlanPlayName(rewritten), '标准体检 · 副本');
  assert.match(rewritten, /gather_facts:\s*false/);
  assert.match(rewritten, /type:\s*fleetkite\/service-status/);
  // 无效 YAML 原样返回，不破坏编辑内容
  const broken = 'plays: [unclosed';
  assert.equal(rewriteAuditPlanPlayName(broken, '新名称'), broken);
}

// 3. 错误消息双语映射（冲突保护与重名约束）
{
  assert.match(formatAuditPlanError('PROJECT_EDIT_CONFLICT: stale', false), /已保存的方案有变化/);
  assert.match(formatAuditPlanError('PROJECT_EDIT_CONFLICT: stale', true), /saved plan changed/);
  assert.match(formatAuditPlanError('UNIQUE constraint failed: projects.name', false), /名称不能重复/);
  assert.match(formatAuditPlanError('UNIQUE constraint failed: projects.name', true), /already in use/);
  assert.equal(formatAuditPlanError(new Error('network down'), false), 'Error: network down');
}

// 4. 保存并使用流程：先保存草稿再发布；发布失败保留已保存草稿可重试
{
  const digest = 'a'.repeat(64);
  const calls = [];
  const savedDoc = { id: 12, name: '标准体检 · 副本', source: SAMPLE_PLUGIN_YAML, pins: { 'fleetkite/service-status': digest } };
  const release = { id: 31, plan_id: 12, name: '标准体检 · 副本', digest: 'b'.repeat(64) };

  // 4a. 新建草稿：保存时携带显式锁，成功后依次回调 onSaved 与 onPublished
  let savedHook = null;
  let publishedHook = null;
  const okNew = await saveAndPublishAuditPlan({
    bridge: {
      SaveAuditPlan: async (base, src, choices) => {
        calls.push(['save', base.id, choices]);
        assert.equal(src, SAMPLE_PLUGIN_YAML);
        return savedDoc;
      },
      PublishAuditPlan: async (doc) => {
        calls.push(['publish', doc.id]);
        return release;
      },
    },
    base: { id: 0, name: '', source: '', pins: {} },
    source: SAMPLE_PLUGIN_YAML,
    workingPins: { 'fleetkite/service-status': digest },
    choices: {},
    dirty: true,
    onSaved: d => { savedHook = d; },
    onPublished: r => { publishedHook = r; },
  });
  assert.equal(okNew.ok, true);
  assert.deepEqual(savedHook, savedDoc);
  assert.deepEqual(publishedHook, release);
  assert.deepEqual(calls, [
    ['save', 0, { 'fleetkite/service-status': digest }],
    ['publish', 12],
  ]);

  // 4b. 保存失败：中止发布且不触发回调
  let failedSaveCalledOnSaved = false;
  let failedSaveCalledPublish = false;
  const failSave = await saveAndPublishAuditPlan({
    bridge: {
      SaveAuditPlan: async () => { throw new Error('PROJECT_EDIT_CONFLICT'); },
      PublishAuditPlan: async () => { failedSaveCalledPublish = true; return release; },
    },
    base: savedDoc,
    source: SAMPLE_PLUGIN_YAML,
    workingPins: {},
    choices: {},
    dirty: true,
    onSaved: () => { failedSaveCalledOnSaved = true; },
  });
  assert.equal(failSave.ok, false);
  assert.equal(failSave.stage, 'save');
  assert.equal(failedSaveCalledOnSaved, false);
  assert.equal(failedSaveCalledPublish, false);

  // 4c. 保存成功但发布失败：必须先回调 onSaved 保留草稿，再允许无脏状态直接重试发布
  let keptDraft = null;
  let publishedAfterFail = false;
  const failPublish = await saveAndPublishAuditPlan({
    bridge: {
      SaveAuditPlan: async () => savedDoc,
      PublishAuditPlan: async () => { throw new Error('publish offline'); },
    },
    base: { id: 0, name: '', source: '', pins: {} },
    source: SAMPLE_PLUGIN_YAML,
    workingPins: { 'fleetkite/service-status': digest },
    choices: {},
    dirty: true,
    onSaved: d => { keptDraft = d; },
    onPublished: () => { publishedAfterFail = true; },
  });
  assert.equal(failPublish.ok, false);
  assert.equal(failPublish.stage, 'publish');
  assert.deepEqual(keptDraft, savedDoc);
  assert.deepEqual(failPublish.saved, savedDoc);
  assert.equal(publishedAfterFail, false);

  // 使用已保留的草稿（dirty=false）直接重试：跳过 SaveAuditPlan，直接调用 PublishAuditPlan
  const retryCalls = [];
  const retryOk = await saveAndPublishAuditPlan({
    bridge: {
      SaveAuditPlan: async () => { retryCalls.push('save'); return savedDoc; },
      PublishAuditPlan: async doc => { retryCalls.push(['publish', doc.id]); return release; },
    },
    base: keptDraft,
    source: keptDraft.source,
    workingPins: keptDraft.pins,
    choices: {},
    dirty: false,
  });
  assert.equal(retryOk.ok, true);
  assert.deepEqual(retryCalls, [['publish', 12]]);
}

// 5. AuditPlanDialog.tsx 与样式契约检查
{
  const dialogSrc = readFileSync(path.join(frontendDir, 'src/components/SecurityAudit/AuditPlanDialog.tsx'), 'utf8');
  const cssSrc = readFileSync(path.join(frontendDir, 'src/components/SecurityAudit/AuditPlanDialog.css'), 'utf8');

  // Props 完整
  for (const prop of ['hosts: Host[]', 'planId?: number', 'template?: AuditPlanTemplateKind', 'releaseId?: number', 'onClose: () => void', 'onReport: (report: SecurityAuditReport) => void', 'onReleasesChanged?: () => void', 'onUse?: (release: AuditPlanRelease) => void']) {
    assert.ok(dialogSrc.includes(prop), `AuditPlanDialog props missing: ${prop}`);
  }

  // 彻底移除迁移、旧巡检、弹框内模板/草稿切换与原生弹窗
  for (const forbidden of [
    'PreviewAuditMigration',
    'api.projects.list',
    'legacyProject',
    'migrationPreview',
    'migrationConfirm',
    'NewAuditPlanTemplate',
    'New quick plan',
    '新建快速方案',
    'window.confirm',
    'window.alert',
    'window.prompt',
  ]) {
    assert.equal(dialogSrc.includes(forbidden), false, `AuditPlanDialog must not contain: ${forbidden}`);
  }

  // 保留核心能力
  for (const required of [
    '<AuditPlanEditor',
    '<AuditPlanDependencies',
    'RunAuditPlanTrial',
    'DeleteAuditPlan',
    'GetAuditPlanRelease',
    'ListAuditPlanReleases',
    'saveAndPublishAuditPlan',
    'onReleasesChanged?.()',
    'onUse?.(result.release)',
    '保存并使用',
    'Save and use',
    '仅保存草稿',
    'Save draft only',
    '放弃未保存的修改并关闭',
    'Discard unsaved changes and close',
    '<details className="audit-workbench-details">',
    '版本历史',
    'Version history',
  ]) {
    assert.ok(dialogSrc.includes(required), `AuditPlanDialog missing required feature: ${required}`);
  }

  // CSS 不残留迁移样式，且使用主题变量
  assert.equal(cssSrc.includes('migration'), false, 'AuditPlanDialog.css must not keep migration styles');
  assert.match(cssSrc, /var\(--bg-surface/);
  assert.match(cssSrc, /var\(--border-default/);
  assert.match(cssSrc, /var\(--text-primary/);
}

console.log('audit plan dialog tests passed.');
