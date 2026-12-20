import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  AUDIT_ID_PATTERN,
  BUILTIN_CHECK_IDS,
  DEFAULT_SERVICE_STATUS_PASS_WHEN,
  EXPOSED_PORTS_COUNT_FIELD,
  MAX_ALLOWED_PORTS,
  PERSISTENCE_CPU_FIELD,
  PRODUCTION_CHECK_IDS,
  SEVERITIES,
  SSH_BRUTEFORCE_FIELDS,
  createBuiltinCheckTask,
  createServiceStatusTask,
  createSystemHealthTask,
  duplicateAuditTask,
  isBuiltinCheckId,
  isProductionCheckId,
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

function singleCheckSource(check, { args = [], audit = [], name = '检查', auditId = 'check_' + check } = {}) {
  if (isProductionCheckId(check) && !audit.some(line => line.startsWith('enabled:'))) audit = [...audit, 'enabled: true'];
  return [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    `      - name: ${name}`,
    '        type: audit_check',
    '        args:',
    ...['          check: ' + check, ...args.map((line) => '          ' + line)],
    '        audit:',
    ...['          id: ' + auditId, ...audit.map((line) => '          ' + line)],
  ].join('\n');
}

let cachedEditorBundle = null;
async function loadEditorBundle() {
  if (cachedEditorBundle) return cachedEditorBundle;
  const result = await esbuild.build({
    stdin: {
      contents: [
        "export { I18nProvider } from './src/i18n/index.tsx';",
        "export { AuditPlanEditor } from './src/components/SecurityAudit/AuditPlanEditor.tsx';",
        "export { BUILTIN_CHECKS, BUILTIN_CHECK_CATEGORIES, builtinCheckMeta } from './src/components/SecurityAudit/builtinAuditChecks.ts';",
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
  cachedEditorBundle = mod.exports;
  return cachedEditorBundle;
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
    '添加检查项',
    '添加所选检查',
    '系统资源检查',
    '身份与访问',
    '网络与防护',
    '文件与系统',
    '补丁与版本',
    '审计与异常',
    '运行健康',
    '应用与业务',
    '服务状态检查',
    'fleetkite/service-status',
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
  assert.ok(!zhHtml.includes('新增系统资源检查'), 'add actions are a categorized selector, not a pile of buttons');
  assert.ok(!zhHtml.includes('新增服务状态检查'), 'add actions are a categorized selector, not a pile of buttons');
  assert.equal((zhHtml.match(/class="audit-plan-add-row"/g) || []).length, 1);
  assert.equal((zhHtml.match(/<optgroup/g) || []).length, 7);
  for (const id of BUILTIN_CHECK_IDS) {
    assert.ok(zhHtml.includes(`value="${id}"`), 'Chinese add selector should offer ' + id);
  }
  assert.ok(zhHtml.includes('value="service_status"'));

  const enHtml = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: sampleSource, onChange: () => {} }),
    'en',
  );
  for (const expected of [
    'Visual editor',
    'Play settings',
    'Play name',
    'Add a check',
    'Add selected check',
    'System health check',
    'Identity and access',
    'Network and protection',
    'Files and system',
    'Patches and versions',
    'Auditing and anomalies',
    'Runtime health',
    'Applications and services',
    'Service status check',
    'fleetkite/service-status',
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
  assert.ok(!enHtml.includes('添加所选检查'));
  assert.ok(!enHtml.includes('剧本设置'));
  assert.ok(!enHtml.includes('Add system health check'));
  assert.ok(!enHtml.includes('Add service status check'));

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
  assert.ok(!fallbackZh.includes('添加所选检查'), 'visual editor is not rendered for unsupported content');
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
  assert.ok(!invalidYamlZh.includes('添加所选检查'));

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

// 6. 内置检查目录：24 项稳定 ID、七类分组与双语元数据。
{
  const { BUILTIN_CHECKS, BUILTIN_CHECK_CATEGORIES, builtinCheckMeta } = await loadEditorBundle();
  const expectedIds = [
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
    'certificate_expiry',
    'container_policy',
    'critical_services',
    'backup_freshness',
    'kernel_policy',
    'startup_drift',
    'log_anomalies',
    'ssh_authorization_drift',
  ];
  assert.deepEqual([...BUILTIN_CHECK_IDS], expectedIds);
  assert.equal(new Set(BUILTIN_CHECK_IDS).size, 24);
  assert.deepEqual([...PRODUCTION_CHECK_IDS], expectedIds.slice(16));
  assert.deepEqual(BUILTIN_CHECKS.map((check) => check.id), expectedIds);
  assert.deepEqual(
    BUILTIN_CHECK_CATEGORIES.map((category) => category.id),
    [
      'identity_access',
      'network_protection',
      'files_system',
      'patch_version',
      'audit_anomaly',
      'runtime_health',
      'app_business',
    ],
  );
  const categoryIds = new Set(BUILTIN_CHECK_CATEGORIES.map((category) => category.id));
  for (const category of BUILTIN_CHECK_CATEGORIES) {
    assert.ok(category.label.zh.length > 0 && category.label.en.length > 0, category.id + ' bilingual label');
  }
  for (const check of BUILTIN_CHECKS) {
    assert.ok(categoryIds.has(check.category), check.id + ' category exists');
    assert.ok(check.label.zh && check.label.en, check.id + ' bilingual label');
    assert.ok(check.description.zh && check.description.en, check.id + ' bilingual description');
    assert.ok(check.defaultName.zh && check.defaultName.en, check.id + ' bilingual default name');
    assert.deepEqual(builtinCheckMeta(check.id), check);
    assert.equal(isBuiltinCheckId(check.id), true);
  }
  assert.equal(isBuiltinCheckId('custom_future_check'), false);
  assert.equal(isBuiltinCheckId('service_status'), false);
}

// 7. 24 项内置检查：禁用时仅有 args.check 合法；启用状态按契约校验，audit.id 独立于 args.check。
{
  const parameterized = new Set([
    'system_health',
    'ssh_bruteforce',
    'exposed_ports',
    'persistence_check',
    ...PRODUCTION_CHECK_IDS,
  ]);
  for (const id of BUILTIN_CHECK_IDS) {
    const isProd = isProductionCheckId(id);
    const source = [
      'plays:',
      '  - name: 标准体检',
      '    hosts: all',
      '    gather_facts: false',
      '    tasks:',
      `      - name: 内置 ${id}`,
      '        type: audit_check',
      '        args:',
      `          check: ${id}`,
      '        audit:',
      `          id: custom_${id}`,
      ...(isProd ? ['          enabled: false'] : []),
    ].join('\n');
    const parsed = parseAuditPlanSource(source);
    assert.equal(parsed.ok, true, id + ' should parse: ' + (parsed.ok ? '' : parsed.error.code));
    const task = parsed.draft.tasks[0];
    assert.equal(task.kind, id);
    assert.equal(task.auditId, `custom_${id}`, id + ' keeps its independent audit id');
    assert.notEqual(task.auditId, id);
    assert.equal(task.enabled, !isProd);
    assert.equal(task.enabledPresent, isProd);
    assert.equal(task.when, '');
    assert.equal(task.whenPresent, false);
    assert.deepEqual(validateAuditPlanDraft(parsed.draft), [], id + ' default args validate');
    const serialized = serializeAuditPlanDraft(parsed.draft);
    assert.equal(serialized.ok, true, id + ' should serialize');
    assert.ok(serialized.source.includes(`check: ${id}`));
    assert.ok(serialized.source.includes(`id: custom_${id}`), id + ' must not rewrite audit id to check id');
    assert.ok(!serialized.source.includes(`id: ${id}`), id + ' audit id is independent');
    if (!parameterized.has(id) || isProd) {
      const argsBlock = serialized.source.slice(serialized.source.indexOf('args:'), serialized.source.indexOf('audit:'));
      assert.deepEqual(
        argsBlock.trim().split('\n').map((line) => line.trim()),
        ['args:', `check: ${id}`],
        id + ' only has args.check',
      );
    }
    const reread = parseAuditPlanSource(serialized.source);
    assert.equal(reread.ok, true);
    assert.deepEqual(reread.draft, parsed.draft, id + ' round-trips');
    const reserialized = serializeAuditPlanDraft(reread.draft);
    assert.equal(reserialized.ok, true);
    assert.equal(reserialized.source, serialized.source, id + ' serialization is stable');
  }
}

// 8. 可选参数：类型与范围校验、显式 0 非法、非法草稿拒绝序列化且不静默改写。
{
  // ssh_bruteforce
  const sshDefault = parseAuditPlanSource(singleCheckSource('ssh_bruteforce', { name: 'SSH 登录' }));
  assert.equal(sshDefault.ok, true);
  assert.equal(sshDefault.draft.tasks[0].sshBruteforceMedium, '');
  assert.equal(sshDefault.draft.tasks[0].sshBruteforceHigh, '');
  const sshDefaultSerialized = serializeAuditPlanDraft(sshDefault.draft);
  assert.equal(sshDefaultSerialized.ok, true);
  assert.ok(!sshDefaultSerialized.source.includes('ssh_bruteforce_medium'));
  assert.ok(!sshDefaultSerialized.source.includes('ssh_bruteforce_high'));
  const sshDefaultReread = parseAuditPlanSource(sshDefaultSerialized.source);
  assert.equal(sshDefaultReread.ok, true);
  assert.deepEqual(sshDefaultReread.draft, sshDefault.draft);

  const sshParsed = parseAuditPlanSource(singleCheckSource('ssh_bruteforce', {
    name: 'SSH 登录',
    args: ['ssh_bruteforce_medium: 25', 'ssh_bruteforce_high: 250'],
  }));
  assert.equal(sshParsed.ok, true);
  assert.equal(sshParsed.draft.tasks[0].kind, 'ssh_bruteforce');
  assert.equal(sshParsed.draft.tasks[0].sshBruteforceMedium, '25');
  assert.equal(sshParsed.draft.tasks[0].sshBruteforceHigh, '250');
  assert.deepEqual(validateAuditPlanDraft(sshParsed.draft), []);
  const sshSerialized = serializeAuditPlanDraft(sshParsed.draft);
  assert.equal(sshSerialized.ok, true);
  assert.ok(sshSerialized.source.includes('ssh_bruteforce_medium: 25'));
  assert.ok(sshSerialized.source.includes('ssh_bruteforce_high: 250'));
  const sshReread = parseAuditPlanSource(sshSerialized.source);
  assert.equal(sshReread.ok, true);
  assert.deepEqual(sshReread.draft, sshParsed.draft);
  assert.equal(serializeAuditPlanDraft(sshReread.draft).source, sshSerialized.source);

  const sshZero = parseAuditPlanSource(singleCheckSource('ssh_bruteforce', {
    args: ['ssh_bruteforce_medium: 0', 'ssh_bruteforce_high: 0'],
  }));
  assert.equal(sshZero.ok, true, 'explicit zero is parsed so validation can reject it');
  assert.equal(sshZero.draft.tasks[0].sshBruteforceMedium, '0');
  assert.equal(sshZero.draft.tasks[0].sshBruteforceHigh, '0');
  const sshZeroCodes = issueCodes(validateAuditPlanDraft(sshZero.draft));
  assert.ok(sshZeroCodes.includes('ssh_bruteforce.range'));
  assert.equal(serializeAuditPlanDraft(sshZero.draft).ok, false, 'explicit zero must not serialize');
  const sshMediumZero = clone(sshParsed.draft);
  sshMediumZero.tasks[0].sshBruteforceMedium = '0';
  assert.ok(issueCodes(validateAuditPlanDraft(sshMediumZero)).includes('ssh_bruteforce.range'));
  assert.equal(serializeAuditPlanDraft(sshMediumZero).ok, false);
  const sshHighZero = clone(sshParsed.draft);
  sshHighZero.tasks[0].sshBruteforceHigh = '0';
  assert.ok(issueCodes(validateAuditPlanDraft(sshHighZero)).includes('ssh_bruteforce.range'));
  assert.equal(serializeAuditPlanDraft(sshHighZero).ok, false);
  const sshBadOrder = clone(sshParsed.draft);
  sshBadOrder.tasks[0].sshBruteforceMedium = '250';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(sshBadOrder)), ['ssh_bruteforce.order']);
  assert.equal(serializeAuditPlanDraft(sshBadOrder).ok, false);
  const sshBadInteger = clone(sshParsed.draft);
  sshBadInteger.tasks[0].sshBruteforceHigh = '250.5';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(sshBadInteger)), ['check.integer']);
  assert.equal(serializeAuditPlanDraft(sshBadInteger).ok, false);
  expectParseFailure(
    singleCheckSource('ssh_bruteforce', { args: ['ssh_bruteforce_medium: "20"'] }),
    'task.thresholdType',
    'ssh string threshold',
  );

  // exposed_ports
  const portsDefault = parseAuditPlanSource(singleCheckSource('exposed_ports', { name: '暴露端口' }));
  assert.equal(portsDefault.ok, true);
  assert.equal(portsDefault.draft.tasks[0].kind, 'exposed_ports');
  assert.equal(portsDefault.draft.tasks[0].allowedPorts, '');
  assert.equal(portsDefault.draft.tasks[0].allowedPortsPresent, false);
  assert.equal(portsDefault.draft.tasks[0].exposedPortsMediumCount, '');
  const portsDefaultSerialized = serializeAuditPlanDraft(portsDefault.draft);
  assert.equal(portsDefaultSerialized.ok, true);
  assert.ok(!portsDefaultSerialized.source.includes('allowed_ports'));
  assert.ok(!portsDefaultSerialized.source.includes('exposed_ports_medium_count'));
  const portsDefaultReread = parseAuditPlanSource(portsDefaultSerialized.source);
  assert.equal(portsDefaultReread.ok, true);
  assert.deepEqual(portsDefaultReread.draft, portsDefault.draft);

  const portsParsed = parseAuditPlanSource(singleCheckSource('exposed_ports', {
    name: '暴露端口',
    args: ['allowed_ports: [443, 22, 80, 22]', 'exposed_ports_medium_count: 12'],
  }));
  assert.equal(portsParsed.ok, true);
  assert.equal(portsParsed.draft.tasks[0].allowedPorts, '443, 22, 80, 22', 'port order and duplicates are preserved');
  assert.equal(portsParsed.draft.tasks[0].allowedPortsPresent, true);
  assert.equal(portsParsed.draft.tasks[0].exposedPortsMediumCount, '12');
  assert.deepEqual(validateAuditPlanDraft(portsParsed.draft), []);
  const portsSerialized = serializeAuditPlanDraft(portsParsed.draft);
  assert.equal(portsSerialized.ok, true);
  assert.ok(portsSerialized.source.includes('allowed_ports:'));
  assert.ok(portsSerialized.source.includes('- 443'));
  assert.ok(portsSerialized.source.includes('- 22'));
  assert.ok(portsSerialized.source.includes('- 80'));
  assert.ok(portsSerialized.source.includes('exposed_ports_medium_count: 12'));
  const portsReread = parseAuditPlanSource(portsSerialized.source);
  assert.equal(portsReread.ok, true);
  assert.deepEqual(portsReread.draft, portsParsed.draft);
  assert.equal(serializeAuditPlanDraft(portsReread.draft).source, portsSerialized.source);

  const emptyPorts = parseAuditPlanSource(singleCheckSource('exposed_ports', { args: ['allowed_ports: []'] }));
  assert.equal(emptyPorts.ok, true);
  assert.equal(emptyPorts.draft.tasks[0].allowedPorts, '');
  assert.equal(emptyPorts.draft.tasks[0].allowedPortsPresent, true);
  assert.deepEqual(validateAuditPlanDraft(emptyPorts.draft), []);
  const emptyPortsSerialized = serializeAuditPlanDraft(emptyPorts.draft);
  assert.equal(emptyPortsSerialized.ok, true);
  assert.ok(emptyPortsSerialized.source.includes('allowed_ports: []'), 'explicit empty list is not dropped');
  const emptyPortsReread = parseAuditPlanSource(emptyPortsSerialized.source);
  assert.equal(emptyPortsReread.ok, true);
  assert.deepEqual(emptyPortsReread.draft, emptyPorts.draft);

  const portsZero = parseAuditPlanSource(singleCheckSource('exposed_ports', {
    args: ['allowed_ports: [0]', 'exposed_ports_medium_count: 0'],
  }));
  assert.equal(portsZero.ok, true);
  assert.equal(portsZero.draft.tasks[0].allowedPorts, '0');
  assert.equal(portsZero.draft.tasks[0].exposedPortsMediumCount, '0');
  const portsZeroCodes = issueCodes(validateAuditPlanDraft(portsZero.draft));
  assert.ok(portsZeroCodes.includes('exposed_ports.ports.range'));
  assert.ok(portsZeroCodes.includes('exposed_ports.count.range'));
  assert.equal(serializeAuditPlanDraft(portsZero.draft).ok, false, 'explicit zero must not serialize');

  const portsBase = clone(portsParsed.draft);
  const setPorts = (value) => {
    const draft = clone(portsBase);
    draft.tasks[0].allowedPorts = value;
    draft.tasks[0].allowedPortsPresent = value.trim() !== '';
    return draft;
  };
  assert.ok(issueCodes(validateAuditPlanDraft(setPorts('0'))).includes('exposed_ports.ports.range'));
  assert.ok(issueCodes(validateAuditPlanDraft(setPorts('65536'))).includes('exposed_ports.ports.range'));
  assert.ok(issueCodes(validateAuditPlanDraft(setPorts('22, nope'))).includes('exposed_ports.ports.integer'));
  assert.ok(issueCodes(validateAuditPlanDraft(setPorts('22, 80.5'))).includes('exposed_ports.ports.integer'));
  assert.ok(issueCodes(validateAuditPlanDraft(setPorts('22, -1'))).includes('exposed_ports.ports.integer'));
  assert.equal(serializeAuditPlanDraft(setPorts('0')).ok, false);
  const tooManyPorts = Array.from({ length: MAX_ALLOWED_PORTS + 1 }, (_, index) => String(index + 1)).join(', ');
  const tooManyIssues = issueCodes(validateAuditPlanDraft(setPorts(tooManyPorts)));
  assert.ok(tooManyIssues.includes('exposed_ports.ports.tooMany'));
  assert.equal(serializeAuditPlanDraft(setPorts(tooManyPorts)).ok, false);
  const maxPorts = Array.from({ length: MAX_ALLOWED_PORTS }, (_, index) => String(index + 1)).join(', ');
  assert.deepEqual(validateAuditPlanDraft(setPorts(maxPorts)), []);
  assert.equal(serializeAuditPlanDraft(setPorts(maxPorts)).ok, true);
  const repeatedPorts = Array.from({ length: MAX_ALLOWED_PORTS + 1 }, () => '80').join(', ');
  assert.deepEqual(validateAuditPlanDraft(setPorts(repeatedPorts)), [], 'limit counts unique ports like the policy');
  assert.equal(serializeAuditPlanDraft(setPorts(repeatedPorts)).ok, true);
  const portsCountZero = clone(portsBase);
  portsCountZero.tasks[0].exposedPortsMediumCount = '0';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(portsCountZero)), ['exposed_ports.count.range']);
  assert.equal(serializeAuditPlanDraft(portsCountZero).ok, false);
  const portsCountBad = clone(portsBase);
  portsCountBad.tasks[0].exposedPortsMediumCount = '8.0';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(portsCountBad)), ['check.integer']);
  assert.equal(serializeAuditPlanDraft(portsCountBad).ok, false);
  expectParseFailure(
    singleCheckSource('exposed_ports', { args: ['allowed_ports: "22,80"'] }),
    'task.portsType',
    'ports string',
  );
  expectParseFailure(
    singleCheckSource('exposed_ports', { args: ['allowed_ports: [22, "80"]'] }),
    'task.portsType',
    'ports mixed array',
  );
  expectParseFailure(
    singleCheckSource('exposed_ports', { args: ['allowed_ports: [22, 80.5]'] }),
    'task.portsType',
    'ports decimal',
  );
  expectParseFailure(
    singleCheckSource('exposed_ports', { args: ['allowed_ports: 80'] }),
    'task.portsType',
    'ports scalar',
  );
  expectParseFailure(
    singleCheckSource('exposed_ports', { args: ['exposed_ports_medium_count: "8"'] }),
    'task.thresholdType',
    'ports count string',
  );

  // persistence_check
  const cpuDefault = parseAuditPlanSource(singleCheckSource('persistence_check'));
  assert.equal(cpuDefault.ok, true);
  assert.equal(cpuDefault.draft.tasks[0].kind, 'persistence_check');
  assert.equal(cpuDefault.draft.tasks[0].highCpuPercent, '');
  const cpuDefaultSerialized = serializeAuditPlanDraft(cpuDefault.draft);
  assert.equal(cpuDefaultSerialized.ok, true);
  assert.ok(!cpuDefaultSerialized.source.includes('high_cpu_percent'));
  const cpuDefaultReread = parseAuditPlanSource(cpuDefaultSerialized.source);
  assert.equal(cpuDefaultReread.ok, true);
  assert.deepEqual(cpuDefaultReread.draft, cpuDefault.draft);

  const cpuParsed = parseAuditPlanSource(singleCheckSource('persistence_check', {
    args: ['high_cpu_percent: 75'],
  }));
  assert.equal(cpuParsed.ok, true);
  assert.equal(cpuParsed.draft.tasks[0].highCpuPercent, '75');
  assert.deepEqual(validateAuditPlanDraft(cpuParsed.draft), []);
  const cpuSerialized = serializeAuditPlanDraft(cpuParsed.draft);
  assert.equal(cpuSerialized.ok, true);
  assert.ok(cpuSerialized.source.includes('high_cpu_percent: 75'));
  const cpuReread = parseAuditPlanSource(cpuSerialized.source);
  assert.equal(cpuReread.ok, true);
  assert.deepEqual(cpuReread.draft, cpuParsed.draft);
  assert.equal(serializeAuditPlanDraft(cpuReread.draft).source, cpuSerialized.source);

  const cpuZero = parseAuditPlanSource(singleCheckSource('persistence_check', {
    args: ['high_cpu_percent: 0'],
  }));
  assert.equal(cpuZero.ok, true);
  assert.equal(cpuZero.draft.tasks[0].highCpuPercent, '0');
  assert.deepEqual(issueCodes(validateAuditPlanDraft(cpuZero.draft)), ['persistence.percent.range']);
  assert.equal(serializeAuditPlanDraft(cpuZero.draft).ok, false, 'explicit zero must not serialize');
  const cpuRange = clone(cpuParsed.draft);
  cpuRange.tasks[0].highCpuPercent = '101';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(cpuRange)), ['persistence.percent.range']);
  assert.equal(serializeAuditPlanDraft(cpuRange).ok, false);
  const cpuInteger = clone(cpuParsed.draft);
  cpuInteger.tasks[0].highCpuPercent = 'abc';
  assert.deepEqual(issueCodes(validateAuditPlanDraft(cpuInteger)), ['check.integer']);
  assert.equal(serializeAuditPlanDraft(cpuInteger).ok, false);
  expectParseFailure(
    singleCheckSource('persistence_check', { args: ['high_cpu_percent: "70"'] }),
    'task.thresholdType',
    'cpu string threshold',
  );

  // system_health explicit zero remains invalid
  const healthZero = parseAuditPlanSource(singleCheckSource('system_health', {
    args: ['disk_medium_percent: 0'],
  }));
  assert.equal(healthZero.ok, true);
  assert.equal(healthZero.draft.tasks[0].diskMediumPercent, '0');
  assert.ok(issueCodes(validateAuditPlanDraft(healthZero.draft)).includes('health.percent.range'));
  assert.equal(serializeAuditPlanDraft(healthZero.draft).ok, false);

  // Unknown args / check IDs / audit fields still fall back to YAML instead of being dropped.
  expectParseFailure(singleCheckSource('ssh_config', { args: ['extra: true'] }), 'task.unsupportedArg', 'simple check extra arg');
  expectParseFailure(singleCheckSource('time_sync', { audit: ['pass_when: result.ok'] }), 'task.auditBuiltinField', 'new check forbidden audit field');
  expectParseFailure(singleCheckSource('reboot_required', { audit: ['severity: high'] }), 'task.auditBuiltinField', 'new check forbidden severity');
  expectParseFailure(singleCheckSource('audit_logging', { audit: ['unknown: 1'] }), 'task.auditUnknownField', 'new check unknown audit field');
  expectParseFailure(singleCheckSource('custom_future_check'), 'task.checkUnsupported', 'unknown check id');
  expectParseFailure(
    singleCheckSource('ssh_config').replace('check: ssh_config', 'check: 123'),
    'task.checkUnsupported',
    'non-string check id',
  );
}

