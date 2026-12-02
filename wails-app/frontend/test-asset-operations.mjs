import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { inventoryApi } from './src/services/api.ts';
import { createInitialExecutionState, reduceProgressBatch, replayExecutionDetails } from './src/services/events.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));

async function loadAssetOperationsBundle() {
  const result = await esbuild.build({
    stdin: {
      contents: `
        export { I18nProvider } from './src/i18n/index.tsx';
        export { ReadOnlyInspection } from './src/components/Inventory/AssetOperations.tsx';
      `,
      resolveDir: frontendDir,
      loader: 'tsx',
    },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server'],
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
globalThis.window = { localStorage: storage };

const { I18nProvider, ReadOnlyInspection } = await loadAssetOperationsBundle();
const noop = () => {};

const sampleHosts = [
  { id: 101, name: 'Noble', ip: '192.168.139.197', port: 22, user: 'ops', profile_os: 'Ubuntu 24.04 LTS' },
  { id: 102, name: 'Rocky', ip: '192.168.139.61', port: 22, user: 'ops' },
];

// 1. 空资产提示：直接提供添加主机 / 发现资产入口
const emptyAssetsHtml = renderToStaticMarkup(
  React.createElement(I18nProvider, null, React.createElement(ReadOnlyInspection, {
    hosts: [],
    totalHosts: 0,
    visibleHosts: [],
    onAddHost: noop,
    onDiscover: noop,
    onSelectHosts: noop,
    onClose: noop,
    onStart: noop,
  })),
);
assert.match(emptyAssetsHtml, /当前暂无主机资产/);
assert.match(emptyAssetsHtml, />添加主机</);
assert.match(emptyAssetsHtml, />发现资产</);

// 2. 未选择主机提示：可一键选中当前列表主机或返回勾选
const noSelectionHtml = renderToStaticMarkup(
  React.createElement(I18nProvider, null, React.createElement(ReadOnlyInspection, {
    hosts: [],
    totalHosts: 2,
    visibleHosts: sampleHosts,
    onAddHost: noop,
    onDiscover: noop,
    onSelectHosts: noop,
    onClose: noop,
    onStart: noop,
  })),
);
assert.match(noSelectionHtml, /请先勾选 1 至 32 台 Linux 主机/);
assert.match(noSelectionHtml, />选中当前列表主机（2）</);

// 3. 超出 32 台上限提示
const tooManyHosts = Array.from({ length: 33 }, (_, i) => ({
  id: i + 1, name: `Node-${i + 1}`, ip: `10.0.0.${i + 1}`, port: 22, user: 'ops',
}));
const limitHtml = renderToStaticMarkup(
  React.createElement(I18nProvider, null, React.createElement(ReadOnlyInspection, {
    hosts: tooManyHosts,
    totalHosts: 33,
    visibleHosts: tooManyHosts,
    onAddHost: noop,
    onDiscover: noop,
    onSelectHosts: noop,
    onClose: noop,
    onStart: noop,
  })),
);
assert.match(limitHtml, /最多支持 32 台主机（当前已选 33 台）/);

// 4. 已选 2 台主机确认界面：展示精确目标、采集项与只读约束
const confirmHtml = renderToStaticMarkup(
  React.createElement(I18nProvider, null, React.createElement(ReadOnlyInspection, {
    hosts: sampleHosts,
    totalHosts: 2,
    visibleHosts: sampleHosts,
    onAddHost: noop,
    onDiscover: noop,
    onSelectHosts: noop,
    onClose: noop,
    onStart: noop,
  })),
);
assert.match(confirmHtml, /Noble · ops@192\.168\.139\.197:22 · #101/);
assert.match(confirmHtml, /Rocky · ops@192\.168\.139\.61:22 · #102/);
assert.match(confirmHtml, /主机名（hostname \/ uname -n）/);
assert.match(confirmHtml, /系统与负载（uname -srm、uptime、\/etc\/os-release）/);
assert.match(confirmHtml, /磁盘使用（df -hP \/ df -P）/);
assert.match(confirmHtml, />确认并开始巡检</);

// 5. 验证 api.inventory 新增只读巡检与指纹信任调用
let calledTrust = null;
let calledStart = null;
globalThis.window.go = {
  main: {
    App: {
      CheckReadOnlyInspectionHostKeys: async (ids) => ids.map(id => ({
        host_id: id,
        ip: '127.0.0.1',
        port: 22,
        user: 'ops',
        status: id === 101 ? 'unknown' : 'trusted',
        key_type: 'ssh-ed25519',
        fingerprint: 'SHA256:testfp',
      })),
      TrustReadOnlyInspectionHostKeys: async (items) => { calledTrust = items; },
      StartReadOnlyInspection: async (ids) => { calledStart = ids; return 42; },
    },
  },
};
const checks = await inventoryApi.checkReadOnlyInspectionHostKeys([101, 102]);
assert.equal(checks.length, 2);
assert.equal(checks[0].status, 'unknown');
await inventoryApi.trustReadOnlyInspectionHostKeys([{ host_id: 101, fingerprint: 'SHA256:testfp' }]);
assert.deepEqual(calledTrust, [{ host_id: 101, fingerprint: 'SHA256:testfp' }]);
const execId = await inventoryApi.startReadOnlyInspection([101, 102]);
assert.equal(execId, 42);
assert.deepEqual(calledStart, [101, 102]);

// 6. 验证 events.ts 逐台记录正常输出与部分主机连接/命令失败
const mixedEvents = [
  { type: 'host_start', host: '10.0.0.1', asset_id: 101, host_name: 'Noble', host_port: 22, host_user: 'ops' },
  { type: 'host_start', host: '10.0.0.2', asset_id: 102, host_name: 'Rocky', host_port: 22, host_user: 'ops' },
  { type: 'task_end', host: '10.0.0.1', asset_id: 101, host_name: 'Noble', host_port: 22, host_user: 'ops', play: 'Read-only Linux inspection', task: 'Hostname', task_id: 'inspection/hostname', status: 'ok', line: 'noble' },
  { type: 'host_end', host: '10.0.0.1', asset_id: 101, host_name: 'Noble', host_port: 22, host_user: 'ops', status: 'ok' },
  { type: 'host_end', host: '10.0.0.2', asset_id: 102, host_name: 'Rocky', host_port: 22, host_user: 'ops', status: 'failed', err: 'unverified SSH host key (ssh-ed25519 SHA256:abc)' },
];
const live = reduceProgressBatch(createInitialExecutionState(), mixedEvents);
assert.equal(live.hosts['asset:101'].status, 'ok');
assert.equal(live.hosts['asset:102'].status, 'failed');
assert.match(live.hosts['asset:102'].error, /unverified SSH host key/);
assert.ok(live.logs.some(line => line.type === 'error' && line.raw.includes('unverified SSH host key')));
const replayed = replayExecutionDetails(mixedEvents);
assert.equal(replayed.hosts['asset:101'].status, 'ok');
assert.equal(replayed.hosts['asset:102'].status, 'failed');

// 7. 验证 Inventory.tsx 最小接线与 AdHoc 独立性
const inventorySource = readFileSync(path.join(frontendDir, 'src/pages/Inventory.tsx'), 'utf8');
assert.match(inventorySource, /ReadOnlyInspection/);
assert.match(inventorySource, /operations\.readonlyInspect/);

delete globalThis.window;
delete globalThis.localStorage;
console.log('AssetOperations ReadOnlyInspection & partial failure frontend tests passed.');
