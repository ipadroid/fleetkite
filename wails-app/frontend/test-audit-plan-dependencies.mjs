import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  AUDIT_PLUGIN_ALLOWED_PERMISSIONS,
  auditPlanChoices,
  checkAuditPluginPermissions,
  parseAuditPlanDependencies,
  withAuditPlanChoice,
} from './src/components/SecurityAudit/auditPlanDependencies.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

function planSource(tasks) {
  return [
    'plays:',
    '  - name: Web audit',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks:',
    ...tasks,
    '',
  ].join('\n');
}

const sampleSource = planSource([
  '      - name: Health',
  '        type: audit_check',
  '        args: {check: system_health}',
  '        audit: {id: host_health}',
  '      - name: Nginx',
  '        type: fleetkite/service-status',
  '        args: {unit: nginx.service}',
  '        audit: {id: nginx_running, pass_when: "result.exists", severity: medium}',
  '      - name: Disabled SSH',
  '        type: fleetkite/service-status',
  '        args: {unit: sshd.service}',
  '        audit: {id: sshd_running, enabled: false, pass_when: "result.exists", severity: low}',
  '      - name: Extra',
  '        type: acme/audit-extra',
  '        args: {}',
  '        audit: {id: extra, pass_when: "result.ok", severity: high}',
  '      - name: Disabled only check',
  '        type: acme/disabled-check',
  '        args: {}',
  '        audit: {id: disabled_only, enabled: false, pass_when: "result.ok", severity: medium}',
  '      - name: Dynamic template is ignored',
  '        type: "{{ dynamic }}"',
  '        args: {}',
  '        audit: {id: template_item, pass_when: "result.ok", severity: low}',
]);

// 1. Single-play dependency extraction includes disabled tasks, excludes built-ins,
//    deduplicates repeated plugin IDs, and never rewrites the source.
{
  const before = sampleSource;
  const parsed = parseAuditPlanDependencies(sampleSource);
  assert.equal(parsed.error, undefined);
  assert.deepEqual(parsed.plugins, ['fleetkite/service-status', 'acme/audit-extra', 'acme/disabled-check']);
  assert.equal(sampleSource, before, 'source must not be rewritten');

  const tagged = planSource([
    '      - name: Tagged string',
    '        type: !!str fleetkite/service-status',
    '        args: {}',
    '        audit: {id: tagged, pass_when: "result.ok", severity: medium}',
  ]);
  const taggedParsed = parseAuditPlanDependencies(tagged);
  assert.equal(taggedParsed.error, undefined);
  assert.deepEqual(taggedParsed.plugins, ['fleetkite/service-status']);
}

// 2. Strict parser refuses anchors, aliases, tags, merge keys, multi-document,
//    duplicate keys, oversized input, and non-single-play structure.
{
  const unsafeCases = [
    planSource([
      '      - name: Anchored',
      '        type: &shared fleetkite/service-status',
      '        args: {}',
      '        audit: {id: anchored, pass_when: "result.ok", severity: medium}',
    ]),
    planSource([
      '      - name: First',
      '        type: fleetkite/service-status',
      '        args: &shared {}',
      '        audit: {id: first, pass_when: "result.ok", severity: medium}',
      '      - name: Second',
      '        type: fleetkite/service-status',
      '        args: *shared',
      '        audit: {id: second, pass_when: "result.ok", severity: medium}',
    ]),
    planSource([
      '      - name: Custom tag',
      '        type: !custom fleetkite/service-status',
      '        args: {}',
      '        audit: {id: tagged, pass_when: "result.ok", severity: medium}',
    ]),
    planSource([
      '      - name: Merge key',
      '        type: fleetkite/service-status',
      '        args: {}',
      '        audit: {<<: {id: merged}, pass_when: "result.ok", severity: medium}',
    ]),
  ];
  for (const source of unsafeCases) {
    const parsed = parseAuditPlanDependencies(source);
    assert.equal(parsed.error, 'unsafe_yaml');
    assert.deepEqual(parsed.plugins, []);
  }

  const multipleDocs = parseAuditPlanDependencies(sampleSource + '---\nplays: []\n');
  assert.equal(multipleDocs.error, 'invalid_yaml');
  assert.deepEqual(multipleDocs.plugins, []);

  const duplicateKey = parseAuditPlanDependencies([
    'plays:',
    '  - name: Duplicate',
    '    name: Duplicate again',
    '    hosts: all',
    '    gather_facts: false',
    '    tasks: []',
    '',
  ].join('\n'));
  assert.equal(duplicateKey.error, 'invalid_yaml');

  const tooLarge = parseAuditPlanDependencies('x'.repeat((1 << 20) + 1));
  assert.equal(tooLarge.error, 'too_large');

  for (const source of [
    'plays: []\n',
    'plays:\n  - hosts: all\n    gather_facts: false\n    tasks: []\n  - hosts: all\n    gather_facts: false\n    tasks: []\n',
    'plays:\n  - hosts: all\n    gather_facts: false\n',
    '- just a list\n',
    'plays: {}\n',
  ]) {
    const parsed = parseAuditPlanDependencies(source);
    assert.equal(parsed.error, 'invalid_structure');
    assert.deepEqual(parsed.plugins, []);
  }

  const broken = parseAuditPlanDependencies('plays:\n  - tasks: [\n');
  assert.ok(broken.error, 'malformed YAML must return a parse error');
  assert.deepEqual(broken.plugins, []);
}

