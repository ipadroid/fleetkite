import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  AUDIT_ID_PATTERN,
  DEFAULT_SERVICE_STATUS_PASS_WHEN,
  SEVERITIES,
  createServiceStatusTask,
  createSystemHealthTask,
  duplicateAuditTask,
  parseAuditPlanSource,
  removeAuditTask,
  serializeAuditPlanDraft,
  validateAuditPlanDraft,
  validatePassWhenExpression,
  validateWhenExpression,
} from './src/components/SecurityAudit/auditPlanDraft.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

const sampleSource = [
  'plays:',
  '  - name: Web 服务体检',
  '    hosts: all',
  '    gather_facts: false',
  '    tasks:',
  '      - name: 系统资源',
  '        type: audit_check',
  '        args:',
  '          check: system_health',
  '          disk_medium_percent: 80',
  '          disk_high_percent: 90',
  '        audit:',
  '          id: host_health',
  '      - name: Nginx 服务',
  '        type: fleetkite/service-status',
  '        args:',
  '          unit: nginx.service',
  '        audit:',
  '          id: nginx_running',
  '          enabled: false',
  '          pass_when: "result.exists && result.activeState == \'active\'"',
  '          severity: medium',
  '          recommendation: 核对该主机是否应运行 Nginx，并查看服务日志。',
].join('\n');

function clone(value) {
  return JSON.parse(JSON.stringify(value));
}

function issueCodes(issues) {
  return issues.map((issue) => issue.code);
}

function expectParseFailure(source, code, label) {
  const parsed = parseAuditPlanSource(source);
  assert.equal(parsed.ok, false, label + ' should not enter the visual editor');
  assert.equal(parsed.error.code, code, label + ' error code');
}

