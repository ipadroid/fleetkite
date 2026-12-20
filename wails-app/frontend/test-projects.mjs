import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import path from 'node:path';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { filterProjects, nextSelectedProjectIdAfterDelete, removeDeletedProject } from './src/pages/projectList.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

const sampleProjects = [
  { id: 1, name: 'test1', config: 'plays: []', inventory_id: 0 },
  { id: 2, name: 'Deploy Web', config: 'plays: []', inventory_id: 0 },
  { id: 3, name: 'Plugin-Smoke', config: 'plays: []', inventory_id: 0 },
];

// 1. 实时搜索过滤与清空恢复
assert.deepEqual(filterProjects(sampleProjects, '', 'all').map(p => p.id), [1, 2, 3]);
assert.deepEqual(filterProjects(sampleProjects, '   ', 'all').map(p => p.id), [1, 2, 3]);
assert.deepEqual(filterProjects(sampleProjects, 'web', 'all').map(p => p.id), [2]);
assert.deepEqual(filterProjects(sampleProjects, '  TEST1  ', 'all').map(p => p.id), [1]);
const activity = new Map([[2, { pinned: true, last_status: 'failed', schedule_count: 2 }]]);
assert.deepEqual(filterProjects(sampleProjects, '', 'all', activity).map(p => p.id), [2, 1, 3]);
assert.deepEqual(filterProjects(sampleProjects, 'web', 'pinned', activity).map(p => p.id), [2]);
assert.deepEqual(filterProjects(sampleProjects, 'plugin', 'all').map(p => p.id), [3]);
assert.deepEqual(filterProjects(sampleProjects, 'missing', 'all'), []);
assert.deepEqual(filterProjects(sampleProjects, '', 'pinned').map(p => p.id), []);

// 2. 删除项目后的列表与选中项更新
const afterDeleteFirst = removeDeletedProject(sampleProjects, 1);
assert.deepEqual(afterDeleteFirst.map(p => p.id), [2, 3]);
assert.equal(nextSelectedProjectIdAfterDelete(afterDeleteFirst, 1, 1), 2);
assert.equal(nextSelectedProjectIdAfterDelete(afterDeleteFirst, 3, 1), 3);
assert.equal(nextSelectedProjectIdAfterDelete([], 1, 1), null);
console.log('Project search filtering and delete selection state tests passed.');

