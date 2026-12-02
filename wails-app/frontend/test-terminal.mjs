import assert from 'node:assert/strict';
import { isLocalSession, localTabTitle, terminalEndpoint, terminalHostGroups } from './src/services/terminal.ts';
import { TerminalWorkflow } from './src/services/terminal-presets.ts';
import { normalizeTerminalAppearance, terminalAppearanceColors, terminalAppearanceFromQuery,
  terminalContrast, terminalFontFamilies, terminalFontFamilyCSS, terminalThemes,
  withTerminalAppearance } from './src/services/terminal-appearance.ts';

const groups = [{ id: 2, name: 'Production' }, { id: 5, name: 'Database' }, { id: 9, name: 'Empty' }];
const primary = { id: 1, name: 'Gateway', ip: '192.0.2.2', port: 22, user: 'ops', groups: [2, 5, 2] };
const duplicateAddress = { id: 2, name: 'Standby', ip: '192.0.2.2', port: 2222, user: 'ops', groups: [77] };
const ipv6 = { id: 3, ip: '2001:db8::2', port: 0, user: '', groups: [] };

const all = (query = '') => terminalHostGroups([primary, duplicateAddress, ipv6], groups, 'Ungrouped', query);
const rows = (query) => all(query).map(branch => [branch.key, branch.hosts.map(host => host.id)]);
assert.deepEqual(rows(), [['group-2', [1]], ['group-5', [1]], ['group-9', []], ['ungrouped', [2, 3]]]);
assert.deepEqual(rows('  GATEWAY  '), [['group-2', [1]], ['group-5', [1]]]);
assert.deepEqual(rows('database'), [['group-5', [1]]]);
assert.deepEqual(rows('192.0.2.2:2222'), [['ungrouped', [2]]]);
assert.deepEqual(rows('missing'), []);
assert.equal(terminalEndpoint(ipv6), '[2001:db8::2]');
assert.equal(terminalEndpoint(primary), 'ops@192.0.2.2:22');
console.log('Terminal group, host search, and connection address tests passed.');