async function loadEditorBundle() {
  const result = await esbuild.build({
    stdin: {
      contents: [
        "export { I18nProvider } from './src/i18n/index.tsx';",
        "export { AuditPlanEditor } from './src/components/SecurityAudit/AuditPlanEditor.tsx';",
      ].join('\n'),
      resolveDir: frontendDir,
      loader: 'tsx',
    },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server', 'js-yaml'],
    loader: { '.svg': 'dataurl' },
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
  return mod.exports;
}

function renderWithLanguage(I18nProvider, element, language) {
  const store = {
    getItem: (key) => (key === 'fleetkite.language' ? language : null),
    setItem: () => {},
  };
  globalThis.localStorage = store;
  globalThis.window = { localStorage: store };
  return renderToStaticMarkup(React.createElement(I18nProvider, null, element));
}

// 1. 回读：受支持的结构可解析、校验、序列化并原样回读，缺省项不被擅自补写或丢弃。
{
  const parsed = parseAuditPlanSource(sampleSource);
  assert.equal(parsed.ok, true, parsed.ok ? '' : parsed.error.code);
  const draft = parsed.draft;
  assert.deepEqual(validateAuditPlanDraft(draft), []);
  assert.equal(draft.name, 'Web 服务体检');
  assert.equal(draft.tasks.length, 2);
  assert.equal(draft.tasks[0].kind, 'system_health');
  assert.equal(draft.tasks[0].diskMediumPercent, '80');
  assert.equal(draft.tasks[0].diskHighPercent, '90');
  assert.equal(draft.tasks[0].memMediumPercent, '', 'omitted memory thresholds stay omitted');
  assert.equal(draft.tasks[1].kind, 'service_status');
  assert.equal(draft.tasks[1].unit, 'nginx.service');
  assert.equal(draft.tasks[1].passWhen, DEFAULT_SERVICE_STATUS_PASS_WHEN);
  assert.equal(draft.tasks[1].severity, 'medium');
  assert.equal(draft.tasks[1].recommendationPresent, true);

  const serialized = serializeAuditPlanDraft(draft);
  assert.equal(serialized.ok, true, serialized.ok ? '' : issueCodes(serialized.issues).join(','));
  assert.ok(serialized.source.includes('check: system_health'));
  assert.ok(serialized.source.includes('disk_medium_percent: 80'));
  assert.ok(serialized.source.includes('disk_high_percent: 90'));
  assert.ok(!serialized.source.includes('mem_medium_percent'), 'omitted thresholds are not invented');
  assert.ok(serialized.source.includes('unit: nginx.service'));
  assert.ok(serialized.source.includes('severity: medium'));
  assert.ok(serialized.source.includes('enabled: false'));
  assert.ok(!serialized.source.includes('enabled: "false"'));

  const reread = parseAuditPlanSource(serialized.source);
  assert.equal(reread.ok, true, reread.ok ? '' : reread.error.code);
  assert.deepEqual(reread.draft, draft, 'parse -> serialize -> parse must preserve the draft');
  const reserialized = serializeAuditPlanDraft(reread.draft);
  assert.equal(reserialized.ok, true);
  assert.equal(reserialized.source, serialized.source, 'serialization is stable on reread');

  const edited = clone(draft);
  edited.name = '生产 Web 基线';
  edited.tasks[0].name = '系统资源（生产）';
  edited.tasks[0].diskMediumPercent = '85';
  edited.tasks[0].when = "host.name != '' && host.port == 22";
  edited.tasks[0].whenPresent = true;
  edited.tasks[1].when = "host.user == 'ubuntu'";
  edited.tasks[1].whenPresent = true;
  edited.tasks[1].recommendation = '检查 nginx 服务状态与日志。';
  const editedSerialized = serializeAuditPlanDraft(edited);
  assert.equal(editedSerialized.ok, true);
  const editedReread = parseAuditPlanSource(editedSerialized.source);
  assert.equal(editedReread.ok, true);
  assert.deepEqual(editedReread.draft, edited);
  assert.ok(editedSerialized.source.includes("when: host.name != '' && host.port == 22"));
  assert.ok(editedSerialized.source.includes("when: host.user == 'ubuntu'"));

  const defaultHealth = createSystemHealthTask([], '系统资源');
  assert.deepEqual(validateAuditPlanDraft({ name: '', tasks: [defaultHealth] }), []);
  const defaultSerialized = serializeAuditPlanDraft({ name: '', tasks: [defaultHealth] });
  assert.equal(defaultSerialized.ok, true);
  assert.ok(!defaultSerialized.source.includes('name: ""'), 'empty optional play name is omitted');
  const defaultReread = parseAuditPlanSource(defaultSerialized.source);
  assert.equal(defaultReread.ok, true);
  assert.equal(defaultReread.draft.name, '');
}

// 2. false：enabled: false 必须以布尔 false 保留，字符串 false 不得被强转。
{
  const parsed = parseAuditPlanSource(sampleSource);
  assert.equal(parsed.ok, true);
  const draft = parsed.draft;
  const service = draft.tasks[1];
  assert.equal(service.enabled, false);
  assert.equal(service.enabledPresent, true);

  const serialized = serializeAuditPlanDraft(draft);
  assert.equal(serialized.ok, true);
  const reread = parseAuditPlanSource(serialized.source);
  assert.equal(reread.ok, true);
  assert.equal(reread.draft.tasks[1].enabled, false);
  assert.equal(reread.draft.tasks[1].enabledPresent, true);

  const enabledDraft = clone(draft);
  enabledDraft.tasks[1].enabled = true;
  enabledDraft.tasks[1].enabledPresent = true;
  const enabledSerialized = serializeAuditPlanDraft(enabledDraft);
  assert.equal(enabledSerialized.ok, true);
  assert.ok(enabledSerialized.source.includes('enabled: true'));
  const enabledReread = parseAuditPlanSource(enabledSerialized.source);
  assert.equal(enabledReread.ok, true);
  assert.equal(enabledReread.draft.tasks[1].enabled, true);

  const disabledAgain = clone(draft);
  disabledAgain.tasks[1].enabled = false;
  disabledAgain.tasks[1].enabledPresent = false;
  const disabledAgainSerialized = serializeAuditPlanDraft(disabledAgain);
  assert.equal(disabledAgainSerialized.ok, true);
  assert.ok(disabledAgainSerialized.source.includes('enabled: false'));
  const disabledAgainReread = parseAuditPlanSource(disabledAgainSerialized.source);
  assert.equal(disabledAgainReread.ok, true);
  assert.equal(disabledAgainReread.draft.tasks[1].enabled, false);

  const enabledStringSource = sampleSource.replace('enabled: false', 'enabled: "false"');
  expectParseFailure(enabledStringSource, 'task.enabledType', 'string enabled');
  const gatherStringSource = sampleSource.replace('gather_facts: false', 'gather_facts: "false"');
  expectParseFailure(gatherStringSource, 'play.gatherFactsType', 'string gather_facts');
  const gatherTrueSource = sampleSource.replace('gather_facts: false', 'gather_facts: true');
  expectParseFailure(gatherTrueSource, 'play.gatherFactsTrue', 'true gather_facts');
}

// 3. 复制与新增：生成合法且唯一 ID，不修改原任务；支持移除。
{
  const created = createServiceStatusTask();
  assert.equal(created.kind, 'service_status');
  assert.equal(created.auditId, 'nginx_running');
  assert.equal(created.unit, 'nginx.service');
  assert.equal(created.passWhen, DEFAULT_SERVICE_STATUS_PASS_WHEN);
  assert.equal(created.passWhen, "result.exists && result.activeState == 'active'");
  assert.equal(created.severity, 'medium');
  assert.equal(created.enabled, true);
  assert.deepEqual(SEVERITIES, ['high', 'medium', 'low']);
  assert.deepEqual(validateAuditPlanDraft({ name: '', tasks: [created] }), []);

  const secondCreated = createServiceStatusTask(['nginx_running'], 'Nginx 2');
  assert.equal(secondCreated.auditId, 'nginx_running_2');
  const thirdCreated = createServiceStatusTask(['nginx_running', 'nginx_running_2']);
  assert.equal(thirdCreated.auditId, 'nginx_running_3');

  const parsed = parseAuditPlanSource(sampleSource);
  assert.equal(parsed.ok, true);
  const draft = parsed.draft;
  const usedIds = draft.tasks.map((task) => task.auditId);
  const copy = duplicateAuditTask(draft.tasks[0], usedIds);
  assert.notEqual(copy.auditId, draft.tasks[0].auditId);
  assert.equal(copy.auditId, 'host_health_copy');
  assert.ok(AUDIT_ID_PATTERN.test(copy.auditId));
  assert.equal(draft.tasks[0].auditId, 'host_health', 'original task must not be mutated');
  assert.equal(copy.diskMediumPercent, draft.tasks[0].diskMediumPercent);
  assert.equal(copy.enabled, draft.tasks[0].enabled);
  assert.equal(copy.whenPresent, draft.tasks[0].whenPresent);

  const copyAgain = duplicateAuditTask(draft.tasks[0], [...usedIds, copy.auditId]);
  assert.equal(copyAgain.auditId, 'host_health_copy_2');
  const copyOfCopy = duplicateAuditTask(copy, [...usedIds, copy.auditId]);
  assert.equal(copyOfCopy.auditId, 'host_health_copy_copy');
  assert.ok(AUDIT_ID_PATTERN.test(copyOfCopy.auditId));

  const badIdCopy = duplicateAuditTask({ ...draft.tasks[0], auditId: 'bad id' }, []);
  assert.ok(AUDIT_ID_PATTERN.test(badIdCopy.auditId));
  const longIdCopy = duplicateAuditTask({ ...draft.tasks[0], auditId: 'a'.repeat(128) }, ['a'.repeat(128)]);
  assert.ok(AUDIT_ID_PATTERN.test(longIdCopy.auditId));
  assert.ok(longIdCopy.auditId.length <= 128);

  const withCopy = { ...draft, tasks: [...draft.tasks, copy] };
  assert.deepEqual(validateAuditPlanDraft(withCopy), []);
  const withCopySerialized = serializeAuditPlanDraft(withCopy);
  assert.equal(withCopySerialized.ok, true);
  const withCopyReread = parseAuditPlanSource(withCopySerialized.source);
  assert.equal(withCopyReread.ok, true);
  assert.equal(withCopyReread.draft.tasks.length, 3);
  assert.equal(new Set(withCopyReread.draft.tasks.map((task) => task.auditId)).size, 3);

  const removed = removeAuditTask(withCopy, 2);
  assert.equal(removed.tasks.length, 2);
  assert.deepEqual(removed.tasks.map((task) => task.auditId), ['host_health', 'nginx_running']);
  const removedSerialized = serializeAuditPlanDraft(removed);
  assert.equal(removedSerialized.ok, true);
  const removedReread = parseAuditPlanSource(removedSerialized.source);
  assert.equal(removedReread.ok, true);
  assert.equal(removedReread.draft.tasks.length, 2);

  const removedLast = removeAuditTask(removed, 1);
  assert.equal(removedLast.tasks.length, 1);
  assert.equal(serializeAuditPlanDraft(removedLast).ok, true);
  const emptied = removeAuditTask(removedLast, 0);
  assert.deepEqual(issueCodes(validateAuditPlanDraft(emptied)), ['tasks.empty']);
  assert.equal(serializeAuditPlanDraft(emptied).ok, false);
}

// 4. 错误保护：不支持的结构/类型/模板/非法 YAML 拒绝进入图形编辑，非法草稿不静默改写。
{
  const unsupportedArgSource = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: health',
    '        type: audit_check',
    '        args:',
    '          check: system_health',
    '          disk_medium_percent: 80',
    '          extra: true',
    '        audit:',
    '          id: health',
  ].join('\n');
  expectParseFailure(unsupportedArgSource, 'task.unsupportedArg', 'unsupported system arg');

  const nestedArgSource = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: service',
    '        type: fleetkite/service-status',
    '        args:',
    '          unit: nginx.service',
    '          nested:',
    '            value: 1',
    '        audit:',
    '          id: service',
    '          pass_when: result.exists',
    '          severity: medium',
  ].join('\n');
  expectParseFailure(nestedArgSource, 'task.unsupportedArg', 'nested external arg');

  const otherPluginSource = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: custom',
    '        type: acme/custom',
    '        args: {}',
    '        audit:',
    '          id: custom',
    '          pass_when: result.ok',
    '          severity: high',
  ].join('\n');
  expectParseFailure(otherPluginSource, 'task.typeUnsupported', 'other external plugin');

  const builtinPassSource = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: health',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: health, pass_when: result.ok}',
  ].join('\n');
  expectParseFailure(builtinPassSource, 'task.auditBuiltinField', 'builtin forbidden audit field');

  const unknownTaskFieldSource = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: health',
    '        type: audit_check',
    '        loop: [a]',
    '        args: {check: system_health}',
    '        audit: {id: health}',
  ].join('\n');
  expectParseFailure(unknownTaskFieldSource, 'task.unknownField', 'unknown task field');

  const templateSource = [
    'plays:',
    '  - name: "{{ play }}"',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: health',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: health}',
  ].join('\n');
  expectParseFailure(templateSource, 'text.template', 'template play name');

  const anchorSource = [
    'plays:',
    '  - name: &anchor demo',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: health',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: health}',
  ].join('\n');
  expectParseFailure(anchorSource, 'yaml.anchorsOrAliases', 'anchor');

  expectParseFailure('plays: [', 'yaml.syntax', 'invalid YAML syntax');
  expectParseFailure('plays: []\nplays: []\n', 'yaml.duplicateKey', 'duplicate key');
  expectParseFailure('plays: []\n---\nplays: []\n', 'yaml.multipleDocuments', 'multiple documents');
  expectParseFailure('', 'yaml.empty', 'empty source');
  expectParseFailure(sampleSource.replace('disk_medium_percent: 80', 'disk_medium_percent: "80"'), 'task.thresholdType', 'string threshold');
  expectParseFailure(sampleSource.replace('disk_medium_percent: 80', 'disk_medium_percent: 80.5'), 'task.thresholdType', 'decimal threshold');
  expectParseFailure(sampleSource.replace('      - name: 系统资源\n        type: audit_check', '      - name: 系统资源\n        type: audit_check\n        when: true'), 'task.whenType', 'boolean when');
  expectParseFailure(sampleSource.replace('          unit: nginx.service\n', '          unit: nginx.service\n          port: 80\n'), 'task.unsupportedArg', 'extra service arg');
  expectParseFailure(sampleSource.replace('          severity: medium\n', '          severity: critical\n'), 'task.severityUnsupported', 'unsupported severity');

  const parsed = parseAuditPlanSource(sampleSource);
  assert.equal(parsed.ok, true);
  const base = parsed.draft;

  const badThreshold = clone(base);
  badThreshold.tasks[0].diskMediumPercent = 'abc';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(badThreshold)), ['health.percent.integer']);
  assert.equal(serializeAuditPlanDraft(badThreshold).ok, false, 'invalid threshold must not serialize');

  const outOfRange = clone(base);
  outOfRange.tasks[0].diskHighPercent = '101';
  assert.ok(issueCodes(validateAuditPlanDraft(outOfRange)).includes('health.percent.range'));
  assert.equal(serializeAuditPlanDraft(outOfRange).ok, false);

  const badOrder = clone(base);
  badOrder.tasks[0].diskMediumPercent = '95';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(badOrder)), ['health.order.disk']);
  assert.equal(serializeAuditPlanDraft(badOrder).ok, false);

  const badMemOrder = clone(base);
  badMemOrder.tasks[0].memMediumPercent = '90';
  badMemOrder.tasks[0].memHighPercent = '90';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(badMemOrder)), ['health.order.mem']);
  assert.equal(serializeAuditPlanDraft(badMemOrder).ok, false);

  const duplicate = clone(base);
  duplicate.tasks[1].auditId = 'host_health';
  assert.ok(issueCodes(validateAuditPlanDraft(duplicate)).includes('audit.id.duplicate'));
  assert.equal(serializeAuditPlanDraft(duplicate).ok, false, 'duplicate ID must not serialize');

  const badId = clone(base);
  badId.tasks[0].auditId = 'bad id';
  assert.ok(issueCodes(validateAuditPlanDraft(badId)).includes('audit.id.invalid'));
  assert.equal(serializeAuditPlanDraft(badId).ok, false);
  const blankId = clone(base);
  blankId.tasks[0].auditId = '   ';
  assert.ok(issueCodes(validateAuditPlanDraft(blankId)).includes('audit.id.blank'));
  assert.equal(serializeAuditPlanDraft(blankId).ok, false);

  const blankPass = clone(base);
  blankPass.tasks[1].passWhen = '   ';
  assert.ok(issueCodes(validateAuditPlanDraft(blankPass)).includes('pass_when.blank'));
  assert.equal(serializeAuditPlanDraft(blankPass).ok, false, 'blank pass_when must not be dropped');

  const badBinding = clone(base);
  badBinding.tasks[1].passWhen = "host.name == 'x'";
  assert.ok(issueCodes(validateAuditPlanDraft(badBinding)).includes('pass_when.binding'));
  assert.equal(serializeAuditPlanDraft(badBinding).ok, false);

  const badWhenField = clone(base);
  badWhenField.tasks[0].when = 'host.secret == "x"';
  badWhenField.tasks[0].whenPresent = true;
  const whenFieldIssues = validateWhenExpression(badWhenField.tasks[0].when);
  assert.equal(whenFieldIssues[0].code, 'when.hostField');
  assert.ok(issueCodes(validateAuditPlanDraft(badWhenField)).includes('when.hostField'));
  assert.equal(serializeAuditPlanDraft(badWhenField).ok, false);

  assert.equal(validateWhenExpression('admin == true')[0].code, 'when.unknownIdentifier');
  assert.equal(validateWhenExpression('host.name == "{{ x }}"')[0].code, 'when.template');
  assert.equal(validateWhenExpression('host.name ==')[0].code, 'when.invalid');
  assert.equal(validateWhenExpression('host.name')[0].code, 'expression.notBoolean');
  assert.equal(validateWhenExpression('1')[0].code, 'expression.notBoolean');
  assert.deepEqual(validateWhenExpression("host.name == 'web-01' && host.port == 22"), []);
  assert.deepEqual(validateWhenExpression("host.name.startsWith('web') || !host.ip in ['10.0.0.1']"), []);
  assert.deepEqual(validateWhenExpression("host.user != 'root' && host.id > 0"), []);
  assert.deepEqual(validatePassWhenExpression(DEFAULT_SERVICE_STATUS_PASS_WHEN), []);
  assert.deepEqual(validatePassWhenExpression('!result.exists || result.activeState == "active"'), []);
  assert.equal(validatePassWhenExpression('host.name == "x"')[0].code, 'pass_when.binding');
  assert.deepEqual(validatePassWhenExpression('result.exists ? true : false'), []);
  assert.equal(validatePassWhenExpression('42')[0].code, 'expression.notBoolean');
  assert.equal(validatePassWhenExpression('')[0].code, 'pass_when.blank');

  const longWhen = clone(base);
  longWhen.tasks[0].when = 'a'.repeat(4097);
  longWhen.tasks[0].whenPresent = true;
  assert.ok(issueCodes(validateAuditPlanDraft(longWhen)).includes('when.tooLong'));
  assert.equal(serializeAuditPlanDraft(longWhen).ok, false);

  const templateRecommendation = clone(base);
  templateRecommendation.tasks[1].recommendation = 'fix {{ path }}';
  assert.ok(issueCodes(validateAuditPlanDraft(templateRecommendation)).includes('text.template'));
  assert.equal(serializeAuditPlanDraft(templateRecommendation).ok, false);

  const before = JSON.stringify(base);
  serializeAuditPlanDraft(badOrder);
  assert.equal(JSON.stringify(base), before, 'validation/serialization must not mutate the draft');
}