// 9. 新增与复制：24 项都可创建、ID 唯一、复制保留参数、八项生产检查默认禁用。
{
  const created = Object.fromEntries(BUILTIN_CHECK_IDS.map((id) => [id, createBuiltinCheckTask(id)]));
  assert.equal(created.ssh_config.kind, 'ssh_config');
  assert.equal(created.ssh_config.auditId, 'ssh_config');
  assert.equal(created.ssh_config.enabled, true);
  assert.equal(created.system_health.auditId, 'host_health');
  assert.equal(created.system_health.name, '系统资源');
  assert.equal(created.system_health.diskMediumPercent, '80');
  assert.equal(created.ssh_bruteforce.sshBruteforceMedium, '20');
  assert.equal(created.ssh_bruteforce.sshBruteforceHigh, '200');
  assert.equal(created.exposed_ports.allowedPorts, '');
  assert.equal(created.exposed_ports.allowedPortsPresent, false);
  assert.equal(created.exposed_ports.exposedPortsMediumCount, '8');
  assert.equal(created.persistence_check.highCpuPercent, '85');

  for (const id of BUILTIN_CHECK_IDS) {
    const isProd = isProductionCheckId(id);
    const task = createBuiltinCheckTask(id, [], `名称 ${id}`);
    assert.equal(task.kind, id);
    assert.equal(task.name, `名称 ${id}`);
    assert.equal(task.auditId, id === 'system_health' ? 'host_health' : id);
    assert.equal(task.enabled, !isProd);
    assert.equal(task.enabledPresent, isProd);
    assert.equal(task.whenPresent, false);
    const draft = { name: '', tasks: [task] };
    assert.deepEqual(validateAuditPlanDraft(draft), [], id + ' created task validates');
    const serialized = serializeAuditPlanDraft(draft);
    assert.equal(serialized.ok, true, id + ' created task serializes');
    if (isProd) {
      assert.ok(serialized.source.includes('enabled: false'), id + ' created task emits enabled: false');
    }
    const reread = parseAuditPlanSource(serialized.source);
    assert.equal(reread.ok, true);
    assert.deepEqual(reread.draft.tasks[0], task, id + ' created task round-trips');
    const unique = createBuiltinCheckTask(id, [task.auditId]);
    assert.notEqual(unique.auditId, task.auditId);
    assert.equal(AUDIT_ID_PATTERN.test(unique.auditId), true);
    assert.equal(serializeAuditPlanDraft({ name: '', tasks: [unique] }).ok, true);
  }
  const withName = createBuiltinCheckTask('ssh_bruteforce', ['ssh_bruteforce'], 'SSH 登录');
  assert.equal(withName.name, 'SSH 登录');
  assert.equal(withName.auditId, 'ssh_bruteforce_2');

  const parsed = parseAuditPlanSource(singleCheckSource('exposed_ports', {
    name: '端口',
    args: ['allowed_ports: [22, 80]', 'exposed_ports_medium_count: 5'],
  }));
  assert.equal(parsed.ok, true);
  const task = parsed.draft.tasks[0];
  const copy = duplicateAuditTask(task, [task.auditId]);
  assert.equal(copy.kind, 'exposed_ports');
  assert.equal(copy.auditId, 'check_exposed_ports_copy');
  assert.notEqual(copy.auditId, task.auditId);
  assert.equal(copy.allowedPorts, task.allowedPorts);
  assert.equal(copy.allowedPortsPresent, task.allowedPortsPresent);
  assert.equal(copy.exposedPortsMediumCount, task.exposedPortsMediumCount);
  assert.equal(copy.name, task.name);
  assert.equal(task.auditId, 'check_exposed_ports');
  const duplicatedDraft = { name: '', tasks: [task, copy] };
  assert.deepEqual(validateAuditPlanDraft(duplicatedDraft), []);
  const serializedCopy = serializeAuditPlanDraft(duplicatedDraft);
  assert.equal(serializedCopy.ok, true);
  assert.equal((serializedCopy.source.match(/check: exposed_ports/g) || []).length, 2);
  const rereadCopy = parseAuditPlanSource(serializedCopy.source);
  assert.equal(rereadCopy.ok, true);
  assert.deepEqual(rereadCopy.draft, duplicatedDraft);

  const independent = parseAuditPlanSource(singleCheckSource('ssh_config', { auditId: 'web_ssh_custom' }));
  assert.equal(independent.ok, true);
  assert.equal(independent.draft.tasks[0].auditId, 'web_ssh_custom');
  const independentSerialized = serializeAuditPlanDraft(independent.draft);
  assert.equal(independentSerialized.ok, true);
  assert.ok(independentSerialized.source.includes('id: web_ssh_custom'));
}

