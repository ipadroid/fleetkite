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

const bundle = await esbuild.build({
  stdin: {
    contents: `
      export { I18nProvider } from './src/i18n/index.tsx';
      export { ToastProvider } from './src/components/common/Toast.tsx';
      export { Inventory } from './src/pages/Inventory.tsx';
      export { InventoryImportDialog, classifyInventoryDrop } from './src/components/Inventory/InventoryImportDialog.tsx';
      export { inventoryApi } from './src/services/api.ts';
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
const { I18nProvider, ToastProvider, Inventory, InventoryImportDialog, classifyInventoryDrop, inventoryApi } = mod.exports;

const samplePreview = {
  source_path: '/tmp/hosts.yml',
  source_name: 'hosts.yml',
  source_hash: 'abc123',
  format: 'ansible_yaml',
  summary: {
    total_entries: 3,
    importable: 1,
    duplicates: 1,
    blocked: 1,
    groups_total: 2,
    groups_new: 1,
    groups_existing: 1,
    warnings: 1,
  },
  groups: [
    {
      name: 'prod',
      host_count: 2,
      direct_hosts: [],
      inherited_hosts: ['web-01', 'web-02'],
      children: ['web'],
      parents: [],
      already_exists: false,
      has_vars: false,
    },
    {
      name: 'web',
      host_count: 2,
      direct_hosts: ['web-01', 'web-02'],
      inherited_hosts: [],
      children: [],
      parents: ['prod'],
      already_exists: true,
      has_vars: false,
    },
  ],
  hosts: [
    {
      entry_key: '0:web-01',
      alias: 'web-01',
      ip: '192.0.2.10',
      port: 2222,
      effective_port: 2222,
      user: 'deploy',
      key_path: '~/.ssh/id_ed25519',
      auth_mode: 'host',
      groups: ['prod', 'web'],
      status: 'new',
    },
    {
      entry_key: '1:web-02',
      alias: 'web-02',
      ip: '192.0.2.11',
      port: 22,
      effective_port: 22,
      user: 'ops',
      key_path: '',
      auth_mode: '',
      groups: ['prod', 'web'],
      status: 'duplicate',
      reason: 'address 192.0.2.11:22 already exists in inventory',
    },
    {
      entry_key: '2:bastion-proxy',
      alias: 'bastion-proxy',
      ip: '',
      port: 0,
      effective_port: 22,
      user: '',
      key_path: '',
      auth_mode: '',
      groups: [],
      status: 'blocked',
      reason: 'ProxyCommand alters SSH transport and cannot be imported safely',
    },
  ],
  issues: [
    {
      severity: 'error',
      scope: 'host',
      target: 'bastion-proxy',
      line: 14,
      code: 'unsupported_directive',
      message: 'ProxyCommand alters SSH transport and cannot be imported safely',
    },
  ],
};

// 1. 验证拖放区域判定纯函数：区域外忽略、空文件忽略、多文件提示、单文件直入预览
const dropBox = { left: 100, right: 500, top: 200, bottom: 400 };
assert.deepEqual(classifyInventoryDrop(undefined, 200, 300, ['/tmp/a.yml']), { kind: 'ignore' });
assert.deepEqual(classifyInventoryDrop(dropBox, 99, 300, ['/tmp/a.yml']), { kind: 'ignore' });
assert.deepEqual(classifyInventoryDrop(dropBox, 501, 300, ['/tmp/a.yml']), { kind: 'ignore' });
assert.deepEqual(classifyInventoryDrop(dropBox, 200, 199, ['/tmp/a.yml']), { kind: 'ignore' });
assert.deepEqual(classifyInventoryDrop(dropBox, 200, 401, ['/tmp/a.yml']), { kind: 'ignore' });
assert.deepEqual(classifyInventoryDrop(dropBox, 200, 300, []), { kind: 'ignore' });
assert.deepEqual(classifyInventoryDrop(dropBox, 200, 300, ['/tmp/a.yml', '/tmp/b.yml']), { kind: 'multiple' });
assert.deepEqual(classifyInventoryDrop(dropBox, 200, 300, ['/tmp/hosts.ini']), { kind: 'single', file: '/tmp/hosts.ini' });

// 2. 验证资产页工具栏（刷新、连通性测试去掉“全部”、更多操作、添加主机；导入清单与发现资产收进更多）
//    以及说明弹框阶段与预览确认阶段在中英文 i18n 下的完整渲染
for (const [lang, expected] of [
  [
    'zh',
    {
      invInclude: ['刷新', '连通性测试', '只读巡检', '添加主机', '更多操作'],
      invExclude: ['全部连通性测试', '导入主机清单', '发现资产'],
      guideInclude: ['离线导入主机清单', '导入用途', '支持格式与边界', '预览后确认', '重复资产保留', 'data-testid="inventory-import-dropzone"', '选择清单文件'],
      previewInclude: ['离线主机清单导入预览', 'children: web', '确认导入（1）', '受影响', '返回说明 / 重新拖放'],
    },
  ],
  [
    'en',
    {
      invInclude: ['Refresh', 'Test Connectivity', 'Read-only inspection', 'Add Host', 'More'],
      invExclude: ['Import Inventory', 'Discover assets'],
      guideInclude: ['Offline Host Inventory Import', 'Purpose', 'Supported Formats &amp; Scope', 'Preview &amp; Confirm', 'Duplicate Retention', 'data-testid="inventory-import-dropzone"', 'Choose Inventory File'],
      previewInclude: ['Offline Inventory Import Preview', 'children: web', 'Confirm Import (1)', 'Blocked', 'Back / Drop Another File'],
    },
  ],
]) {
  const storage = { getItem: () => lang, setItem: () => {} };
  globalThis.localStorage = storage;
  globalThis.window = { localStorage: storage };

  const invHtml = renderToStaticMarkup(
    React.createElement(
      I18nProvider,
      null,
      React.createElement(
        ToastProvider,
        null,
        React.createElement(Inventory, {
          onOpenTerminal: () => {},
          onEditHost: () => {},
          hostRevision: 0,
        }),
      ),
    ),
  );
  const toolbarHTML = invHtml.split('class="inventory-toolbar"')[1].split('class="inventory-overview"')[0];
  let previousButton = -1;
  for (const label of expected.invInclude) {
    const button = toolbarHTML.indexOf(label);
    assert.ok(button > previousButton, `Inventory toolbar (${lang}) must render "${label}" in order`);
    previousButton = button;
  }
  for (const forbidden of expected.invExclude) {
    assert.equal(invHtml.includes(forbidden), false, `Inventory (${lang}) toolbar must collapse "${forbidden}" into More menu`);
  }

  const guideHtml = renderToStaticMarkup(
    React.createElement(
      I18nProvider,
      null,
      React.createElement(InventoryImportDialog, {
        onClose: () => {},
        onImported: () => {},
      }),
    ),
  );
  for (const text of expected.guideInclude) {
    assert.ok(guideHtml.includes(text), `InventoryImportDialog guide (${lang}) must render "${text}"`);
  }

  const previewHtml = renderToStaticMarkup(
    React.createElement(
      I18nProvider,
      null,
      React.createElement(InventoryImportDialog, {
        initialPreview: samplePreview,
        onClose: () => {},
        onImported: () => {},
      }),
    ),
  );
  for (const text of expected.previewInclude) {
    assert.ok(previewHtml.includes(text), `InventoryImportDialog preview (${lang}) must render "${text}"`);
  }
}

// 3. 验证 Wails OnFileDrop / OnFileDropOff 绑定、css drop-target、以及 Inventory 更多操作菜单源码结构
const dialogSource = readFileSync(path.join(frontendDir, 'src/components/Inventory/InventoryImportDialog.tsx'), 'utf8');
assert.match(dialogSource, /OnFileDrop\(/, 'InventoryImportDialog must register Wails OnFileDrop');
assert.match(dialogSource, /OnFileDropOff\(\)/, 'InventoryImportDialog must unregister OnFileDropOff on cleanup');
assert.match(dialogSource, /inventoryImport\.dropMultipleFiles/, 'InventoryImportDialog must warn on multiple dropped files');

const dialogCss = readFileSync(path.join(frontendDir, 'src/components/Inventory/InventoryImportDialog.css'), 'utf8');
assert.match(dialogCss, /--wails-drop-target:\s*drop/, 'Drop zone CSS must declare --wails-drop-target: drop');
assert.match(dialogCss, /\.wails-drop-target-active/, 'Drop zone CSS must highlight active drag target');

const invSource = readFileSync(path.join(frontendDir, 'src/pages/Inventory.tsx'), 'utf8');
assert.match(invSource, /className="project-more-actions"/, 'Inventory toolbar must reuse project-more-actions menu style');
assert.match(invSource, /setImportDialogOpen\(true\)/, 'Inventory More menu must open the import guide dialog first');

assert.equal(typeof inventoryApi.pickAndPreviewImport, 'function');
assert.equal(typeof inventoryApi.previewImportFile, 'function');
assert.equal(typeof inventoryApi.confirmImport, 'function');

const goBindingSource = readFileSync(path.join(frontendDir, '../inventory_import.go'), 'utf8');
for (const method of ['PickAndPreviewInventoryImport', 'PreviewInventoryImportFile', 'ConfirmInventoryImport']) {
  assert.ok(goBindingSource.includes(`func (a *App) ${method}(`), `Missing Go method ${method}`);
}

delete globalThis.window;
delete globalThis.localStorage;
console.log('Inventory toolbar, import guide/drop-zone, preview, i18n, and Wails binding checks passed.');