for (const theme of terminalThemes) {
  const colors = terminalAppearanceColors({ theme, fontSize: 14 });
  assert.ok(terminalContrast(colors.foreground, colors.background) >= 4.5);
  assert.ok(terminalContrast(colors.cursor, colors.background) >= 3);
  assert.match(colors.theme.brightBlue, /^#[\da-f]{6}$/);
}
const appearance = normalizeTerminalAppearance({ theme: 'paper', fontSize: 18, fontFamily: 'menlo', foreground: '#AABBCC', background: '#101820' });
const terminalURL = new URL(withTerminalAppearance('http://127.0.0.1:8000/terminal.html?lang=zh#ticket', appearance));
assert.equal(terminalURL.hash, '#ticket');
assert.equal(terminalURL.searchParams.get('lang'), 'zh');
assert.equal(terminalURL.searchParams.get('fontFamily'), 'menlo');
assert.deepEqual(terminalAppearanceFromQuery(terminalURL.searchParams), appearance);
assert.deepEqual(normalizeTerminalAppearance({ theme: '__proto__', fontSize: 500, fontFamily: 'unknown', foreground: 'red', background: '#bad' }),
  { theme: 'graphite', fontSize: 32, foreground: undefined, background: undefined });
assert.equal(terminalAppearanceFromQuery(new URLSearchParams('fontSize=NaN')).fontSize, 14);
for (const family of terminalFontFamilies) {
  assert.ok(terminalFontFamilyCSS(family).includes('monospace'));
}
// 预设主题保留 4.5 最低对比度；显式自定义低对比度配色时允许原色渲染不被 xterm 覆盖
assert.equal(terminalAppearanceColors({ theme: 'graphite', fontSize: 14 }).minimumContrastRatio, 4.5);
assert.equal(terminalAppearanceColors({ theme: 'graphite', fontSize: 14, foreground: '#2563eb', background: '#171b21' }).minimumContrastRatio, 1);
console.log('Terminal theme contrast, appearance validation, and session URL tests passed.');

const sent = [];
const states = [];
const workflow = new TerminalWorkflow(text => { sent.push(text); return true; }, state => states.push(state));
const steps = [
  { prompt: '选择:', reply: '2', timeout: 2, secret: false },
  { prompt: 'Password:', reply: 'fixture-reply', timeout: 2, secret: true },
];
workflow.receive('选择:');
workflow.start('fixture-tool', steps);
workflow.receive('Password:');
workflow.receive('\r\n\x1b[3');
workflow.receive('2m选');
assert.deepEqual(sent, ['fixture-tool\r']);
workflow.receive('择:\x1b[0m ');
assert.deepEqual(sent, ['fixture-tool\r', '2\r']);
workflow.receive('\x1b]0;Password:\x07');
assert.equal(sent.length, 2);
workflow.receive('Pass');
workflow.receive('word: ');
assert.deepEqual(sent, ['fixture-tool\r', '2\r', 'fixture-reply\r']);
assert.deepEqual(states, [{ phase: 'waiting', step: 1 }, { phase: 'waiting', step: 2 }, { phase: 'done', step: 2 }]);
workflow.start('fixture-tool', steps);
workflow.stop();
workflow.receive('选择:');
assert.deepEqual(states.at(-1), { phase: 'stopped', step: 1 });
assert.equal(sent.length, 4);

await new Promise((resolve, reject) => {
  const guard = setTimeout(() => reject(new Error('workflow did not time out')), 2500);
  const waiting = new TerminalWorkflow(() => true, state => {
    if (state.phase !== 'timeout') return;
    clearTimeout(guard);
    assert.equal(state.step, 1);
    assert.equal(waiting.active, false);
    resolve();
  });
  waiting.start('fixture-tool', [{ ...steps[0], timeout: 1 }]);
});
console.log('Terminal workflow prompt matching, cancellation, and timeouts passed.');

const { commandParameters, matchesScope, renderCommand } = await import('./src/services/terminal-library.ts');
const template = 'printf %s {{target:node-a|node-b}} ${cursor}suffix';
assert.deepEqual(commandParameters(template), [{ name: 'target', value: 'node-a', options: ['node-a', 'node-b'] }]);
assert.deepEqual(renderCommand(template, { target: 'node-b' }), { text: 'printf %s node-b suffix', left: 6 });
assert.deepEqual(renderCommand('echo {{value}}', { value: '${cursor}' }), { text: 'echo ${cursor}', left: 0 });
assert.equal(matchesScope({ scope_type: 'group', scope_id: 5 }, 1, [2, 5]), true);
assert.equal(matchesScope({ scope_type: 'host', scope_id: 5 }, 1, [2, 5]), false);
console.log('Quick command parameters, cursor and scope tests passed.');

const { readFileSync } = await import('node:fs');
const {
  analyzeProjectForHost,
  buildPlaybookFromCommands,
  formatTransferSize,
  formatTransferSpeed,
  isTransferActive,
  matchHostPattern,
  presetToQuickCommand,
  resolveCommandTargets,
  transferPercent,
} = await import('./src/services/terminal-playbooks.ts');
const { validatePlaybookYaml } = await import('./src/components/Project/playbookParser.ts');

// 广播与单会话目标解析
assert.deepEqual(resolveCommandTargets(2, [1, 2, 3], [1, 2], true), [1, 2]);
assert.deepEqual(resolveCommandTargets(3, [1, 2, 3], [1, 2], true), [3]);
assert.deepEqual(resolveCommandTargets(2, [1, 2, 3], [1, 2], false), [2]);
assert.deepEqual(resolveCommandTargets(9, [1, 2, 3], [1, 2], true), []);

// 剧本与终端主机匹配
assert.equal(matchHostPattern('all', primary, ['Production']), 'all');
assert.equal(matchHostPattern('production,staging', primary, ['Production']), 'group');
assert.equal(matchHostPattern('192.0.2.1-5', primary, []), 'host');
assert.equal(matchHostPattern('192.0.2.99', primary, ['Production']), 'none');

const analyzed = analyzeProjectForHost(
  {
    id: 10,
    name: 'Prod Check',
    inventory_id: 0,
    config: 'plays:\n  - name: Check\n    hosts: production\n    tasks:\n      - name: Ping\n        type: shell\n        args:\n          command: uptime\n',
  },
  primary,
  ['Production'],
);
assert.equal(analyzed.matched, true);
assert.equal(analyzed.matchReason, 'group');
assert.equal(analyzed.playCount, 1);
assert.equal(analyzed.taskCount, 1);

// 快捷指令转为标准 Playbook YAML
const generatedYaml = buildPlaybookFromCommands({
  name: 'Inspect App',
  targetHosts: 'production',
  commands: [
    {
      id: 'c1',
      name: 'Service status',
      command: 'systemctl status {{service:nginx}} ${cursor}',
      category: 'system',
      tags: [],
      scope_type: 'global',
      exec_mode: 'execute',
      risk_level: 'normal',
      pinned: false,
      pin_order: 0,
      use_count: 0,
    },
    {
      id: 'c2',
      name: 'Recent logs',
      command: 'journalctl -n {{lines:20|50}} --no-pager',
      category: 'system',
      tags: [],
      scope_type: 'global',
      exec_mode: 'execute',
      risk_level: 'normal',
      pinned: false,
      pin_order: 0,
      use_count: 0,
    },
  ],
});
assert.equal(validatePlaybookYaml(generatedYaml).valid, true);
assert.match(generatedYaml, /service: nginx/);
assert.match(generatedYaml, /lines: '20'|lines: "20"|lines: 20/);
assert.match(generatedYaml, /command: systemctl status \{\{service\}\}/);
assert.doesNotMatch(generatedYaml, /\$\{cursor\}/);

// 旧交互剧本迁移
const migrated = presetToQuickCommand({ id: 'old-1', name: 'Restart', command: 'systemctl restart app', steps: [] });
assert.equal(migrated.name, 'Restart');
assert.equal(migrated.command, 'systemctl restart app');
assert.equal(migrated.category, 'custom');

// SFTP 传输进度计算
assert.equal(isTransferActive('transferring'), true);
assert.equal(isTransferActive('verifying'), true);
assert.equal(isTransferActive('completed'), false);
assert.equal(transferPercent({ phase: 'transferring', transferred_bytes: 50, total_bytes: 200 }), 25);
assert.equal(transferPercent({ phase: 'completed', transferred_bytes: 0, total_bytes: 0 }), 100);
assert.equal(transferPercent({ phase: 'scanning', transferred_bytes: 0, total_bytes: 0 }), null);
assert.equal(formatTransferSize(1024 * 1024), '1.0 MiB');
assert.equal(formatTransferSpeed(2 * 1024 * 1024), '2.0 MiB/s');

const {
  closeTerminalPanes,
  focusTerminalPane,
  openTerminalTab,
  paneIds,
  resizeTerminalSplit,
  splitTerminalPane,
  terminalLayout,
  toggleTerminalPaneMaximized,
} = await import('./src/services/terminal-layout.ts');

const hostPane = id => ({
  id, kind: 'ssh', host: { id: 1, ip: 'host.example', port: 22, user: 'test' }, phase: 'connected',
});
const bounds = (x, y, width, height) => ({ x, y, width, height });

let workspace = openTerminalTab({ tabs: [], panes: [] }, hostPane(1));
workspace = openTerminalTab(workspace, hostPane(2));
workspace = splitTerminalPane(workspace, 2, hostPane(3), 'horizontal');
workspace = splitTerminalPane(workspace, 3, hostPane(4), 'vertical');
assert.deepEqual(workspace.tabs.map(tab => tab.id), [1, 2]);
assert.equal(workspace.activeTabId, 2);
assert.equal(workspace.tabs[1].activePaneId, 4);
assert.deepEqual([...terminalLayout(workspace.tabs[1]).panes], [
  [2, bounds(0, 0, 50, 100)], [3, bounds(50, 0, 50, 50)], [4, bounds(50, 50, 50, 50)],
]);

workspace = focusTerminalPane(workspace, 2);
workspace = splitTerminalPane(workspace, 2, hostPane(5), 'horizontal');
assert.equal(workspace.tabs[1].activePaneId, 5);
assert.deepEqual(paneIds(workspace.tabs[1].layout), [2, 5, 3, 4]);
workspace = resizeTerminalSplit(workspace, 4, 0.6, false);
workspace = resizeTerminalSplit(workspace, 5, 1, false);
workspace = resizeTerminalSplit(workspace, 5, -0.05, true);
const originalTab = workspace.tabs[1];
const originalLayout = terminalLayout(originalTab);
assert.deepEqual(originalLayout.dividers.map(divider => divider.ratio), [0.5, 0.75, 0.6]);
assert.deepEqual(originalLayout.panes.get(4), bounds(50, 60, 50, 40));

workspace = toggleTerminalPaneMaximized(workspace, 4);
assert.equal(workspace.tabs[1].activePaneId, 4);
assert.equal(workspace.tabs[1].layout, originalTab.layout);
assert.deepEqual(terminalLayout(workspace.tabs[1]).panes.get(4), bounds(0, 0, 100, 100));
assert.equal(terminalLayout(workspace.tabs[1]).dividers.length, 0);
assert.equal(focusTerminalPane(workspace, 2), workspace);
workspace = toggleTerminalPaneMaximized(workspace, 4);
assert.deepEqual(terminalLayout(workspace.tabs[1]), originalLayout);

const home = { ...workspace, activeTabId: undefined };
assert.equal(splitTerminalPane(home, 4, hostPane(6), 'vertical'), home);
assert.equal(home.panes, workspace.panes);
const otherTab = { ...workspace, activeTabId: 1 };
assert.deepEqual(paneIds(otherTab.tabs[0].layout), [1]);
assert.deepEqual(terminalLayout(otherTab.tabs[1]), originalLayout);

workspace = toggleTerminalPaneMaximized(workspace, 4);
workspace = closeTerminalPanes(workspace, [4]);
assert.equal(workspace.tabs[1].maximizedPaneId, undefined);
assert.deepEqual(terminalLayout(workspace.tabs[1]).panes.get(3), bounds(50, 0, 50, 100));
workspace = closeTerminalPanes(workspace, [2, 5]);
assert.equal(workspace.tabs[1].id, 2);
assert.equal(workspace.tabs[1].activePaneId, 3);
assert.deepEqual([...terminalLayout(workspace.tabs[1]).panes], [[3, bounds(0, 0, 100, 100)]]);
workspace = closeTerminalPanes(workspace, [3]);
assert.equal(workspace.activeTabId, 1);
assert.deepEqual(workspace.panes.map(pane => pane.id), [1]);

// 确保终端工作区组件已移除打包 WKWebView 失效的 window.confirm
for (const file of [
  './src/pages/TerminalWorkspace.tsx',
  './src/components/Terminal/TerminalLibrary.tsx',
  './src/components/Terminal/TerminalProxy.tsx',
]) {
  const source = readFileSync(new URL(file, import.meta.url), 'utf8');
  assert.equal(source.includes('window.confirm'), false, `${file} must not use window.confirm`);
}
// 确保 HostEditor.css 不在无显式高度的 <dialog> 上使用会导致 WebKit 表单塌陷的 flex: 1
const hostEditorCss = readFileSync(new URL('./src/components/Inventory/HostEditor.css', import.meta.url), 'utf8');
assert.equal(/\.inventory-host-dialog[\s\S]*?display:\s*flex/.test(hostEditorCss.split('\n\n')[1] ?? ''), false);
assert.equal(/\.inventory-host-dialog\s+form[\s\S]*?flex:\s*1/.test(hostEditorCss), false);
// 确保终端外观同步包含 iframe 就绪握手、强制刷新与状态栏字号联动
const terminalEntrySrc = readFileSync(new URL('./src/terminal.ts', import.meta.url), 'utf8');
assert.equal(terminalEntrySrc.includes("report({ kind: 'ready' })"), true);
assert.equal(terminalEntrySrc.includes('terminal.refresh('), true);
assert.equal(terminalEntrySrc.includes('terminal.options.fontFamily ='), true);
assert.equal(terminalEntrySrc.includes('terminal.options.minimumContrastRatio ='), true);
const appearanceDialogSrc = readFileSync(new URL('./src/components/Terminal/TerminalAppearanceDialog.tsx', import.meta.url), 'utf8');
assert.equal(appearanceDialogSrc.includes('type="color"'), true);
assert.equal(appearanceDialogSrc.includes('terminalFontFamilies'), true);

// 阶段 2：终端偏好规范化、关键词高亮与宽字符列对齐验证
const { defaultHighlightRules, normalizeTerminalPreferences } = await import('./src/services/terminal-preferences.ts');
const { compileHighlightRules, findHighlightMatches, stringCellSpan } = await import('./src/services/terminal-highlight.ts');
const normPrefs = normalizeTerminalPreferences({
  copyOnSelect: true,
  rightClickMode: 'paste',
  keepAliveSeconds: 2,
  autoReconnect: true,
  autoReconnectMaxAttempts: 99,
  highlightRules: [{ id: 'r1', name: 'Err', pattern: 'ERROR', foreground: '#ffffff', background: '#b91c1c', enabled: true }, { id: 'bad', name: 'Bad', pattern: 'WARN', foreground: 'rgba(0,0,0,0.5)', enabled: true }],
});
assert.equal(normPrefs.copyOnSelect, true);
assert.equal(normPrefs.rightClickMode, 'paste');
assert.equal(normPrefs.keepAliveSeconds, 5);
assert.equal(normPrefs.autoReconnectMaxAttempts, 10);
assert.equal(normPrefs.highlightRules.length, 1);

const compiledHl = compileHighlightRules(defaultHighlightRules);
const cjkMatches = findHighlightMatches('服务异常 ERROR 10.0.0.8', compiledHl);
assert.equal(cjkMatches.length, 2);
assert.equal(cjkMatches[0].x, stringCellSpan('服务异常 ERROR 10.0.0.8', 5, 10).x);
assert.equal(cjkMatches[0].x, 9); // 4个中文(8列) + 1空格 = 第9列
assert.equal(cjkMatches[0].width, 5);
assert.equal(cjkMatches[1].width, 8);
assert.equal(terminalEntrySrc.includes('registerDecoration'), true);
assert.equal(terminalEntrySrc.includes('contextmenu'), true);
assert.equal(terminalEntrySrc.includes('exportBufferLog'), true);

// 阶段 3：交互宏快捷键标准化与冲突检测
const { findShortcutConflict, normalizeMacroShortcut, shortcutFromKeyboardEvent } = await import('./src/services/terminal-macros.ts');
assert.equal(shortcutFromKeyboardEvent({ key: '1', code: 'Digit1', metaKey: true, ctrlKey: false, altKey: false, shiftKey: true }), 'Mod+Shift+1');
assert.equal(shortcutFromKeyboardEvent({ key: 'c', code: 'KeyC', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false }), '');
assert.equal(normalizeMacroShortcut('cmd+shift+1'), 'Mod+Shift+1');
assert.equal(findShortcutConflict([{ id: 'm1', name: 'Login', shortcut: 'Mod+Shift+1', scope_type: 'global', run_on_connect: false, steps: [], enabled: true }], 'ctrl+shift+1', 'm2')?.id, 'm1');
assert.equal(findShortcutConflict([{ id: 'm1', name: 'Login', shortcut: 'Mod+Shift+1', scope_type: 'global', run_on_connect: false, steps: [], enabled: true }], 'ctrl+shift+1', 'm1'), undefined);

// 阶段 4：OSC 7/提示符路径解析、标签重排、快速连接解析与资源监控格式化
const {
  parseOsc7Path,
  extractPromptPath,
  reorderById,
  parseQuickConnectQuery,
  formatMetricBytes,
  formatUptimeShort,
  metricSeverity,
  validateExternalURL,
  findTerminalURLs,
} = await import('./src/services/terminal-tier2.ts');
assert.equal(parseOsc7Path('file://ubuntu/var/log/nginx/'), '/var/log/nginx');
assert.equal(parseOsc7Path('file://host/home/my%20dir'), '/home/my dir');
assert.equal(parseOsc7Path('http://example.com/a'), null);
assert.equal(extractPromptPath('root@web-01:/etc/nginx# '), '/etc/nginx');
assert.equal(extractPromptPath('[ops@rocky /var/www]$'), '/var/www');
assert.equal(extractPromptPath('ubuntu@host:~$ '), null);
assert.deepEqual(reorderById([{ id: 1 }, { id: 2 }, { id: 3 }], 3, 1, x => x.id).map(x => x.id), [3, 1, 2]);
assert.deepEqual(parseQuickConnectQuery('root@10.0.0.5:2222'), { user: 'root', host: '10.0.0.5', port: 2222 });
assert.deepEqual(parseQuickConnectQuery('192.168.1.9'), { user: undefined, host: '192.168.1.9', port: undefined });
assert.equal(parseQuickConnectQuery('docker ps'), null);
assert.equal(formatMetricBytes(1536), '1.5K');
assert.equal(formatUptimeShort(90061), '1d 1h');
assert.equal(metricSeverity(79.9), 'normal');
assert.equal(metricSeverity(85), 'warn');
assert.equal(metricSeverity(92), 'danger');
// 阶段 5：终端 URL 点击提取（含中文偏移、尾标点剥离、括号平衡与协议安全校验）
assert.equal(validateExternalURL('https://fleetkite.dev/docs'), 'https://fleetkite.dev/docs');
assert.equal(validateExternalURL('javascript:alert(1)'), null);
assert.equal(validateExternalURL('file:///etc/passwd'), null);
const urlMatches = findTerminalURLs('文档地址 https://en.wikipedia.org/wiki/SSH_(protocol). 和 http://127.0.0.1:8080/api,');
assert.equal(urlMatches.length, 2);
assert.equal(urlMatches[0].url, 'https://en.wikipedia.org/wiki/SSH_(protocol)');
assert.equal(urlMatches[0].startCol, 10); // 4个中文(8列)+1空格 = 第10列(1-based)
assert.equal(urlMatches[1].url, 'http://127.0.0.1:8080/api');
assert.equal(terminalEntrySrc.includes('registerLinkProvider'), true);
for (const file of [
  './src/components/Terminal/TerminalFileEditor.tsx',
  './src/components/Terminal/TerminalQuickConnectModal.tsx',
  './src/components/Terminal/TerminalQuickLauncher.tsx',
  './src/components/Terminal/TerminalMonitorBar.tsx',
]) {
  const source = readFileSync(new URL(file, import.meta.url), 'utf8');
  assert.equal(source.includes('window.confirm'), false, `${file} must not use window.confirm`);
}
// 校验自动应答、交互宏均支持关联指令库执行指令，且不引用未定义 i18n 键（如 terminal.lib.enter）
const librarySrc = readFileSync(new URL('./src/components/Terminal/TerminalLibrary.tsx', import.meta.url), 'utf8');
const macrosSrc = readFileSync(new URL('./src/components/Terminal/TerminalMacros.tsx', import.meta.url), 'utf8');
assert.equal(librarySrc.includes("'run_command'"), true);
assert.equal(macrosSrc.includes("'run_command'"), true);
assert.equal(macrosSrc.includes("terminal.lib.enter"), false);
assert.equal(macrosSrc.includes("terminal.lib.appendEnter"), true);
console.log('Terminal broadcast composer, playbook association, transfer progress, preferences, highlight, macros, tier2, and modal confirm tests passed.');

// 阶段 6：本机交互式 Shell 会话类型、色标隔离、与 SSH 专属能力边界验证
const { tabColorKey } = await import('./src/services/terminal-tier2.ts');
assert.equal(isLocalSession({ kind: 'local' }), true);
assert.equal(isLocalSession({ kind: 'ssh' }), false);
assert.equal(isLocalSession(undefined), false);
assert.equal(localTabTitle('zsh', 'Local Shell'), 'zsh');
assert.equal(localTabTitle('  ', '本机 Shell'), '本机 Shell');
assert.equal(tabColorKey({ id: 0, ip: '', port: 0 }, 'local'), 'local:shell');
assert.notEqual(tabColorKey({ id: 0, ip: 'localhost', port: 22 }, 'ssh'), 'local:shell');

const workspaceSrc = readFileSync(new URL('./src/pages/TerminalWorkspace.tsx', import.meta.url), 'utf8');
const launcherSrc = readFileSync(new URL('./src/components/Terminal/TerminalQuickLauncher.tsx', import.meta.url), 'utf8');
assert.equal(workspaceSrc.includes('startLocalTab'), true);
assert.equal(workspaceSrc.includes('localCapability'), true);
assert.equal(workspaceSrc.includes('terminal-tab-badge'), true);
assert.equal(workspaceSrc.includes('sshConnected'), true);
assert.equal(workspaceSrc.includes('if (isLocalSession(tab)) continue;'), true);
assert.equal(workspaceSrc.includes('disabled={isLocalActive}'), true);
assert.equal(workspaceSrc.includes('disabled={isLocalActive || sshConnected.length < 2}'), true);
assert.equal(terminalEntrySrc.includes("query.get('mode') === 'local'"), true);
assert.equal(terminalEntrySrc.includes('reconnect.hidden = true'), true);
assert.equal(terminalEntrySrc.includes('if (isLocal) return;'), true);
assert.equal(librarySrc.includes('const sshOnlyDisabled = isLocal && tab !== \'commands\';'), true);
assert.equal(launcherSrc.includes('!activeIsLocal'), true);

// SSR 渲染验证本机终端启动入口、本机徽标与 SSH 专属入口禁用状态
const { createRequire } = await import('node:module');
const pathMod = await import('node:path');
const { fileURLToPath } = await import('node:url');
const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const React = require('react');
const { renderToStaticMarkup } = require('react-dom/server');
const frontendDir = pathMod.dirname(fileURLToPath(import.meta.url));
const bundle = await esbuild.build({
  stdin: {
    contents: `
      export { I18nProvider } from './src/i18n/index.tsx';
      export { ToastProvider } from './src/components/common/Toast.tsx';
      export { TerminalQuickLauncher } from './src/components/Terminal/TerminalQuickLauncher.tsx';
      export { TerminalLibrary } from './src/components/Terminal/TerminalLibrary.tsx';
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
const uiMod = { exports: {} };
new Function('exports', 'require', 'module', bundle.outputFiles[0].text)(uiMod.exports, require, uiMod);
const { I18nProvider, ToastProvider, TerminalQuickLauncher, TerminalLibrary } = uiMod.exports;

const storage = { getItem: () => 'zh', setItem: () => {} };
globalThis.localStorage = storage;
globalThis.window = { localStorage: storage };

const launcherHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(
      ToastProvider,
      null,
      React.createElement(TerminalQuickLauncher, {
        tabs: [
          { id: 1, kind: 'local', host: { id: 0, name: 'Local Shell', ip: '', port: 0, user: '' }, phase: 'connected' },
          { id: 2, kind: 'ssh', host: { id: 10, name: 'Prod', ip: '10.0.0.10', port: 22, user: 'ops' }, phase: 'connected' },
        ],
        hosts: [],
        commands: [],
        macros: [{ id: 'm-ssh', name: 'SSHOnlyMacro', scope_type: 'global', run_on_connect: false, steps: [], enabled: true }],
        connected: true,
        activeIsLocal: true,
        localCapability: { supported: true, platform: 'darwin', backend: 'pty', shell: '/bin/zsh' },
        localLabels: { 1: 'zsh' },
        onSelectTab: () => {},
        onOpenHost: () => {},
        onOpenLocal: () => {},
        onRunCommand: () => {},
        onRunMacro: () => {},
        onQuickConnect: () => {},
        close: () => {},
      }),
    ),
  ),
);
assert.equal(launcherHtml.includes('本机终端'), true);
assert.equal(launcherHtml.includes('is-local'), true);
assert.equal(launcherHtml.includes('SSHOnlyMacro'), false);

const libHtml = renderToStaticMarkup(
  React.createElement(
    I18nProvider,
    null,
    React.createElement(
      ToastProvider,
      null,
      React.createElement(TerminalLibrary, {
        view: 'responses',
        setView: () => {},
        commands: [],
        allCommands: [],
        rules: [{ id: 'r1', name: 'ShouldBeHiddenInLocal', pattern: 'pwd', is_regex: false, action_type: 'notify', scope_type: 'global', append_enter: true, one_shot: false, cooldown_ms: 1000, enabled: true }],
        hosts: [],
        groups: [],
        activeGroupIds: [],
        connected: true,
        enabled: false,
        hits: 0,
        pinnedBar: true,
        busy: false,
        error: '',
        isLocal: true,
        onToggle: () => {},
        onBar: () => {},
        onClose: () => {},
        onRun: () => {},
        onSaveCommand: async () => true,
        onSaveRule: async () => true,
        onRemoveCommand: () => {},
        onRemoveRule: () => {},
        onPin: () => {},
        onImport: () => {},
        onExport: () => {},
        onPlaybookCreated: () => {},
        children: React.createElement('div', null, 'playbooks-content'),
      }),
    ),
  ),
);
assert.equal(libHtml.includes('ShouldBeHiddenInLocal'), false);
assert.equal(libHtml.includes('playbooks-content'), false);

delete globalThis.window;
delete globalThis.localStorage;
console.log('Local interactive shell session isolation, badge, and capability checks passed.');

// Browse serialization: keep latest, reject stale results, and allow same-path retry.
const { TerminalBrowseQueue } = await import('./src/services/terminal-browse-queue.ts');
const browseQueue = new TerminalBrowseQueue();
let releaseBrowse;
const browseGate = new Promise(resolve => { releaseBrowse = resolve; });
const browsed = [];
const firstBrowse = browseQueue.run(async () => {
  await browseGate;
  assert.equal(browseQueue.isLatest, false);
  browsed.push('/');
});
await browseQueue.run(async () => { browsed.push('/etc'); });
await browseQueue.run(async () => { browsed.push('/var'); });
releaseBrowse();
await firstBrowse;
assert.deepEqual(browsed, ['/', '/var']);
assert.equal(browseQueue.busy, false);
let attempts = 0;
const retryBrowse = async () => {
  try { if (++attempts === 1) throw new Error('temporary SFTP error'); }
  catch { /* same behavior as silent follow in the component */ }
};
await browseQueue.run(retryBrowse);
await browseQueue.run(retryBrowse);
assert.equal(attempts, 2);
let releaseCancelled;
const cancelGate = new Promise(resolve => { releaseCancelled = resolve; });
const cancelling = browseQueue.run(async () => { await cancelGate; });
await browseQueue.run(async () => { throw new Error('cancelled request ran'); });
browseQueue.cancelPending();
releaseCancelled();
await cancelling;
console.log('SFTP browse serialization, latest target, retry and cancellation passed.');