// 10. 内置检查表单双语渲染、非法参数提示与未知检查 YAML 退路。
{
  const { I18nProvider, AuditPlanEditor, BUILTIN_CHECKS } = await loadEditorBundle();
  const richSource = [
    'plays:',
    '  - name: 标准体检',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: SSH 登录',
    '        type: audit_check',
    '        args:',
    '          check: ssh_bruteforce',
    '          ssh_bruteforce_medium: 25',
    '          ssh_bruteforce_high: 250',
    '        audit:',
    '          id: login_burst_custom',
    '      - name: 端口',
    '        type: audit_check',
    '        args:',
    '          check: exposed_ports',
    '          allowed_ports: [22, 80, 443]',
    '          exposed_ports_medium_count: 6',
    '        audit: {id: open_ports}',
    '      - name: 进程',
    '        type: audit_check',
    '        args: {check: persistence_check, high_cpu_percent: 75}',
    '        audit: {id: persistence}',
    '      - name: 审计日志',
    '        type: audit_check',
    '        args: {check: audit_logging}',
    '        audit: {id: audit_log}',
  ].join('\n');
  const parsedRich = parseAuditPlanSource(richSource);
  assert.equal(parsedRich.ok, true);
  assert.deepEqual(validateAuditPlanDraft(parsedRich.draft), []);

  const richZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: richSource, onChange: () => {} }),
    'zh',
  );
  for (const expected of [
    'SSH 暴力破解与异常登录',
    'SSH 暴力破解中危阈值',
    'SSH 暴力破解高危阈值',
    '端口白名单（allowed_ports）',
    '全网卡监听端口数阈值',
    '高 CPU 进程阈值',
    '审计日志配置检查',
    'args.check: ssh_bruteforce',
    'args.check: exposed_ports',
    'args.check: persistence_check',
    'args.check: audit_logging',
    '标注来源、真实时间窗与截断',
    'value="25"',
    'value="250"',
    'value="22, 80, 443"',
    'value="6"',
    'value="75"',
    'value="login_burst_custom"',
  ]) {
    assert.ok(richZh.includes(expected), 'Chinese rich render should include ' + expected);
  }
  const richEn = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: richSource, onChange: () => {} }),
    'en',
  );
  for (const expected of [
    'SSH brute force and anomalous logins',
    'SSH brute-force medium threshold',
    'SSH brute-force high threshold',
    'Allowed ports (allowed_ports)',
    'Public listener count threshold',
    'High CPU process threshold',
    'Audit logging',
    'args.check: ssh_bruteforce',
    'args.check: exposed_ports',
    'args.check: persistence_check',
    'args.check: audit_logging',
    'Reports source, real time window and truncation',
    'Checks auditing, log persistence and rotation settings',
  ]) {
    assert.ok(richEn.includes(expected), 'English rich render should include ' + expected);
  }
  assert.ok(!richEn.includes('SSH 暴力破解中危阈值'));
  assert.ok(!richEn.includes('端口白名单（allowed_ports）'));

  const allChecksSource = [
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    ...BUILTIN_CHECK_IDS.flatMap((id, index) => [
      `      - name: ${id}`,
      '        type: audit_check',
      '        args:',
      `          check: ${id}`,
      '        audit:',
      `          id: item_${index}_${id}`,
      ...(isProductionCheckId(id) ? ['          enabled: false'] : []),
    ]),
  ].join('\n');
  const parsedAll = parseAuditPlanSource(allChecksSource);
  assert.equal(parsedAll.ok, true);
  assert.deepEqual(validateAuditPlanDraft(parsedAll.draft), []);
  const serializedAll = serializeAuditPlanDraft(parsedAll.draft);
  assert.equal(serializedAll.ok, true);
  const allReread = parseAuditPlanSource(serializedAll.source);
  assert.equal(allReread.ok, true);
  assert.deepEqual(allReread.draft, parsedAll.draft);
  const allZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: serializedAll.source, onChange: () => {} }),
    'zh',
  );
  const allEn = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: serializedAll.source, onChange: () => {} }),
    'en',
  );
  for (const check of BUILTIN_CHECKS) {
    assert.ok(allZh.includes(`args.check: ${check.id}`), 'Chinese form renders ' + check.id);
    assert.ok(allZh.includes(check.label.zh), 'Chinese badge renders ' + check.id);
    assert.ok(allZh.includes(check.description.zh), 'Chinese description renders ' + check.id);
    assert.ok(allEn.includes(`args.check: ${check.id}`), 'English form renders ' + check.id);
    assert.ok(allEn.includes(check.label.en), 'English badge renders ' + check.id);
    assert.ok(allEn.includes(check.description.en), 'English description renders ' + check.id);
  }

  const invalidPortsZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, {
      source: singleCheckSource('exposed_ports', { args: ['allowed_ports: [0]'] }),
      onChange: () => {},
    }),
    'zh',
  );
  assert.ok(invalidPortsZh.includes('校验问题（1）'));
  assert.ok(invalidPortsZh.includes('端口 0 超出有效范围（1–65535）'));
  const invalidPortsEn = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, {
      source: singleCheckSource('exposed_ports', { args: ['allowed_ports: [0]'] }),
      onChange: () => {},
    }),
    'en',
  );
  assert.ok(invalidPortsEn.includes('Port 0 is outside the valid range (1–65535).'));

  const unknownCheckSource = [
    '# keep unknown',
    'plays:',
    '  - hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: future',
    '        type: audit_check',
    '        args:',
    '          check: custom_future_check',
    '        audit:',
    '          id: future',
  ].join('\n');
  expectParseFailure(unknownCheckSource, 'task.checkUnsupported', 'unknown check id');
  const unknownCheckZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: unknownCheckSource, onChange: () => {} }),
    'zh',
  );
  assert.ok(unknownCheckZh.includes('audit_check 不支持检查项：custom_future_check'));
  assert.ok(unknownCheckZh.includes('# keep unknown'), 'unknown check YAML is preserved');
  assert.ok(!unknownCheckZh.includes('添加所选检查'));
  const unknownGraphTab = (unknownCheckZh.match(/<button[^>]*id="[^"]*-tab-graph"[^>]*>/) || [''])[0];
  assert.ok(unknownGraphTab.includes('disabled'));
  const unknownCheckEn = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: unknownCheckSource, onChange: () => {} }),
    'en',
  );
  assert.ok(unknownCheckEn.includes('audit_check does not support check: custom_future_check'));
  assert.ok(unknownCheckEn.includes('# keep unknown'));

  const badPortsTypeSource = singleCheckSource('exposed_ports', { args: ['allowed_ports: 80'] });
  expectParseFailure(badPortsTypeSource, 'task.portsType', 'ports scalar fallback');
  const badPortsZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: badPortsTypeSource, onChange: () => {} }),
    'zh',
  );
  assert.ok(badPortsZh.includes('参数 allowed_ports 必须是整数数组'));
  assert.ok(badPortsZh.includes('allowed_ports: 80'), 'invalid ports YAML is preserved');
  assert.ok(!badPortsZh.includes('添加所选检查'));
}

