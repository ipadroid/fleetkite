import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  PROJECT_EDIT_CONFLICT,
  formatRoleFilesForConflict,
  isProjectEditConflict,
  roleFilesEqual,
} from './src/components/Project/projectEditConflict.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

// 1. Conflict detection and role-file diff helpers.
assert.equal(PROJECT_EDIT_CONFLICT, 'PROJECT_EDIT_CONFLICT');
assert.equal(isProjectEditConflict('PROJECT_EDIT_CONFLICT: project config changed'), true);
assert.equal(isProjectEditConflict(new Error('save failed: PROJECT_EDIT_CONFLICT')), true);
assert.equal(isProjectEditConflict({ message: 'PROJECT_EDIT_CONFLICT' }), true);
assert.equal(isProjectEditConflict({ code: 'PROJECT_EDIT_CONFLICT' }), true);
assert.equal(isProjectEditConflict('permission denied'), false);
assert.equal(isProjectEditConflict(new Error('network down')), false);
assert.equal(isProjectEditConflict(null), false);
assert.equal(isProjectEditConflict(undefined), false);

const roleFiles = {
  tasks_content: '- name: A\n  type: debug\n',
  vars_content: 'port: 8080\n',
  handlers_content: '',
  templates_content: '{{ port }}',
};
assert.equal(roleFilesEqual(roleFiles, { ...roleFiles }), true);
assert.equal(roleFilesEqual(roleFiles, { ...roleFiles, vars_content: 'port: 9090\n' }), false);
assert.equal(roleFilesEqual({ ...roleFiles, handlers_content: null }, { ...roleFiles, handlers_content: '' }), true);
const formattedRoleDiff = formatRoleFilesForConflict(roleFiles);
for (const header of ['--- tasks/main.yml ---', '--- vars/main.yml ---', '--- handlers/main.yml ---', '--- templates/main.j2 ---']) {
  assert.ok(formattedRoleDiff.includes(header), 'role conflict view must label ' + header);
}
assert.ok(formattedRoleDiff.includes('port: 8080'));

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

// 2. API bridge forwards optimistic-concurrency arguments and preserves legacy APIs/validation.
const { api, checkMessage } = await loadBundle(`
  export { checkMessage } from './src/services/checkMessage.ts';
  export { api } from './src/services/api.ts';
`);

const calls = [];
const app = {
  ValidateDesktopDraft: async (kind, source) => { calls.push(['ValidateDesktopDraft', kind, source]); },
  UpdateProjectIfCurrent: async (...args) => { calls.push(['UpdateProjectIfCurrent', ...args]); },
  UpdateProject: async (...args) => { calls.push(['UpdateProject', ...args]); },
  UpdateProjectWithPluginPins: async (...args) => { calls.push(['UpdateProjectWithPluginPins', ...args]); },
  SaveProjectTaskFileIfCurrent: async (...args) => { calls.push(['SaveProjectTaskFileIfCurrent', ...args]); },
  SaveProjectTaskFile: async (...args) => { calls.push(['SaveProjectTaskFile', ...args]); },
  SaveProjectTaskFileWithPluginPins: async (...args) => { calls.push(['SaveProjectTaskFileWithPluginPins', ...args]); },
  SaveProjectRoleChanges: async (...args) => calls.push(['private-batch', ...args]),
  SavePublicRoleChanges: async (...args) => calls.push(['public-batch', ...args]),
  SaveProjectRoleIfCurrent: async (...args) => { calls.push(['SaveProjectRoleIfCurrent', ...args]); },
  SaveProjectRole: async (...args) => { calls.push(['SaveProjectRole', ...args]); },
};
const storage = { getItem: () => 'zh', setItem: () => {} };
globalThis.localStorage = storage;
globalThis.window = { localStorage: storage, go: { main: { App: app } } };

const project = { id: 7, name: 'Demo', config: 'plays: []', inventory_id: 2 };
const choices = { 'acme/health': 'sha-v1' };
calls.length = 0;
await api.projects.updateIfCurrent(7, project, choices, 'plays: []\n# base');
assert.deepEqual(calls, [
  ['ValidateDesktopDraft', 'playbook', project.config],
  ['UpdateProjectIfCurrent', 7, project, choices, 'plays: []\n# base'],
]);

calls.length = 0;
await api.projects.saveTaskFileIfCurrent(7, 'tasks/core.yml', '- name: Check', choices, '- name: Old');
assert.deepEqual(calls, [
  ['SaveProjectTaskFileIfCurrent', 7, 'tasks/core.yml', '- name: Check', choices, '- name: Old'],
]);

