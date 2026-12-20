import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  isDynamicTemplatePath,
  isProtectedRoleEntryFile,
  normalizeRelativeFileName,
  resolveProjectIncludeTaskPath,
  resolveRoleIncludeTaskPath,
} from './src/components/Project/taskFilePaths.ts';
import { normalizeTask } from './src/components/Project/playbookParser.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

// 1. 项目级 include_tasks 相对路径规约测试
assert.equal(resolveProjectIncludeTaskPath(null, 'tasks/core.yml'), 'tasks/core.yml');
assert.equal(resolveProjectIncludeTaskPath('playbook.yml', './tasks/core.yml'), 'tasks/core.yml');
assert.equal(resolveProjectIncludeTaskPath('tasks/core.yml', 'sub/install.yml'), 'tasks/sub/install.yml');
assert.equal(resolveProjectIncludeTaskPath('tasks/core.yml', '../fixtures/included.yml'), 'fixtures/included.yml');
assert.equal(resolveProjectIncludeTaskPath('tasks/sub/setup.yml', '../common.yml'), 'tasks/common.yml');
assert.equal(resolveProjectIncludeTaskPath('tasks/core.yml', '../../escape.yml'), null);
assert.equal(resolveProjectIncludeTaskPath(null, '/abs/path.yml'), null);
assert.equal(resolveProjectIncludeTaskPath(null, '{{ env }}/tasks.yml'), null);
assert.equal(isDynamicTemplatePath('{{ var }}.yml'), true);
assert.equal(isDynamicTemplatePath('tasks/core.yml'), false);

// 2. 角色级 include_tasks 相对路径规约测试
assert.equal(resolveRoleIncludeTaskPath('main.yml', 'install.yml'), 'install.yml');
assert.equal(resolveRoleIncludeTaskPath('main.yml', 'tasks/install.yml'), 'install.yml');
assert.equal(resolveRoleIncludeTaskPath('main.yml', './sub/step.yml'), 'sub/step.yml');
assert.equal(resolveRoleIncludeTaskPath('sub/setup.yml', '../common.yml'), 'common.yml');
assert.equal(resolveRoleIncludeTaskPath('sub/setup.yml', 'step.yml'), 'sub/step.yml');
assert.equal(resolveRoleIncludeTaskPath('sub/setup.yml', 'tasks/install.yml'), 'install.yml');
assert.equal(resolveRoleIncludeTaskPath('main.yml', '../outside.yml'), null);
assert.equal(resolveRoleIncludeTaskPath('main.yml', '{{ task_file }}'), null);

// 3. 文件名校验与默认前缀/后缀补全测试
assert.deepEqual(
  normalizeRelativeFileName('install', { defaultPrefix: 'tasks/', defaultExtension: '.yml', allowedExtensions: ['.yml', '.yaml'] }),
  { path: 'tasks/install.yml' },
);
assert.deepEqual(
  normalizeRelativeFileName('install.yaml', { defaultPrefix: 'tasks/', defaultExtension: '.yml', allowedExtensions: ['.yml', '.yaml'] }),
  { path: 'tasks/install.yaml' },
);
assert.deepEqual(
  normalizeRelativeFileName('tasks/sub/setup', { defaultPrefix: 'tasks/', defaultExtension: '.yml', allowedExtensions: ['.yml', '.yaml'] }),
  { path: 'tasks/sub/setup.yml' },
);
assert.deepEqual(
  normalizeRelativeFileName('fixtures/included.yml', { defaultPrefix: 'tasks/', defaultExtension: '.yml', allowedExtensions: ['.yml', '.yaml'] }),
  { path: 'fixtures/included.yml' },
);
assert.deepEqual(
  normalizeRelativeFileName('nginx.conf', { defaultExtension: '.j2' }),
  { path: 'nginx.conf' },
);
assert.deepEqual(
  normalizeRelativeFileName('app_config', { defaultExtension: '.j2' }),
  { path: 'app_config.j2' },
);
assert.equal(normalizeRelativeFileName('   ', { defaultExtension: '.yml' }).error, 'empty');
assert.equal(normalizeRelativeFileName('/etc/passwd', { defaultExtension: '.yml' }).error, 'absolute');
assert.equal(normalizeRelativeFileName('../secret.yml', { defaultExtension: '.yml' }).error, 'traversal');
assert.equal(normalizeRelativeFileName('tasks/', { defaultExtension: '.yml' }).error, 'trailingSlash');
assert.equal(normalizeRelativeFileName('bad?.yml', { defaultExtension: '.yml' }).error, 'invalidChars');
assert.equal(
  normalizeRelativeFileName('notes.txt', { defaultExtension: '.yml', allowedExtensions: ['.yml', '.yaml'] }).error,
  'invalidExtension',
);