// 3. 验证 PlaybookWizard 取消按钮与 Projects 确认弹窗真实组件渲染及源码约束
async function loadUiBundle() {
  const result = await esbuild.build({
    stdin: {
      contents: `
        export { I18nProvider } from './src/i18n/index.tsx';
        export { ToastProvider } from './src/components/common/Toast.tsx';
        export { PlaybookWizard } from './src/pages/PlaybookWizard.tsx';
        export { ProjectCheckDialog, ProjectCheckResults } from './src/components/Project/ProjectCheckDialog.tsx';
        export { Projects } from './src/pages/Projects.tsx';
        export { checkBadge } from './src/components/Project/useProjectActivity.ts';
        export { ProjectList } from './src/components/Project/ProjectList.tsx';
        export { addProjectTags } from './src/components/Project/ProjectRunTagPicker.tsx';
        export { ProjectRunDialog, buildProjectRunOptions } from './src/components/Project/ProjectRunDialog.tsx';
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
    plugins: [{
      name: 'stub-css',
      setup(build) {
        build.onResolve({ filter: /\.css$/ }, args => ({ path: args.path, namespace: 'stub-css' }));
        build.onLoad({ filter: /.*/, namespace: 'stub-css' }, () => ({ contents: '' }));
      },
    }],
  });
  const mod = { exports: {} };
  const fn = new Function('exports', 'require', 'module', result.outputFiles[0].text);
  fn(mod.exports, require, mod);
  return mod.exports;
}

const storage = { getItem: () => null, setItem: () => {} };
globalThis.localStorage = storage;
globalThis.window = {
  localStorage: storage,
};

const { checkBadge, I18nProvider, ToastProvider, PlaybookWizard, ProjectCheckDialog, ProjectCheckResults, Projects, ProjectList, ProjectRunDialog, buildProjectRunOptions, addProjectTags } = await loadUiBundle();

const wizardHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(ToastProvider, null, React.createElement(PlaybookWizard, { onDone: () => {}, onCancel: () => {} })),
  ),
);
assert.match(wizardHtml, />取消</, 'PlaybookWizard must render the Cancel button');

const projectsHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(ToastProvider, null, React.createElement(Projects, { onNavigate: () => {} })),
  ),
);
assert.match(projectsHtml, /aria-label="搜索剧本"/, 'Projects must render the accessible search input');

const listHtml = renderToStaticMarkup(
  React.createElement(I18nProvider, null, React.createElement(ProjectList, {
    projects: [sampleProjects[0], {
      ...sampleProjects[1], config: 'plays: [{tasks: [{type: debug}]}, {tasks: [{type: debug}, {type: debug}]}]',
    }],
    searchQuery: 'web', activity, categoryFilter: 'pinned', selectedProjectId: 2, listCollapsed: false,
    loading: false, importing: false, importDisabled: false,
    setSearchQuery: () => {}, setCategoryFilter: () => {}, toggleList: () => {},
    onSelect: () => {}, onCreate: () => {}, onImport: () => {},
  })),
);
assert.match(listHtml, /Deploy Web/);
assert.doesNotMatch(listHtml, /test1/);
assert.match(listHtml, /2 Plays/);
assert.match(listHtml, />3 [^<]+</, 'the selected project shows the task count across both Plays');

assert.match(listHtml, /data-status="failed"/);
assert.match(listHtml, /最近执行 · 失败/);
assert.match(listHtml, /查看定时任务（2）/);
assert.match(listHtml, /复制项目/);
assert.match(listHtml, /取消固定/);
assert.doesNotMatch(listHtml, /已就绪|📜/);
for (const [severity, expected] of [['error', 'failed'], ['warning', 'warning'], ['deferred', 'warning']]) {
  assert.equal(checkBadge({ issues: [{ severity }] }, false, false)[0], expected);
}
assert.equal(checkBadge({ issues: [] }, false, false)[0], 'success');
assert.equal(checkBadge({ issues: [] }, true, true)[0], 'dirty');
assert.equal(checkBadge(undefined, false, true)[0], 'running');
assert.equal(checkBadge(null, false, true)[0], 'failed');
const projectsSource = readFileSync(path.join(frontendDir, 'src/pages/Projects.tsx'), 'utf8');
assert.equal(
  projectsSource.includes('确定要删除该剧本项目吗'),
  false,
  'Projects delete flow must use in-app confirmation modal instead of window.confirm',
);
assert.match(projectsSource, /confirmDeleteProject/, 'Projects must wire confirmDeleteProject handler');

for (const checkMode of [false, true]) {
  const dialog = renderToStaticMarkup(
    React.createElement(I18nProvider, null,
      React.createElement(ToastProvider, null,
        React.createElement(ProjectRunDialog, {
          project: sampleProjects[1], checkMode, onClose: () => {}, onSubmitted: () => {},
        }),
      ),
    ),
  );
  assert.match(dialog, /<h2[^>]*><span>目标项目<\/span>Deploy Web<\/h2>/);
  assert.doesNotMatch(dialog, /启动任务执行|指定标签 \(Tags\)|\(Limit\)/);
  assert.match(dialog, /默认任务超时.*指定标签.*跳过标签.*限制主机目标/);
  assert.match(dialog, /rows="2"/);
  assert.match(dialog, checkMode ? />开始预检</ : />立即执行</);
  const boxes = dialog.match(/<input type="checkbox"[^>]*>/g);
  assert.equal(boxes.length, 2);
  assert.equal(boxes[0].includes('checked=""'), checkMode, 'Check mode must match the launch entry');
  assert.match(boxes[1], /checked=""/, 'Diff mode must default to enabled');
}

const emptyTags = { include: [], skip: [] };
assert.deepEqual(buildProjectRunOptions({ concurrency: '', check_mode: false, diff_mode: true }, emptyTags), {
  concurrency: 0, check_mode: false, diff_mode: true, tags: '', skip_tags: '',
});
const includeTags = addProjectTags(emptyTags, 'include', 'deploy, restart, deploy');
const selectedTags = addProjectTags(includeTags, 'skip', 'always, deploy, cleanup');
assert.deepEqual(selectedTags, { include: ['deploy', 'restart'], skip: ['always', 'cleanup'] });
assert.deepEqual(addProjectTags(selectedTags, 'include', 'cleanup'), selectedTags);

const typedOptions = {
  check_mode: true, diff_mode: false, concurrency: '3', limit: '2001:db8::1,web:!canary',
  task_timeout: ' 90s ', extra_vars: 'release: staging\nreplicas: 3\n',
};
assert.deepEqual(buildProjectRunOptions(typedOptions, selectedTags), {
  ...typedOptions, concurrency: 3, tags: 'deploy,restart', skip_tags: 'always,cleanup',
});
assert.equal(buildProjectRunOptions(typedOptions, { ...selectedTags, skip: ['always', 'deploy'] }).skip_tags, 'always');

const checkReport = issues => renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(ProjectCheckResults, { report: { checked: 3, issues } })));
assert.match(checkReport([]), /未发现静态问题/);
const mixed = checkReport(['warning', 'deferred', 'error'].map(severity => ({
  location: 'tasks/test.yml:tasks[2]', message: '<test>', severity,
})));
assert.match(mixed, /阻断问题.*需复核.*运行时确认/);
assert.match(mixed, /tasks\/test.yml:tasks\[2\]/);
assert.match(mixed, /&lt;test&gt;/);
assert.doesNotMatch(mixed, /未发现静态问题/);

const emptyCheck = checkReport([]);
assert.match(emptyCheck, /role="status"/, 'empty preflight result exposes a status message');
assert.match(emptyCheck, /检查了 3 个静态任务/);
assert.match(emptyCheck, /阻断问题[\s\S]*?需复核[\s\S]*?运行时确认/, 'overview lists severity counts in order');
assert.match(emptyCheck, /data-zero="true"/, 'zero severity counts are de-emphasized');
assert.doesNotMatch(emptyCheck, /project-check-issues/, 'empty preflight result renders no issue list');
assert.doesNotMatch(mixed, /data-zero="true"/, 'non-zero severity counts are emphasized');

const localizedCheck = checkReport([{
  location: 'tasks/very/long/directory/playbook.yml:plays[1].tasks[12]',
  message: 'tasks/a.yml: No static tasks found.',
  severity: 'error',
}]);
assert.match(localizedCheck, /tasks\/very\/long\/directory\/playbook\.yml:plays\[1\]\.tasks\[12\]/);
assert.match(localizedCheck, /tasks\/a\.yml: 未找到静态任务。/);
assert.doesNotMatch(localizedCheck, /未发现静态问题/);

const checkDialogHtml = renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(ProjectCheckDialog, { project: sampleProjects[1], onClose: () => {} })));
assert.match(checkDialogHtml, /<dialog[^>]*class="project-check-dialog"/);
assert.match(checkDialogHtml, /剧本体检/);
assert.match(checkDialogHtml, /Deploy Web/);
assert.match(checkDialogHtml, /仅检查已保存的项目/);
assert.match(checkDialogHtml, /加载中/);
assert.match(checkDialogHtml, /aria-label="关闭"/);
assert.match(checkDialogHtml, />关闭</);
assert.doesNotMatch(checkDialogHtml, /inventory-dialog|inventory-host-dialog/);

const enStorage = { ...storage, getItem: key => key === 'fleetkite.language' ? 'en' : null };
globalThis.localStorage = enStorage;
globalThis.window = { localStorage: enStorage };
const englishEmpty = renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(ProjectCheckResults, { report: { checked: 2, issues: [] } })));
assert.match(englishEmpty, /Checked 2 static tasks/);
assert.match(englishEmpty, /No static issues found/);
assert.match(englishEmpty, /Errors[\s\S]*?Warnings[\s\S]*?Deferred/);
const englishMixed = renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(ProjectCheckResults, { report: { checked: 1, issues: [{ location: 'a.yml', message: 'Invalid project configuration.', severity: 'warning' }] } })));
assert.match(englishMixed, /Invalid project configuration\./);
const englishDialog = renderToStaticMarkup(React.createElement(I18nProvider, null,
  React.createElement(ProjectCheckDialog, { project: sampleProjects[1], onClose: () => {} })));
assert.match(englishDialog, /Playbook preflight/);
assert.match(englishDialog, /Checks the saved project only/);
globalThis.localStorage = storage;
globalThis.window = { localStorage: storage };

const checkSource = readFileSync(path.join(frontendDir, 'src/components/Project/ProjectCheckDialog.tsx'), 'utf8');
const checkCss = readFileSync(path.join(frontendDir, 'src/components/Project/ProjectCheckDialog.css'), 'utf8');
assert.match(checkSource, /import '\.\/ProjectCheckDialog\.css'/);
assert.doesNotMatch(checkSource, /inventory-dialog|inventory-host-dialog/);
assert.doesNotMatch(checkSource, /\bstyle=/, 'preflight dialog must not use inline styles');
assert.doesNotMatch(checkSource, /#[0-9a-fA-F]{3,8}\b/, 'preflight dialog must not hardcode colors');
assert.doesNotMatch(checkCss, /inventory-|#[0-9a-fA-F]{3,8}\b|rgba?\(/i, 'preflight dialog styles must use theme variables');
assert.match(checkCss, /var\(--/);
assert.match(checkCss, /@media \(max-width:/);
assert.match(checkCss, /prefers-reduced-motion/);

delete globalThis.window;
delete globalThis.localStorage;
console.log('PlaybookWizard cancel button, Projects search/delete and run dialog checks passed.');