// 3. Choices only keep referenced, unlocked, explicit selections; pinned and
//    removed references are dropped.
{
  const digest = (char) => char.repeat(64);
  const pins = { 'fleetkite/service-status': digest('a') };
  const choices = {
    'fleetkite/service-status': digest('b'),
    'acme/audit-extra': digest('c'),
    'acme/disabled-check': '   ',
    'acme/unreferenced': digest('d'),
  };
  assert.deepEqual(auditPlanChoices(sampleSource, pins, choices), {
    'acme/audit-extra': digest('c'),
  });

  const withoutExtra = planSource([
    '      - name: Nginx',
    '        type: fleetkite/service-status',
    '        args: {}',
    '        audit: {id: nginx_running, pass_when: "result.ok", severity: medium}',
    '      - name: Built-in only',
    '        type: audit_check',
    '        args: {check: system_health}',
    '        audit: {id: host_health}',
  ]);
  assert.deepEqual(auditPlanChoices(withoutExtra, pins, choices), {});

  const duplicateTasks = planSource([
    '      - name: Extra one',
    '        type: acme/audit-extra',
    '        args: {}',
    '        audit: {id: extra_one, pass_when: "result.ok", severity: high}',
    '      - name: Extra two',
    '        type: acme/audit-extra',
    '        args: {}',
    '        audit: {id: extra_two, enabled: false, pass_when: "result.ok", severity: high}',
  ]);
  assert.deepEqual(auditPlanChoices(duplicateTasks, {}, { 'acme/audit-extra': digest('e') }), {
    'acme/audit-extra': digest('e'),
  });
  assert.deepEqual(auditPlanChoices('plays: []\n', pins, choices), {});
  assert.deepEqual(auditPlanChoices(sampleSource, pins, null), {});

  // Selecting an exact version updates only that unlocked plugin.
  assert.deepEqual(
    withAuditPlanChoice(sampleSource, pins, choices, 'acme/audit-extra', digest('f')),
    { 'acme/audit-extra': digest('f') },
  );
  // Pinned plugins cannot be changed by a new choice.
  assert.deepEqual(
    withAuditPlanChoice(sampleSource, pins, choices, 'fleetkite/service-status', digest('0')),
    { 'acme/audit-extra': digest('c') },
  );
  // Clearing an explicit choice removes it.
  assert.deepEqual(
    withAuditPlanChoice(sampleSource, pins, choices, 'acme/audit-extra', ''),
    {},
  );
  // Unreferenced IDs are ignored.
  assert.deepEqual(
    withAuditPlanChoice(sampleSource, pins, choices, 'acme/unreferenced', digest('1')),
    { 'acme/audit-extra': digest('c') },
  );
}

// 4. Permission checks mirror the read-only allowlist and reject duplicates.
{
  assert.deepEqual([...AUDIT_PLUGIN_ALLOWED_PERMISSIONS], ['facts.read', 'service.status']);
  assert.deepEqual(checkAuditPluginPermissions(['facts.read', 'service.status']), {
    exceeded: [],
    duplicated: [],
  });
  assert.deepEqual(checkAuditPluginPermissions([]), { exceeded: [], duplicated: [] });
  assert.deepEqual(checkAuditPluginPermissions(undefined), { exceeded: [], duplicated: [] });
  assert.deepEqual(checkAuditPluginPermissions(['facts.read', 'text.ensure']), {
    exceeded: ['text.ensure'],
    duplicated: [],
  });
  assert.deepEqual(checkAuditPluginPermissions(['facts.read', 'facts.read']), {
    exceeded: [],
    duplicated: ['facts.read'],
  });
  assert.deepEqual(checkAuditPluginPermissions(['service.status', 'facts.read', 'cmd.run', 'cmd.run']), {
    exceeded: ['cmd.run'],
    duplicated: ['cmd.run'],
  });
}