const changes = [{ section: 'tasks', path: 'part.yml', base: '[]', missing: false, content: '- type: debug' }];
calls.length = 0;
await api.roles.saveRoleChanges(0, 7, 'web', changes);
await api.roles.saveRoleChanges(9, undefined, 'web', changes);
assert.deepEqual(calls, [['private-batch', 7, 'web', changes], ['public-batch', 9, changes]]);

const newRoleFiles = { ...roleFiles, vars_content: 'port: 9090\n' };
calls.length = 0;
await api.roles.saveProjectRoleIfCurrent(7, 'web', newRoleFiles, roleFiles);
assert.deepEqual(calls, [
  ['SaveProjectRoleIfCurrent', 7, 'web', newRoleFiles, roleFiles],
]);

// Draft validation still blocks invalid playbook saves before hitting the backend.
calls.length = 0;
app.ValidateDesktopDraft = async (kind, source) => {
  calls.push(['ValidateDesktopDraft', kind, source]);
  throw new Error('invalid playbook draft');
};
await assert.rejects(
  () => api.projects.updateIfCurrent(7, { ...project, config: 'plays: [' }, choices, 'plays: []'),
  /invalid playbook draft/,
);
assert.deepEqual(calls, [['ValidateDesktopDraft', 'playbook', 'plays: [']]);
const syntaxMessage = 'invalid CEL syntax at line 1, column 18; use == for equality';
const field = 'plays[0].tasks[0].when';
app.ValidateDesktopDraft = async () => { throw field + ': ' + syntaxMessage; };
await assert.rejects(() => api.projects.updateIfCurrent(7, project, choices, 'plays: []'), error =>
  error.message.includes(field) && error.message.includes('第18列') && error.message.includes('=='));
assert.equal(calls.length, 1, 'invalid conditions must not reach the write bridge');
assert.match(checkMessage(syntaxMessage, true), /第18列.*==/);
assert.equal(checkMessage(syntaxMessage, false), syntaxMessage);
assert.doesNotMatch(checkMessage('invalid CEL syntax at line 2, column 4', true), /==/);
assert.match(checkMessage('invalid CEL syntax at line 1, column 4; use variable names directly in CEL', true), /直接填写变量名/);
storage.getItem = () => 'en';
await assert.rejects(() => api.projects.validateDraft('task', ''), err => err === field + ': ' + syntaxMessage);
storage.getItem = () => 'zh';
app.ValidateDesktopDraft = async (kind, source) => { calls.push(['ValidateDesktopDraft', kind, source]); };

// Legacy interfaces remain available and behavior-compatible.
calls.length = 0;
await api.projects.updateProject(7, { config: 'plays: []' });
await api.projects.updateWithPluginPins(7, { config: 'plays: []' }, choices);
await api.projects.saveTaskFile(7, 'tasks/new.yml', 'template', true);
await api.projects.saveTaskFileWithPluginPins(7, 'tasks/core.yml', 'content', false, choices);
await api.roles.saveProjectRole(7, 'web', true, roleFiles);
assert.deepEqual(calls, [
  ['ValidateDesktopDraft', 'playbook', 'plays: []'],
  ['UpdateProject', 7, { config: 'plays: []' }],
  ['ValidateDesktopDraft', 'playbook', 'plays: []'],
  ['UpdateProjectWithPluginPins', 7, { config: 'plays: []' }, choices],
  ['SaveProjectTaskFile', 7, 'tasks/new.yml', 'template', true],
  ['SaveProjectTaskFileWithPluginPins', 7, 'tasks/core.yml', 'content', false, choices],
  ['SaveProjectRole', 7, 'web', true, roleFiles],
]);

// Missing current-desktop bindings fail loudly instead of falling back to unsafe writes.
const missingApp = { ...app };
delete missingApp.UpdateProjectIfCurrent;
delete missingApp.SaveProjectTaskFileIfCurrent;
delete missingApp.SaveProjectRoleIfCurrent;
globalThis.window = { localStorage: storage, go: { main: { App: missingApp } } };
await assert.rejects(() => api.projects.updateIfCurrent(7, project, {}, ''), /current desktop backend/);
await assert.rejects(() => api.projects.saveTaskFileIfCurrent(7, 'tasks/a.yml', '', {}, ''), /current desktop backend/);
await assert.rejects(() => api.roles.saveProjectRoleIfCurrent(7, 'web', roleFiles, roleFiles), /current desktop backend/);
globalThis.window = { localStorage: storage, go: { main: { App: app } } };

