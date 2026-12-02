import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

// 1. 校验中英文 i18n 键全量对齐与角色管理文案规范
const i18nSource = readFileSync(path.join(frontendDir, 'src/i18n/index.tsx'), 'utf8');
const zhStart = i18nSource.indexOf('  zh: {');
const enStart = i18nSource.indexOf('  en: {');
assert.ok(zhStart >= 0 && enStart > zhStart, 'i18n must define zh and en translation blocks');

function extractKeys(block) {
  const keys = [];
  for (const match of block.matchAll(/'([^']+)':/g)) {
    keys.push(match[1]);
  }
  return keys;
}

const zhKeys = extractKeys(i18nSource.slice(zhStart, enStart));
const enKeys = extractKeys(i18nSource.slice(enStart));
const zhSet = new Set(zhKeys);
const enSet = new Set(enKeys);
assert.equal(zhKeys.length, zhSet.size, 'zh translation block must not contain duplicate keys');
assert.equal(enKeys.length, enSet.size, 'en translation block must not contain duplicate keys');
assert.deepEqual(zhKeys.filter(key => !enSet.has(key)), [], 'Every zh key must have an en translation');
assert.deepEqual(enKeys.filter(key => !zhSet.has(key)), [], 'Every en key must have a zh translation');

// 确保共享键未被误改
assert.match(i18nSource, /'projects\.addTaskStep': '添加任务步骤'/);
assert.match(i18nSource, /'projects\.saveChanges': '保存修改'/);
assert.match(i18nSource, /'taskDrawer\.confirmAdd': '确认添加任务'/);

// 确保角色管理新增/复用键存在且符合中文短文案要求
assert.match(i18nSource, /'common\.save': '保存'/);
assert.match(i18nSource, /'common\.save': 'Save'/);
assert.match(i18nSource, /'common\.edit': '编辑'/);
assert.match(i18nSource, /'common\.edit': 'Edit'/);
assert.match(i18nSource, /'roles\.saving': '保存中\.\.\.'/);
assert.match(i18nSource, /'roles\.saving': 'Saving\.\.\.'/);
assert.match(i18nSource, /'roles\.fillExample': '填入示例'/);
assert.match(i18nSource, /'roles\.fillExample': 'Insert Example'/);
assert.match(i18nSource, /'roles\.addTask': '添加任务'/);
assert.match(i18nSource, /'roles\.addTask': 'Add Task'/);
assert.match(i18nSource, /'roles\.tasksVisualDesc':/);
assert.match(i18nSource, /'roles\.tasksYamlDesc':/);

// 2. 确保 Roles.tsx 已移除截图红框中的硬编码中文
const rolesSource = readFileSync(path.join(frontendDir, 'src/pages/Roles.tsx'), 'utf8');
for (const forbidden of ['保存修改', '填入示例模板', '添加任务步骤', '✏️ 编辑', '可视化流水线任务列表']) {
  assert.equal(rolesSource.includes(forbidden), false, `Roles.tsx must not hardcode "${forbidden}"`);
}

// 3. 在 zh / en 两种语言下验证 I18nProvider + Roles 组件可正常渲染且文案切换生效
const bundle = await esbuild.build({
  stdin: {
    contents: `
      export { I18nProvider, useI18n } from './src/i18n/index.tsx';
      export { ToastProvider } from './src/components/common/Toast.tsx';
      export { Roles } from './src/pages/Roles.tsx';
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
new Function('exports', 'require', 'module', bundle.outputFiles[0].text)(mod.exports, require, mod);
const { I18nProvider, useI18n, ToastProvider, Roles } = mod.exports;

function Probe() {
  const { t } = useI18n();
  return React.createElement(
    'div',
    null,
    [t('common.save'), t('roles.fillExample'), t('roles.addTask'), t('common.edit'), t('roles.tasksVisualDesc')].join('|'),
  );
}

for (const [lang, expected] of [
  ['zh', ['保存', '填入示例', '添加任务', '编辑', '可视化流水线任务列表']],
  ['en', ['Save', 'Insert Example', 'Add Task', 'Edit', 'Visual task pipeline']],
]) {
  const storage = { getItem: () => lang, setItem: () => {} };
  globalThis.localStorage = storage;
  globalThis.window = { localStorage: storage };
  const html = renderToStaticMarkup(
    React.createElement(
      I18nProvider,
      null,
      React.createElement(ToastProvider, null, React.createElement(Probe), React.createElement(Roles)),
    ),
  );
  for (const text of expected) {
    assert.ok(html.includes(text), `Expected "${text}" in ${lang} output`);
  }
}

delete globalThis.window;
delete globalThis.localStorage;
console.log(`i18n key parity (${zhKeys.length} zh / ${enKeys.length} en) and Roles i18n checks passed.`);