// 11. 生产方案八项检查：契约校验、启用强制、基线参照语义与 YAML 往返。
{
  const validDigest = '0123456789abcdef'.repeat(4);

  {
    const source = singleCheckSource('startup_drift');
    const implicit = parseAuditPlanSource(source.replace('enabled: true', ''));
    assert.deepEqual(issueCodes(validateAuditPlanDraft(implicit.draft)), ['production.explicit']);
    const pair = parseAuditPlanSource(source).draft;
    pair.tasks.push({ ...pair.tasks[0], auditId: 'other' });
    assert.deepEqual(issueCodes(validateAuditPlanDraft(pair)), ['production.duplicate']);
    pair.tasks[1].enabled = false;
    assert.deepEqual(validateAuditPlanDraft(pair), []);
  }
  // certificate_expiry
  {
    const ok = parseAuditPlanSource(singleCheckSource('certificate_expiry', {
      args: ['target: /etc/ssl/certs/app.pem', 'limit: 45'],
    }));
    assert.equal(ok.ok, true);
    assert.deepEqual(validateAuditPlanDraft(ok.draft), []);
    const serialized = serializeAuditPlanDraft(ok.draft);
    assert.equal(serialized.ok, true);
    assert.deepEqual(parseAuditPlanSource(serialized.source).draft, ok.draft);

    const enabledMissing = parseAuditPlanSource(singleCheckSource('certificate_expiry'));
    assert.equal(enabledMissing.ok, true);
    assert.deepEqual(issueCodes(validateAuditPlanDraft(enabledMissing.draft)), ['production.target.required']);
    assert.equal(serializeAuditPlanDraft(enabledMissing.draft).ok, false);

    const badPath = clone(ok.draft);
    badPath.tasks[0].target = 'etc/ssl/certs/app.pem';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badPath)), ['production.target.pemPath']);
    const badExt = clone(ok.draft);
    badExt.tasks[0].target = '/etc/ssl/certs/app.txt';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badExt)), ['production.target.pemPath']);
    const traversal = clone(ok.draft);
    traversal.tasks[0].target = '/etc/ssl/../certs/app.pem';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(traversal)), ['production.target.pemPath']);
    const limitLow = clone(ok.draft);
    limitLow.tasks[0].limit = '0';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(limitLow)), ['production.limit.range']);
    const limitHigh = clone(ok.draft);
    limitHigh.tasks[0].limit = '3651';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(limitHigh)), ['production.limit.range']);
    const limitMax = clone(ok.draft);
    limitMax.tasks[0].limit = '3650';
    assert.deepEqual(validateAuditPlanDraft(limitMax), []);
    expectParseFailure(
      singleCheckSource('certificate_expiry', { args: ['target: 123'] }),
      'task.argStringType',
      'certificate_expiry non-string target',
    );
    expectParseFailure(
      singleCheckSource('certificate_expiry', { args: ['target: /etc/a.pem', 'limit: "30"'] }),
      'task.thresholdType',
      'certificate_expiry string limit',
    );
    expectParseFailure(
      singleCheckSource('certificate_expiry', { args: ['target: /etc/a.pem', 'expected: active'] }),
      'task.unsupportedArg',
      'certificate_expiry unexpected expected arg',
    );
  }

  // backup_freshness
  {
    const ok = parseAuditPlanSource(singleCheckSource('backup_freshness', {
      args: ['target: /var/backups/app', 'limit: 48'],
    }));
    assert.equal(ok.ok, true);
    assert.deepEqual(validateAuditPlanDraft(ok.draft), []);
    assert.deepEqual(parseAuditPlanSource(serializeAuditPlanDraft(ok.draft).source).draft, ok.draft);
    const badDir = clone(ok.draft);
    badDir.tasks[0].target = 'var/backups';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badDir)), ['production.target.absDir']);
    const limitHigh = clone(ok.draft);
    limitHigh.tasks[0].limit = '87601';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(limitHigh)), ['production.limit.range']);
    const limitMax = clone(ok.draft);
    limitMax.tasks[0].limit = '87600';
    assert.deepEqual(validateAuditPlanDraft(limitMax), []);
  }

  // container_policy
  {
    const okDocker = parseAuditPlanSource(singleCheckSource('container_policy', {
      args: ['target: docker:web_01.prod'],
    }));
    assert.equal(okDocker.ok, true);
    assert.deepEqual(validateAuditPlanDraft(okDocker.draft), []);
    const okPodman = parseAuditPlanSource(singleCheckSource('container_policy', {
      args: ['target: podman:api-1'],
    }));
    assert.equal(okPodman.ok, true);
    assert.deepEqual(validateAuditPlanDraft(okPodman.draft), []);
    const badPrefix = clone(okDocker.draft);
    badPrefix.tasks[0].target = 'containerd:web';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badPrefix)), ['production.target.container']);
    const badEmpty = clone(okDocker.draft);
    badEmpty.tasks[0].target = 'docker:';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badEmpty)), ['production.target.container']);
    expectParseFailure(
      singleCheckSource('container_policy', { args: ['target: docker:web', 'limit: 1'] }),
      'task.unsupportedArg',
      'container_policy unsupported limit',
    );
  }

  // critical_services
  {
    const ok = parseAuditPlanSource(singleCheckSource('critical_services', {
      args: ['target: nginx.service', 'expected: active'],
    }));
    assert.equal(ok.ok, true);
    assert.deepEqual(validateAuditPlanDraft(ok.draft), []);
    assert.deepEqual(parseAuditPlanSource(serializeAuditPlanDraft(ok.draft).source).draft, ok.draft);
    const missingBoth = parseAuditPlanSource(singleCheckSource('critical_services'));
    assert.equal(missingBoth.ok, true);
    assert.deepEqual(
      issueCodes(validateAuditPlanDraft(missingBoth.draft)),
      ['production.target.required', 'production.expected.required'],
    );
    const badState = clone(ok.draft);
    badState.tasks[0].expected = 'reloading';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badState)), ['production.expected.serviceState']);
    const badUnit = clone(ok.draft);
    badUnit.tasks[0].target = 'nginx';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badUnit)), ['production.target.serviceUnit']);
  }

  // kernel_policy
  {
    for (const param of ['kernel.randomize_va_space', 'kernel.kptr_restrict']) {
      const ok = parseAuditPlanSource(singleCheckSource('kernel_policy', {
        args: [`target: ${param}`, 'expected: "2"'],
      }));
      assert.equal(ok.ok, true);
      assert.deepEqual(validateAuditPlanDraft(ok.draft), [], param + ' allows "2"');
    }
    for (const param of ['net.ipv4.ip_forward', 'fs.protected_symlinks', 'fs.protected_hardlinks']) {
      const ok = parseAuditPlanSource(singleCheckSource('kernel_policy', {
        args: [`target: ${param}`, 'expected: "0"'],
      }));
      assert.equal(ok.ok, true);
      assert.deepEqual(validateAuditPlanDraft(ok.draft), [], param + ' allows "0"');
      const rejectTwo = clone(ok.draft);
      rejectTwo.tasks[0].expected = '2';
      assert.deepEqual(
        issueCodes(validateAuditPlanDraft(rejectTwo)),
        ['production.expected.kernelValue'],
        param + ' rejects "2"',
      );
    }
    const badParam = parseAuditPlanSource(singleCheckSource('kernel_policy', {
      args: ['target: vm.swappiness', 'expected: "1"'],
    }));
    assert.equal(badParam.ok, true);
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badParam.draft)), ['production.target.kernelParam']);
    expectParseFailure(
      singleCheckSource('kernel_policy', { args: ['target: net.ipv4.ip_forward', 'expected: 0'] }),
      'task.argStringType',
      'kernel_policy numeric expected rejected',
    );
  }

  // startup_drift
  {
    const baseline = parseAuditPlanSource(singleCheckSource('startup_drift'));
    assert.equal(baseline.ok, true);
    assert.deepEqual(validateAuditPlanDraft(baseline.draft), [], 'startup_drift without expected establishes baseline');
    const withDigest = parseAuditPlanSource(singleCheckSource('startup_drift', {
      args: [`expected: "${validDigest}"`],
    }));
    assert.equal(withDigest.ok, true);
    assert.deepEqual(validateAuditPlanDraft(withDigest.draft), []);
    assert.deepEqual(parseAuditPlanSource(serializeAuditPlanDraft(withDigest.draft).source).draft, withDigest.draft);
    const badUpper = clone(withDigest.draft);
    badUpper.tasks[0].expected = validDigest.toUpperCase();
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badUpper)), ['production.expected.sha256']);
    const badShort = clone(withDigest.draft);
    badShort.tasks[0].expected = 'abcd';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badShort)), ['production.expected.sha256']);
    expectParseFailure(
      singleCheckSource('startup_drift', { args: ['target: sshd.service'] }),
      'task.unsupportedArg',
      'startup_drift rejects target',
    );
  }

  // ssh_authorization_drift
  {
    const baseline = parseAuditPlanSource(singleCheckSource('ssh_authorization_drift', {
      args: ['target: /home/ubuntu/.ssh/authorized_keys'],
    }));
    assert.equal(baseline.ok, true);
    assert.deepEqual(validateAuditPlanDraft(baseline.draft), []);
    const withDigest = clone(baseline.draft);
    withDigest.tasks[0].expected = validDigest;
    withDigest.tasks[0].expectedPresent = true;
    assert.deepEqual(validateAuditPlanDraft(withDigest), []);
    const badPath = clone(baseline.draft);
    badPath.tasks[0].target = '/home/ubuntu/.ssh/id_rsa';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badPath)), ['production.target.authorizedKeys']);
    const badDigest = clone(withDigest);
    badDigest.tasks[0].expected = 'Z'.repeat(64);
    assert.deepEqual(issueCodes(validateAuditPlanDraft(badDigest)), ['production.expected.sha256']);
  }

  // log_anomalies
  {
    const ok = parseAuditPlanSource(singleCheckSource('log_anomalies', {
      args: ['target: nginx.service', 'limit: 120'],
    }));
    assert.equal(ok.ok, true);
    assert.deepEqual(validateAuditPlanDraft(ok.draft), []);
    assert.deepEqual(parseAuditPlanSource(serializeAuditPlanDraft(ok.draft).source).draft, ok.draft);
    for (const sshUnit of ['ssh.service', 'sshd.service', 'sshd@127.0.0.1.service']) {
      const bad = clone(ok.draft);
      bad.tasks[0].target = sshUnit;
      assert.deepEqual(
        issueCodes(validateAuditPlanDraft(bad)),
        ['production.target.nonSshService'],
        sshUnit + ' rejected',
      );
    }
    const limitZero = clone(ok.draft);
    limitZero.tasks[0].limit = '0';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(limitZero)), ['production.limit.range']);
    const limitHigh = clone(ok.draft);
    limitHigh.tasks[0].limit = '1441';
    assert.deepEqual(issueCodes(validateAuditPlanDraft(limitHigh)), ['production.limit.range']);
    const limitMax = clone(ok.draft);
    limitMax.tasks[0].limit = '1440';
    assert.deepEqual(validateAuditPlanDraft(limitMax), []);
  }

  // 双语渲染：授权提示、基线参照说明、非枚举值保留。
  const { I18nProvider, AuditPlanEditor } = await loadEditorBundle();
  const prodSource = [
    'plays:',
    '  - name: 生产检查',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    '      - name: 证书',
    '        type: audit_check',
    '        args: {check: certificate_expiry}',
    '        audit: {id: cert_item, enabled: false}',
    '      - name: 启动漂移',
    '        type: audit_check',
    '        args: {check: startup_drift}',
    '        audit: {id: startup_item, enabled: true}',
    '      - name: 内核基线',
    '        type: audit_check',
    '        args: {check: kernel_policy, target: vm.swappiness, expected: "2"}',
    '        audit: {id: kernel_item, enabled: true}',
  ].join('\n');
  const prodZh = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: prodSource, onChange: () => {} }),
    'zh',
  );
  assert.ok(prodZh.includes('启用此检查即授权读取所指定的只读元数据；未配置目标时不应采集。'));
  assert.ok(prodZh.includes('未填写时仅建立参照且不评分'));
  assert.ok(prodZh.includes('value="vm.swappiness"'), 'unknown enum target is preserved in select');
  assert.ok(prodZh.includes('target 必须是受支持的内核参数枚举值。'));

  const prodEn = renderWithLanguage(
    I18nProvider,
    React.createElement(AuditPlanEditor, { source: prodSource, onChange: () => {} }),
    'en',
  );
  assert.ok(prodEn.includes('Enabling this check authorizes reading the specified read-only metadata; unconfigured checks should not collect.'));
  assert.ok(prodEn.includes('only establishes a baseline and does not score'));
  assert.ok(prodEn.includes('value="vm.swappiness"'));
  assert.ok(prodEn.includes('target must be one of the supported kernel parameters.'));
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