// 3. Conflict dialog renders bilingual prompt, current/draft panes and explicit actions.
const { I18nProvider, ProjectEditConflictDialog } = await loadBundle(`
  export { I18nProvider } from './src/i18n/index.tsx';
  export { ProjectEditConflictDialog } from './src/components/Project/ProjectEditConflictDialog.tsx';
`);

for (const [lang, expected] of [
  ['zh', ['保存冲突：当前内容已变化', '当前内容', '你的草稿', '重新加载当前内容', '覆盖并保存…', '正在编辑：playbook.yml']],
  ['en', ['Save conflict: content changed', 'Current content', 'Your draft', 'Reload current content', 'Overwrite and save…', 'Editing: playbook.yml']],
]) {
  const langStorage = { getItem: () => lang, setItem: () => {} };
  globalThis.localStorage = langStorage;
  globalThis.window = { localStorage: langStorage };
  const html = renderToStaticMarkup(
    React.createElement(
      I18nProvider,
      null,
      React.createElement(ProjectEditConflictDialog, {
        open: true,
        resourceLabel: 'playbook.yml',
        currentContent: 'CURRENT_SERVER_CONTENT',
        draftContent: 'LOCAL_DRAFT_CONTENT',
        busy: false,
        onReload: () => {},
        onOverwrite: () => {},
        onClose: () => {},
      }),
    ),
  );
  for (const text of expected) {
    assert.ok(html.includes(text), `Expected "${text}" in ${lang} conflict dialog`);
  }
  assert.ok(html.includes('CURRENT_SERVER_CONTENT'), 'dialog must show current server content');
  assert.ok(html.includes('LOCAL_DRAFT_CONTENT'), 'dialog must show local draft content');
  assert.ok(html.includes('<button'), 'dialog must render action buttons');
  assert.equal(html.includes('确认覆盖并保存') || html.includes('Confirm overwrite and save'), false,
    'overwrite must require an explicit second confirmation step');
}

const closedHtml = renderToStaticMarkup(
  React.createElement(I18nProvider, null, React.createElement(ProjectEditConflictDialog, {
    open: false, resourceLabel: 'x', currentContent: 'a', draftContent: 'b',
    onReload: () => {}, onOverwrite: () => {}, onClose: () => {},
  })),
);
assert.equal(closedHtml, '');

// 4. Editor hooks/role editor keep the first-edit baseline and use the new bindings.
const playbookSource = readFileSync(path.join(frontendDir, 'src/components/Project/useProjectPlaybook.ts'), 'utf8');
assert.match(playbookSource, /updateIfCurrent\(project\.id, updated, pinsToSave, baseConfig\)/);
assert.match(playbookSource, /baseConfig: existing\?\.baseConfig \?\? savedConfig/);
assert.doesNotMatch(playbookSource, /draftState\?\.baseConfig === savedConfig/, 'project refresh must not drop the draft or baseline');
assert.match(playbookSource, /updateIfCurrent\(latest\.id, updated, pinsToSave, latestConfig\)/);
assert.match(playbookSource, /reloadEditConflict/);
assert.match(playbookSource, /dismissEditConflict/);

const taskFilesSource = readFileSync(path.join(frontendDir, 'src/components/Project/useProjectTaskFiles.ts'), 'utf8');
assert.match(taskFilesSource, /const baseContent = taskFileSavedContent;/);
assert.match(taskFilesSource, /saveTaskFileIfCurrent\(projectId, path, content, pinsToSave, baseContent\)/);
assert.match(taskFilesSource, /saveTaskFileIfCurrent\(projectId, path, content, pinsToSave, latest\)/);
assert.match(taskFilesSource, /saveTaskFile\(id, path, DEFAULT_PROJECT_TASK_FILE_TEMPLATE, true\)/, 'task file creation mode must stay unchanged');

const rolesSource = readFileSync(path.join(frontendDir, 'src/pages/Roles.tsx'), 'utf8');
assert.match(rolesSource, /saveProjectRoleIfCurrent\(role\.projectId, role\.name, files, baseFiles\)/);
assert.match(rolesSource, /saveProjectRoleIfCurrent\(role\.projectId!, role\.name, files, latest\)/);
assert.match(rolesSource, /saveProjectRole\(project, name, true, files\)/, 'role creation mode must stay unchanged');
assert.match(rolesSource, /<ProjectEditConflictDialog/);
assert.match(rolesSource, /formatRoleFilesForConflict/);

delete globalThis.window;
delete globalThis.localStorage;
console.log('Project edit conflict, API bridge, dialog and baseline regression tests passed.');