// 4. 入口文件保护校验
assert.equal(isProtectedRoleEntryFile('tasks', 'main.yml'), true);
assert.equal(isProtectedRoleEntryFile('tasks', 'main.yaml'), true);
assert.equal(isProtectedRoleEntryFile('tasks', 'install.yml'), false);
assert.equal(isProtectedRoleEntryFile('templates', 'main.j2'), true);
assert.equal(isProtectedRoleEntryFile('templates', 'nginx.conf.j2', false), false);

// 5. 桌面 WKWebView 中的确认流程必须使用应用内弹窗。
const ts = require('typescript');
const dialogs = new Set(['alert', 'confirm', 'prompt']);
for (const file of readdirSync(path.join(frontendDir, 'src'), { recursive: true })) {
  if (!/\.tsx?$/.test(file)) continue;
  const rel = path.join('src', file);
  const raw = readFileSync(path.join(frontendDir, rel), 'utf8');
  const source = ts.createSourceFile(rel, raw, ts.ScriptTarget.Latest);
  function check(node) {
    if (ts.isCallExpression(node)) {
      const callee = node.expression;
      const name = ts.isIdentifier(callee) ? callee.text :
        ts.isPropertyAccessExpression(callee) && ['window', 'globalThis'].includes(callee.expression.getText(source))
          ? callee.name.text : undefined;
      if (dialogs.has(name)) {
        const { line } = source.getLineAndCharacterOfPosition(node.getStart(source));
        assert.fail(`${rel}:${line + 1} must not call ${name}()`);
      }
    }
    ts.forEachChild(node, check);
  }
  check(source);
}

// 6. SSR 验证 FileSwitchBar / ProjectTaskFileEditor / extractIncludeTaskPaths
const bundle = await esbuild.build({
  stdin: {
    contents: `
      export { I18nProvider } from './src/i18n/index.tsx';
      export { ToastProvider } from './src/components/common/Toast.tsx';
      export { FileSwitchBar } from './src/components/Project/FileSwitchBar.tsx';
      export { ProjectTaskFileEditor, extractIncludeTaskPaths, pinsUsedInTasks, filterPinsUsedInTaskYaml } from './src/components/Project/ProjectTaskFileEditor.tsx';
      export { useProjectTaskFiles } from './src/components/Project/useProjectTaskFiles.ts';
    `,
    resolveDir: frontendDir,
    loader: 'tsx',
  },
  bundle: true,
  write: false,
  format: 'cjs',
  platform: 'node',
  external: ['react', 'react-dom', 'react-dom/server', 'js-yaml'],
  plugins: [{
    name: 'stub-css',
    setup(build) {
      build.onResolve({ filter: /\.css$/ }, args => ({ path: args.path, namespace: 'stub-css' }));
      build.onLoad({ filter: /.*/, namespace: 'stub-css' }, () => ({ contents: '' }));
    },
  }],
});
const mod = { exports: {} };
new Function('exports', 'require', 'module', bundle.outputFiles[0].text)(mod.exports, require, mod);
const { I18nProvider, ToastProvider, FileSwitchBar, ProjectTaskFileEditor, extractIncludeTaskPaths, pinsUsedInTasks, filterPinsUsedInTaskYaml, useProjectTaskFiles } = mod.exports;