// 5. Component static constraints: no API calls, theme variables, narrow layout.
{
  const tsxSource = readFileSync(
    path.join(frontendDir, 'src/components/SecurityAudit/AuditPlanDependencies.tsx'),
    'utf8',
  );
  const cssSource = readFileSync(
    path.join(frontendDir, 'src/components/SecurityAudit/AuditPlanDependencies.css'),
    'utf8',
  );
  assert.match(tsxSource, /import type \{ ManagedPlugin \} from '\.\.\/\.\.\/services\/api';/);
  assert.doesNotMatch(tsxSource, /\bapi\s*\./);
  assert.doesNotMatch(tsxSource, /\bfetch\s*\(/);
  assert.doesNotMatch(tsxSource, /ApproveLocalPlugin|InstallPlugin|GetPluginManagement/);
  assert.match(cssSource, /var\(--/);
  assert.match(cssSource, /@container/);
  assert.match(cssSource, /@media \(max-width: 560px\)/);
}

async function loadBundle(contents) {
  const result = await esbuild.build({
    stdin: { contents, resolveDir: frontendDir, loader: 'tsx' },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server', 'js-yaml'],
    loader: { '.svg': 'dataurl' },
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

const { I18nProvider, AuditPlanDependencies } = await loadBundle(`
  export { I18nProvider } from './src/i18n/index.tsx';
  export { AuditPlanDependencies } from './src/components/SecurityAudit/AuditPlanDependencies.tsx';
`);

const digestOf = (char) => char.repeat(64);
const dStatus1 = digestOf('1');
const dStatus2 = digestOf('2');
const dLocked = digestOf('4');
const dPending = digestOf('5');
const dBroad = digestOf('6');
const dOldInstalled = digestOf('7');
const dOldPinned = digestOf('8');
const dOther = digestOf('f');

function managedPlugin(id, version, sha256, permissions, approved = true) {
  return {
    info: {
      name: id,
      version,
      sha256,
      description: '',
      manifest: { title: id, permissions, argsSchema: {} },
    },
    ...(approved ? { approval: { grants: permissions.slice(), approvedAt: '2026-12-20T00:00:00Z' } } : {}),
  };
}

const plugins = [
  managedPlugin('fleetkite/service-status', '1.0.0', dStatus1, ['facts.read']),
  managedPlugin('fleetkite/service-status', '2.0.0', dStatus2, ['service.status']),
  managedPlugin('official/locked', '1.2.3', dLocked, ['facts.read', 'service.status']),
  managedPlugin('acme/pending', '0.1.0', dPending, [], false),
  managedPlugin('acme/broad', '0.2.0', dBroad, ['facts.read', 'text.ensure']),
  managedPlugin('official/old', '0.9.0', dOldInstalled, ['facts.read']),
];

const dependencySource = planSource([
  '      - name: Locked service',
  '        type: official/locked',
  '        args: {}',
  '        audit: {id: locked, pass_when: "result.ok", severity: medium}',
  '      - name: Status one',
  '        type: fleetkite/service-status',
  '        args: {unit: nginx.service}',
  '        audit: {id: status_one, pass_when: "result.ok", severity: medium}',
  '      - name: Pending plugin',
  '        type: acme/pending',
  '        args: {}',
  '        audit: {id: pending, pass_when: "result.ok", severity: medium}',
  '      - name: Broad plugin',
  '        type: acme/broad',
  '        args: {}',
  '        audit: {id: broad, pass_when: "result.ok", severity: medium}',
  '      - name: Broad plugin disabled duplicate',
  '        type: acme/broad',
  '        args: {}',
  '        audit: {id: broad_disabled, enabled: false, pass_when: "result.ok", severity: medium}',
  '      - name: Missing plugin',
  '        type: acme/missing',
  '        args: {}',
  '        audit: {id: missing, pass_when: "result.ok", severity: medium}',
  '      - name: Old locked plugin',
  '        type: official/old',
  '        args: {}',
  '        audit: {id: old, pass_when: "result.ok", severity: medium}',
]);

const pins = { 'official/locked': dLocked, 'official/old': dOldPinned };
const scenarioChoices = {
  'acme/pending': dPending,
  'acme/broad': dBroad,
  'official/locked': dOther,
};

function renderComponent(lang, props) {
  const storage = { getItem: () => lang, setItem: () => {} };
  globalThis.localStorage = storage;
  globalThis.window = { localStorage: storage };
  return renderToStaticMarkup(
    React.createElement(
      I18nProvider,
      null,
      React.createElement(AuditPlanDependencies, {
        source: dependencySource,
        plugins,
        pins,
        choices: {},
        onChange: () => {},
        ...props,
      }),
    ),
  );
}

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function rowHtml(html, id) {
  const pattern = new RegExp('<li[^>]*data-plugin-id="' + escapeRegExp(id) + '"[^>]*>[\\s\\S]*?</li>');
  const match = html.match(pattern);
  assert.ok(match, 'expected a rendered row for ' + id);
  return match[0];
}

// 6. Bilingual SSR: locked shows actual version and digest; unlocked requires a
//    manual exact selection; every blocking state is explicit and points to
//    Plugin Manager without rendering approval actions.
for (const [lang, expected] of [
  ['zh', {
    locked: '已锁定',
    unlocked: '未锁定',
    ready: '可执行',
    unselected: '未选择版本',
    unapproved: '未授权',
    permissions: '权限超出只读白名单',
    missing: '插件缺失',
    unavailable: '不可用版本',
    noVersion: '未找到已安装版本',
    manager: '插件管理',
    placeholder: '请选择精确版本',
  }],
  ['en', {
    locked: 'Locked',
    unlocked: 'Not locked',
    ready: 'Ready',
    unselected: 'No version selected',
    unapproved: 'Not approved',
    permissions: 'Permissions exceed read-only allowlist',
    missing: 'Plugin missing',
    unavailable: 'Version unavailable',
    noVersion: 'No installed version found',
    manager: 'Plugin Manager',
    placeholder: 'Select exact version',
  }],
]) {
  const html = renderComponent(lang, { choices: scenarioChoices });
  assert.equal(html.includes('<button'), false, 'component must not render authorization/install actions');
  assert.equal((html.match(/data-plugin-id=/g) || []).length, 6);
  assert.equal((html.match(/data-plugin-id="acme\/broad"/g) || []).length, 1, 'duplicate tasks must dedupe in SSR');
  assert.equal((html.match(/<select/g) || []).length, 3, 'only installed unlocked plugins render selects');
  assert.equal((html.match(/<option value=""/g) || []).length, 3);


  const lockedRow = rowHtml(html, 'official/locked');
  assert.ok(lockedRow.includes(expected.locked));
  assert.ok(lockedRow.includes('1.2.3'));
  assert.ok(lockedRow.includes(dLocked));
  assert.ok(lockedRow.includes(expected.ready));
  assert.equal(lockedRow.includes('<select'), false);

  const statusRow = rowHtml(html, 'fleetkite/service-status');
  assert.ok(statusRow.includes(expected.unlocked));
  assert.ok(statusRow.includes(expected.unselected));
  assert.ok(statusRow.includes(expected.placeholder));
  assert.ok(statusRow.includes('value="' + dStatus1 + '"'));
  assert.ok(statusRow.includes('value="' + dStatus2 + '"'));
  assert.ok(statusRow.includes('1.0.0'));
  assert.ok(statusRow.includes('2.0.0'));
  assert.ok(statusRow.includes('<select'));
  assert.ok(statusRow.includes('data-state="unselected"'));
  const statusSelected = statusRow.match(/<option\b[^>]*selected=""[^>]*>/g) || [];
  assert.ok(statusSelected.length > 0);
  for (const option of statusSelected) {
    assert.ok(option.includes('value=""'), 'unlocked plugins must not auto-select a concrete version: ' + option);
  }

  const pendingRow = rowHtml(html, 'acme/pending');
  assert.ok(pendingRow.includes(expected.unapproved));
  assert.ok(pendingRow.includes(expected.manager));
  assert.ok(pendingRow.includes('<select'));

  const broadRow = rowHtml(html, 'acme/broad');
  assert.ok(broadRow.includes(expected.permissions));
  assert.ok(broadRow.includes('text.ensure'));
  assert.ok(broadRow.includes('facts.read'));
  assert.ok(broadRow.includes('service.status'));
  assert.ok(broadRow.includes(expected.manager));
  assert.ok(broadRow.includes('data-state="blocked"'));

  const missingRow = rowHtml(html, 'acme/missing');
  assert.ok(missingRow.includes(expected.missing));
  assert.ok(missingRow.includes(expected.manager));
  assert.ok(missingRow.includes('data-state="missing"'));
  assert.equal(missingRow.includes('<select'), false);

  const oldRow = rowHtml(html, 'official/old');
  assert.ok(oldRow.includes(expected.locked));
  assert.ok(oldRow.includes(dOldPinned));
  assert.ok(oldRow.includes(expected.unavailable));
  assert.ok(oldRow.includes(expected.noVersion));
  assert.ok(oldRow.includes(expected.manager));
  assert.ok(oldRow.includes('data-state="unavailable"'));
  assert.equal(oldRow.includes('<select'), false);

  if (lang === 'en') {
    assert.equal(html.includes('插件管理'), false);
    assert.equal(html.includes('已锁定'), false);
  }
}

// 7. Selection, disabled state, pinned choice conflicts, built-in-only and parse errors.
{
  const untouchedHtml = renderComponent('zh', {});
  const untouchedSelected = untouchedHtml.match(/<option\b[^>]*selected=""[^>]*>/g) || [];
  assert.equal(untouchedSelected.length, 3);
  for (const option of untouchedSelected) {
    assert.ok(option.includes('value=""'), 'unselected rows must only select the placeholder: ' + option);
  }

  const selectedHtml = renderComponent('zh', {
    choices: { 'fleetkite/service-status': dStatus1, 'official/locked': dOther },
    disabled: true,
  });
  const statusRow = rowHtml(selectedHtml, 'fleetkite/service-status');
  assert.ok(statusRow.includes('1.0.0'));
  assert.ok(statusRow.includes(dStatus1));
  assert.ok(statusRow.includes('<option value="' + dStatus1 + '" selected="">'));
  assert.ok(statusRow.includes('data-state="ready"'));
  assert.ok(statusRow.includes('可执行'));
  assert.match(statusRow, /<select[^>]*disabled=""/);
  const lockedRow = rowHtml(selectedHtml, 'official/locked');
  assert.ok(lockedRow.includes('1.2.3'));
  assert.ok(lockedRow.includes(dLocked));
  assert.equal(lockedRow.includes(dOther), false, 'existing pins must win over choices');
  assert.equal(lockedRow.includes('<select'), false);

  const singleSource = planSource([
    '      - name: Single version',
    '        type: acme/single',
    '        args: {}',
    '        audit: {id: single, pass_when: "result.ok", severity: low}',
  ]);
  const singleHtml = renderComponent('zh', {
    source: singleSource,
    plugins: [managedPlugin('acme/single', '3.0.0', digestOf('9'), ['facts.read'])],
    pins: {},
    choices: {},
  });
  const singleRow = rowHtml(singleHtml, 'acme/single');
  assert.ok(singleRow.includes('data-state="unselected"'), 'single option must still require manual selection');
  const singleSelected = singleRow.match(/<option\b[^>]*selected=""[^>]*>/g) || [];
  assert.ok(singleSelected.length > 0);
  for (const option of singleSelected) {
    assert.ok(option.includes('value=""'), 'single installed version must still wait for manual selection: ' + option);
  }
  assert.ok(singleRow.includes('3.0.0'));

  const emptyHtml = renderComponent('zh', {
    source: planSource([
      '      - name: Built-in',
      '        type: audit_check',
      '        args: {check: system_health}',
      '        audit: {id: host_health}',
    ]),
  });
  assert.ok(emptyHtml.includes('无需外部插件'));
  assert.equal(emptyHtml.includes('data-plugin-id='), false);

  const badZh = renderComponent('zh', { source: 'plays: []\n' });
  assert.ok(badZh.includes('role="alert"'));
  assert.ok(badZh.includes('plays[0].tasks'));
  assert.equal(badZh.includes('data-plugin-id='), false);

  const badEn = renderComponent('en', { source: 'plays: []\n' });
  assert.ok(badEn.includes('plays[0].tasks'));
  assert.ok(badEn.includes('single play'));
}

delete globalThis.window;
delete globalThis.localStorage;
console.log('AuditPlanDependencies parsing, choice filtering, selection UI, and bilingual SSR tests passed.');