// 5. 双语渲染与 YAML 退路。
{
  const { I18nProvider, AuditPlanEditor } = await loadEditorBundle();
  const zhHtml = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: sampleSource, onChange: () => {} }),
    'zh',
  );
  for (const expected of [
    '图形编辑',
    'YAML',
    '剧本设置',
    '剧本名称',
    '新增系统资源检查',
    '新增服务状态检查',
    '复制',
    '移除',
    '风险级别',
    '中危',
    '执行条件（when）',
    '通过条件（pass_when）',
    '服务单元（unit）',
    'host.name',
    'result.exists',
  ]) {
    assert.ok(zhHtml.includes(expected), 'Chinese render should include ' + expected);
  }
  assert.ok(zhHtml.includes('value="系统资源"'));
  assert.ok(!zhHtml.includes('Visual editor'));

  const enHtml = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: sampleSource, onChange: () => {} }),
    'en',
  );
  for (const expected of [
    'Visual editor',
    'Play settings',
    'Play name',
    'Add system health check',
    'Add service status check',
    'Risk level',
    'Medium',
    'When (execution condition)',
    'Pass condition (pass_when)',
    'Service unit (unit)',
    'host.name',
    'result.exists',
  ]) {
    assert.ok(enHtml.includes(expected), 'English render should include ' + expected);
  }
  assert.ok(!enHtml.includes('新增服务状态检查'));
  assert.ok(!enHtml.includes('剧本设置'));

  const unsupportedSource = [
    '# keep me',
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: custom',
    '        type: acme/custom',
    '        args: {foo: bar}',
    '        audit: {id: custom, pass_when: result.ok, severity: high}',
  ].join('\n');
  const fallbackZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: unsupportedSource, onChange: () => {} }),
    'zh',
  );
  assert.ok(fallbackZh.includes('当前内容无法用图形编辑安全表示'));
  assert.ok(fallbackZh.includes('请使用 YAML 编辑'));
  assert.ok(fallbackZh.includes('# keep me'), 'YAML fallback must preserve the exact source');
  assert.ok(fallbackZh.includes('acme/custom'));
  assert.ok(!fallbackZh.includes('新增服务状态检查'), 'visual editor is not rendered for unsupported content');
  const zhGraphTab = (fallbackZh.match(/<button[^>]*id="[^"]*-tab-graph"[^>]*>/) || [''])[0];
  assert.ok(zhGraphTab.includes('disabled'), 'visual editor tab must be disabled for unsupported content');

  const fallbackEn = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: unsupportedSource, onChange: () => {} }),
    'en',
  );
  assert.ok(fallbackEn.includes('This content cannot be safely represented in the visual editor'));
  assert.ok(fallbackEn.includes('Continue editing in YAML'));
  assert.ok(fallbackEn.includes('acme/custom'));

  const invalidYamlZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: 'plays: [', onChange: () => {} }),
    'zh',
  );
  assert.ok(invalidYamlZh.includes('YAML 语法错误'));
  assert.ok(invalidYamlZh.includes('plays: ['));
  assert.ok(!invalidYamlZh.includes('新增服务状态检查'));

  const templateZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: templateSourceForRender(), onChange: () => {} }),
    'zh',
  );
  assert.ok(templateZh.includes('不允许使用动态模板'));
  assert.ok(templateZh.includes('{{ play }}'), 'template source is preserved in YAML fallback');

  const duplicateDraft = clone(parseAuditPlanSource(sampleSource).draft);
  duplicateDraft.tasks[1].auditId = 'host_health';
  const duplicateSource = serializeAuditPlanDraft(duplicateDraft);
  assert.equal(duplicateSource.ok, false);
  const duplicateYaml = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: one',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: same}',
    '      - name: two',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: same}',
  ].join('\n');
  const duplicateHtml = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: duplicateYaml, onChange: () => {} }),
    'zh',
  );
  assert.ok(duplicateHtml.includes('校验问题（2）'));
  assert.ok(duplicateHtml.includes('检查 ID 重复'));

  const disabledHtml = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: sampleSource, onChange: () => {}, disabled: true }),
    'zh',
  );
  const playNameInput = (disabledHtml.match(/<input[^>]*id="[^"]*-play-name"[^>]*>/) || [''])[0];
  assert.ok(playNameInput.includes('disabled'), 'disabled editor disables form controls');

  const editorSource = readFileSync(
    path.join(frontendDir, 'src/components/SecurityAudit/AuditPlanEditor.tsx'),
    'utf8',
  );
  assert.ok(!editorSource.includes('services/api'), 'editor must not import or call any API');
  const cssSource = readFileSync(
    path.join(frontendDir, 'src/components/SecurityAudit/AuditPlanEditor.css'),
    'utf8',
  );
  assert.ok(cssSource.includes('@media (max-width: 640px)'));
  assert.ok(cssSource.includes(':focus-visible'));
}

function templateSourceForRender() {
  return [
    'plays:',
    '  - name: "{{ play }}"',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: health',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: health}',
  ].join('\n');
}

console.log('audit plan editor tests passed');