const blockTask = normalizeTask({
  name: 'Outer Block',
  block: [
    { name: 'Include core', type: 'include_tasks', args: { file: 'tasks/core.yml' } },
    { name: 'Dynamic', type: 'include_tasks', args: { file: '{{ env }}.yml' } },
  ],
  rescue: [{ name: 'Recover', type: 'include_tasks', args: { file: '../fixtures/recover.yml' } }],
});
assert.deepEqual(extractIncludeTaskPaths(blockTask), ['tasks/core.yml', '../fixtures/recover.yml']);

const storage = { getItem: () => 'zh', setItem: () => {} };
globalThis.localStorage = storage;
globalThis.window = { localStorage: storage };

const switchHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(FileSwitchBar, {
      items: [
        { id: '__playbook__', label: '主剧本 (playbook.yml)', path: 'playbook.yml', isEntry: true, dirty: false },
        { id: 'tasks/core.yml', label: 'tasks/core.yml', path: 'tasks/core.yml', dirty: true },
        { id: 'fixtures/missing.yml', label: 'fixtures/missing.yml', path: 'fixtures/missing.yml', missing: true, referenced: true },
      ],
      activeId: 'tasks/core.yml',
      onSelect: () => {},
      onCreateFile: async () => {},
      onRenameFile: async () => {},
      onDeleteFile: async () => {},
      defaultPrefix: 'tasks/',
      defaultExtension: '.yml',
      createButtonLabel: '新建任务文件',
    }),
  ),
);
assert.match(switchHtml, /tasks\/core\.yml/);
assert.match(switchHtml, /有未保存改动/);
assert.match(switchHtml, /当前文件操作/);
assert.doesNotMatch(switchHtml, /fixtures\/missing\.yml|重命名/);

let fileItems;
function ProjectFilesHarness() {
  ({ projectFileSwitchItems: fileItems } = useProjectTaskFiles({
    projectId: 1,
    projectTaskFiles: [
      { path: 'fixtures/missing.yml', source: 'referenced', exists: false },
      { path: 'tasks/z.yml', source: 'tasks_dir', exists: true },
      { path: 'tasks/a.yml', source: 'tasks_dir', exists: true },
    ],
    loadProjectTaskFiles: async () => [], inOverview: false, onOpenEditor: () => {},
    isYamlDirty: true, discardYamlDraft: () => {}, requestConfirm: async () => false,
  }));
  return null;
}
renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(ToastProvider, null, React.createElement(ProjectFilesHarness)),
));
assert.deepEqual(fileItems.map(file => file.path), ['playbook.yml', 'tasks/a.yml', 'tasks/z.yml', 'fixtures/missing.yml']);
assert.equal(fileItems[0].dirty, true);
assert.equal(fileItems[1].canRename, true);
assert.equal(fileItems[3].referenced, true);
assert.equal(fileItems[3].missing, true);
assert.equal(fileItems[3].canDelete, false);

const compactHtml = renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(FileSwitchBar, {
    items: fileItems, activeId: '__playbook__',
    defaultExtension: '.yml', onSelect: () => {}, onCreateFile: () => {},
    onRenameFile: () => {}, onDeleteFile: () => {},
  }),
));
assert.match(compactHtml, /aria-expanded="false"[^>]*><code[^>]*>playbook\.yml<\/code>/);
assert.doesNotMatch(compactHtml, /tasks\/z\.yml|fixtures\/missing\.yml|当前文件操作/);

for (const [section, filename] of [['tasks', 'main.yml'], ['vars', 'main.yml'], ['handlers', 'main.yml'], ['templates', 'main.j2']]) {
  const html = renderToStaticMarkup(React.createElement(I18nProvider, null,
    React.createElement(FileSwitchBar, {
      items: [
        { id: filename, path: filename, label: filename, title: `${section}/${filename}`, isEntry: true },
        { id: 'nested/helper.yml', path: 'nested/helper.yml', label: 'nested/helper.yml' },
      ],
      activeId: filename, defaultExtension: section === 'templates' ? '.j2' : '.yml',
      protectedEntryHint: 'Protected role entry', onSelect: () => {}, onCreateFile: () => {},
      onRenameFile: () => {}, onDeleteFile: () => {},
    }),
  ));
  assert.ok(html.includes(`${section}/${filename}`));
  assert.match(html, /Protected role entry/);
  assert.doesNotMatch(html, /nested\/helper\.yml|当前文件操作/);
}

const editorHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(
      ToastProvider,
      null,
      React.createElement(ProjectTaskFileEditor, {
        filePath: 'tasks/core.yml',
        content: '- name: Include sub\n  when: false\n  type: include_tasks\n  args:\n    file: ../fixtures/included.yml\n',
        savedContent: '- name: Include sub\n  when: false\n  type: include_tasks\n  args:\n    file: ../fixtures/included.yml\n',
        mode: 'visual',
        onModeChange: () => {},
        onDraftChange: () => {},
        onSave: async () => true,
        onDiscard: () => {},
        onJumpIncludeTask: () => {},
        projectPlugins: [],
        pluginVersions: {},
        saving: false,
        loading: false,
      }),
    ),
  ),
);
assert.match(editorHtml, /tasks\/core\.yml/);
assert.match(editorHtml, /\.\.\/fixtures\/included\.yml/);

assert.match(editorHtml, /class="task-condition-button"[^>]*when: false/);

// 7. 验证任务文件插件版本钉选提取与过滤（含 block/rescue/always/compensate 嵌套与删除过滤）
const sampleChoices = {
  'acme/top': 'sha-top',
  'acme/block': 'sha-block',
  'acme/rescue': 'sha-rescue',
  'acme/always': 'sha-always',
  'acme/comp': 'sha-comp',
  'acme/deleted': 'sha-deleted',
};
const nestedTaskItems = [
  { id: 't1', name: 'Top', type: 'acme/top', action_args: {} },
  {
    id: 't2',
    name: 'Block',
    type: 'block',
    action_args: {},
    rawTask: {
      block: [{ type: 'acme/block' }],
      rescue: [{ type: 'acme/rescue' }],
      always: [{ type: 'acme/always' }],
      compensate: [{ type: 'acme/comp' }],
    },
  },
];
assert.deepEqual(pinsUsedInTasks(nestedTaskItems, sampleChoices), {
  'acme/top': 'sha-top',
  'acme/block': 'sha-block',
  'acme/rescue': 'sha-rescue',
  'acme/always': 'sha-always',
  'acme/comp': 'sha-comp',
});
const filteredYaml = `
- name: Keep compensate only
  type: block
  block:
    - type: debug
  compensate:
    - type: acme/comp
`;
assert.deepEqual(filterPinsUsedInTaskYaml(filteredYaml, sampleChoices), {
  'acme/comp': 'sha-comp',
});
assert.deepEqual(filterPinsUsedInTaskYaml('- broken: [', sampleChoices), {});

// 验证 draftPins 回显对应版本定义名称
const pinnedEditorHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(
      ToastProvider,
      null,
      React.createElement(ProjectTaskFileEditor, {
        filePath: 'tasks/pinned.yml',
        content: '- name: Check\n  type: acme/health\n  args: {entries: [{opaque: HIDDEN_SENTINEL}]}\n',
        savedContent: '- name: Check\n  type: acme/health\n',
        draftPins: { 'acme/health': 'sha-v1' },
        mode: 'visual',
        onModeChange: () => {},
        onDraftChange: () => {},
        onSave: async () => true,
        onDiscard: () => {},
        onJumpIncludeTask: () => {},
        projectPlugins: [],
        pluginVersions: {
          'acme/health': [
            { type: 'acme/health', name: 'Health v2', category: 'ops', icon: '🩺', sha256: 'sha-v2', fields: [] },
            { type: 'acme/health', name: 'Health v1', category: 'ops', icon: '🩺', sha256: 'sha-v1', args: [],
              schema: {properties:{entries:{type:'array', items:{type:'object',properties:{opaque:{type:'string','x-sensitive':true}}}}}} },
          ],
        },
        saving: false,
        loading: false,
      }),
    ),
  ),
);
assert.match(pinnedEditorHtml, /Health v1/);
assert.doesNotMatch(pinnedEditorHtml, /HIDDEN_SENTINEL/);
assert.match(pinnedEditorHtml, /••••/);

delete globalThis.window;
delete globalThis.localStorage;
console.log('Multi-file path resolution, filename normalization, and UI component tests passed.');
