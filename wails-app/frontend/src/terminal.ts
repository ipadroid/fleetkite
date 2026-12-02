import { terminalBridge, type TerminalControl, type TerminalReport } from './services/terminal-library';
import { Terminal, type IDecoration } from '@xterm/xterm';
import { SearchAddon } from '@xterm/addon-search';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { terminalPhaseMessage, type TerminalPhase } from './services/terminal';
import { TerminalWorkflow, terminalActionMessage, terminalActionStatus, validTerminalLine, validWorkflow } from './services/terminal-presets';
import { normalizeTerminalAppearance, terminalAppearanceColors, terminalAppearanceFromQuery, terminalAppearanceMessage,
  terminalFontFamilyCSS, terminalLineHeight, type TerminalAppearance } from './services/terminal-appearance';
import { normalizeTerminalPreferences, readTerminalPreferences, terminalPreferencesMessage,
  type TerminalPreferences } from './services/terminal-preferences';
import { shortcutFromKeyboardEvent, terminalMacroShortcutsMessage } from './services/terminal-macros';
import { compileHighlightRules, findHighlightMatches } from './services/terminal-highlight';
import { extractPromptPath, findTerminalURLs, parseOsc7Path, validateExternalURL } from './services/terminal-tier2';
import './terminal.css';
import { sshDiagnostic } from './services/ssh-diagnostics';

const query = new URLSearchParams(location.search);
const isLocal = query.get('mode') === 'local';
const embedded = parent !== window;
document.documentElement.dataset.embedded = String(embedded);
document.documentElement.dataset.sessionKind = isLocal ? 'local' : 'ssh';
const zh = query.get('lang') !== 'en';
document.documentElement.lang = zh ? 'zh' : 'en';
const copy = zh ? {
  reconnect: '重连', disconnect: '断开',
  connecting: isLocal ? '正在启动本机 Shell…' : '正在连接 SSH…',
  ready: '已连接',
  disconnected: isLocal ? '本机 Shell 已退出。' : '已断开。重连将打开新的 SSH 会话。',
  missing: '请从 FleetKite 的资产列表打开终端。',
  expired: isLocal ? '本机终端会话已失效，请重新打开本机终端标签。' : '连接凭证已过期或已在使用，请从 FleetKite 重新打开终端。',
  overflow: '终端来不及处理输出，连接已关闭。', pasteLimit: '粘贴内容超出输入限制，请分段粘贴。',
  menuCopy: '复制', menuPaste: '粘贴', menuCopyLine: '复制当前行', menuSearch: '搜索选中内容',
  menuSelectAll: '全选', menuClear: '清屏', menuExportLog: '导出会话日志',
} : {
  reconnect: 'Reconnect', disconnect: 'Disconnect',
  connecting: isLocal ? 'Starting local shell…' : 'Connecting to SSH…',
  ready: 'Connected',
  disconnected: isLocal ? 'Local shell exited.' : 'Disconnected. Reconnecting opens a new SSH session.',
  missing: 'Open a terminal from FleetKite inventory.',
  expired: isLocal ? 'This local terminal session expired or is inactive. Open a new local shell tab.' : 'This link expired or is already active. Open a new terminal from FleetKite.',
  overflow: 'The terminal could not keep up with output and disconnected.', pasteLimit: 'Paste a smaller selection.',
  menuCopy: 'Copy', menuPaste: 'Paste', menuCopyLine: 'Copy current line', menuSearch: 'Find selection',
  menuSelectAll: 'Select all', menuClear: 'Clear screen', menuExportLog: 'Export session log',
};

const title = document.querySelector<HTMLHeadingElement>('#terminal-title')!;
const status = document.querySelector<HTMLParagraphElement>('#terminal-status')!;
const screen = document.querySelector<HTMLElement>('#terminal-screen')!;
const reconnect = document.querySelector<HTMLButtonElement>('#terminal-reconnect')!;
const disconnect = document.querySelector<HTMLButtonElement>('#terminal-disconnect')!;
const token = location.hash.slice(1);
if (token) history.replaceState(null, '', location.pathname + location.search);
reconnect.textContent = copy.reconnect;
disconnect.textContent = copy.disconnect;
if (isLocal) {
  document.title = zh ? 'FleetKite 本机终端' : 'FleetKite Local Shell';
  title.textContent = document.title;
  reconnect.hidden = true;
  reconnect.disabled = true;
}

let appearance = terminalAppearanceFromQuery(query);
let preferences: TerminalPreferences = embedded ? normalizeTerminalPreferences(null) : readTerminalPreferences();
let registeredMacroShortcuts = new Set<string>();
let compiledHighlight = compileHighlightRules(preferences.highlightRules);
const lineDecorations = new Map<number, IDecoration[]>();
let highlightQueue: number | undefined;
const MAX_HIGHLIGHT_LINES = 320;
const MAX_DECORATION_LINES_CAP = 360;

const initialColors = terminalAppearanceColors(appearance);
const terminal = new Terminal({
  cursorBlink: true,
  scrollback: 3000,
  fontFamily: terminalFontFamilyCSS(appearance.fontFamily),
  fontSize: appearance.fontSize,
  lineHeight: terminalLineHeight,
  minimumContrastRatio: initialColors.minimumContrastRatio,
  theme: initialColors.theme,
  linkHandler: { activate: () => {} },
});
const fit = new FitAddon();
terminal.loadAddon(fit);
const search = new SearchAddon();
terminal.loadAddon(search);
const searchBar = document.querySelector<HTMLElement>('#terminal-search')!;
const searchInput = searchBar.querySelector('input')!;
searchInput.placeholder = zh ? '搜索终端输出' : 'Find in terminal';
searchInput.setAttribute('aria-label', searchInput.placeholder);
const find = (backwards = false, incremental = false) => {
  if (!searchInput.value) { terminal.clearSelection(); return; }
  if (backwards) search.findPrevious(searchInput.value);
  else search.findNext(searchInput.value, { incremental });
};
function closeSearch() {
  searchBar.hidden = true;
  terminal.clearSelection();
  terminal.focus();
}
searchInput.addEventListener('input', () => find(false, true));
searchBar.addEventListener('keydown', event => {
  if (event.key === 'Escape') closeSearch();
  if (event.key === 'Enter') find(event.shiftKey);
});
searchBar.querySelector('#find-prev')!.addEventListener('click', () => find(true));
searchBar.querySelector('#find-next')!.addEventListener('click', () => find());
searchBar.querySelector('#find-close')!.addEventListener('click', closeSearch);
function report(detail: TerminalReport) {
  if (embedded) parent.postMessage({ type: terminalBridge, detail }, '*');
}
function reportSize() {
  report({ kind: 'geometry', cols: terminal.cols, rows: terminal.rows });
}

terminal.open(screen);
const resize = new ResizeObserver(() => fit.fit());
resize.observe(screen);
applyPageColors(initialColors);

function applyPageColors(colors: ReturnType<typeof terminalAppearanceColors>) {
  const root = document.documentElement;
  root.style.setProperty('--terminal-background', colors.background);
  root.style.setProperty('--terminal-foreground', colors.foreground);
  root.style.setProperty('--terminal-border', colors.border);
  root.style.setProperty('--terminal-button', colors.button);
  root.style.colorScheme = colors.colorScheme;
}

function applyAppearance(next: TerminalAppearance) {
  const colorsChanged = next.theme !== appearance.theme
    || next.foreground !== appearance.foreground
    || next.background !== appearance.background;
  const fontChanged = next.fontSize !== appearance.fontSize
    || next.fontFamily !== appearance.fontFamily;
  if (colorsChanged) {
    const colors = terminalAppearanceColors(next);
    terminal.options.minimumContrastRatio = colors.minimumContrastRatio;
    terminal.options.theme = colors.theme;
    applyPageColors(colors);
  }
  if (fontChanged) {
    terminal.options.fontFamily = terminalFontFamilyCSS(next.fontFamily);
    terminal.options.fontSize = next.fontSize;
    fit.fit();
    reportSize();
    // 等待字体度量与 WebKit 布局稳定后再补一次自适应尺寸，避免字号/字体切换后行列错位
    window.requestAnimationFrame(() => {
      fit.fit();
      reportSize();
    });
  }
  if (colorsChanged || fontChanged) {
    terminal.refresh(0, Math.max(0, terminal.rows - 1));
  }
  appearance = next;
}

function clearLineDecorations(row?: number) {
  if (row !== undefined) {
    const existing = lineDecorations.get(row);
    if (existing) {
      for (const item of existing) item.dispose();
      lineDecorations.delete(row);
    }
    return;
  }
  for (const list of lineDecorations.values()) {
    for (const item of list) item.dispose();
  }
  lineDecorations.clear();
}

function decorateLine(absRow: number) {
  clearLineDecorations(absRow);
  const buffer = terminal.buffer.active;
  if (!preferences.highlightEnabled || !compiledHighlight.length || buffer.type !== 'normal') return;
  const bufLine = buffer.getLine(absRow);
  if (!bufLine) return;
  const text = bufLine.translateToString(true);
  if (!text) return;
  const matches = findHighlightMatches(text, compiledHighlight);
  if (!matches.length) return;
  const offset = absRow - (buffer.baseY + buffer.cursorY);
  const created: IDecoration[] = [];
  for (const item of matches) {
    const marker = terminal.registerMarker(offset);
    if (!marker) continue;
    const deco = terminal.registerDecoration({
      marker,
      x: item.x,
      width: item.width,
      foregroundColor: item.foregroundColor,
      backgroundColor: item.backgroundColor,
      layer: 'bottom',
    });
    if (deco) {
      deco.onDispose(() => marker.dispose());
      created.push(deco);
    } else {
      marker.dispose();
    }
  }
  if (created.length) {
    lineDecorations.set(absRow, created);
    if (lineDecorations.size > MAX_DECORATION_LINES_CAP) {
      const oldest = lineDecorations.keys().next().value;
      if (oldest !== undefined) clearLineDecorations(oldest);
    }
  }
}

function refreshHighlights(fullReset = false) {
  if (fullReset) clearLineDecorations();
  const buffer = terminal.buffer.active;
  if (!preferences.highlightEnabled || !compiledHighlight.length || buffer.type !== 'normal') {
    clearLineDecorations();
    return;
  }
  const total = buffer.length;
  const start = Math.max(0, total - MAX_HIGHLIGHT_LINES);
  for (const row of Array.from(lineDecorations.keys())) {
    if (row < start || row >= total) clearLineDecorations(row);
  }
  for (let row = start; row < total; row++) {
    decorateLine(row);
  }
}

function scheduleHighlights() {
  if (highlightQueue !== undefined) return;
  highlightQueue = window.requestAnimationFrame(() => {
    highlightQueue = undefined;
    refreshHighlights(false);
  });
}

function applyPreferences(next: TerminalPreferences) {
  const prevKeepAlive = preferences.keepAliveSeconds;
  const prevRules = JSON.stringify(preferences.highlightRules);
  const prevHlEnabled = preferences.highlightEnabled;
  preferences = next;
  compiledHighlight = compileHighlightRules(next.highlightRules);
  if (!isLocal && next.keepAliveSeconds !== prevKeepAlive && socket?.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({ type: 'keepalive', keepAliveSec: next.keepAliveSeconds }));
  }
  if (next.highlightEnabled !== prevHlEnabled || JSON.stringify(next.highlightRules) !== prevRules) {
    refreshHighlights(true);
  }
}

function copyText(text: string) {
  if (!text) return;
  if (embedded) {
    report({ kind: 'copy', text });
  } else {
    void navigator.clipboard?.writeText(text).catch(() => {});
  }
}

function requestPasteFromHost() {
  if (embedded) {
    report({ kind: 'request-paste' });
    return;
  }
  void navigator.clipboard?.readText().then(text => {
    if (!text) return;
    if (!/[\r\n]/.test(text)) pasteText(text, false);
    else openPasteConfirm(text, false);
  }).catch(() => {});
}

function exportBufferLog(includeTimestamps: boolean) {
  const buffer = terminal.buffer.active;
  const lines: string[] = [];
  let current = '';
  for (let i = 0; i < buffer.length; i++) {
    const line = buffer.getLine(i);
    if (!line) continue;
    const text = line.translateToString(true);
    if (line.isWrapped) {
      current += text;
    } else {
      if (i > 0) lines.push(current);
      current = text;
    }
  }
  if (buffer.length > 0) lines.push(current);
  while (lines.length > 0 && lines[lines.length - 1] === '') lines.pop();
  const header = includeTimestamps ? `# FleetKite Terminal Log Exported at ${new Date().toISOString()}\n` : '';
  const body = header + lines.join('\n') + (lines.length ? '\n' : '');
  report({ kind: 'log-export', text: body });
}

let socket: WebSocket | undefined;
let ready = false;
let expired = !token;
let pendingOutput = 0;
let responsesEnabled = false;
let suppressInput = false;
let localPaste: { text: string; share: boolean } | undefined;
function syncResponses() {
  if (isLocal) return;
  if (ready && socket?.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({ type: 'responses', enabled: responsesEnabled && !workflow.active }));
  }
}
let phase: TerminalPhase = 'connecting';
const encoder = new TextEncoder();
let decoder = new TextDecoder();
const workflow = new TerminalWorkflow(text => send(encoder.encode(text)), state => {
  if (embedded) parent.postMessage({ type: terminalActionStatus, state }, '*');
  syncResponses();
});

function reportPhase(next: TerminalPhase) {
  phase = next;
  if (window.parent !== window) {
    // Wails can host the workspace on a custom scheme. This sends only a status code.
    window.parent.postMessage({ type: terminalPhaseMessage, phase }, '*');
  }
}

function update(message: string) {
  status.textContent = message;
  if (message !== copy.ready && message !== copy.connecting) report({ kind: 'status', text: message });
  reconnect.disabled = isLocal || expired || socket !== undefined;
  disconnect.disabled = socket === undefined;
}

function connect() {
  if (socket || expired) return;
  fit.fit();
  terminal.reset();
  lastReportedCwd = '';
  lastOsc7At = 0;
  decoder = new TextDecoder();
  ready = false;
  const conn = new WebSocket(`ws://${location.host}/terminal/socket`);
  conn.binaryType = 'arraybuffer';
  socket = conn;
  update(copy.connecting);
  reportPhase('connecting');
  conn.onopen = () => {
    conn.send(JSON.stringify(isLocal ? {
      type: 'open',
      token,
      cols: terminal.cols,
      rows: terminal.rows,
    } : {
      type: 'open',
      token,
      cols: terminal.cols,
      rows: terminal.rows,
      enabled: embedded,
      keepAliveSec: preferences.keepAliveSeconds,
    }));
  };
  conn.onmessage = event => {
    if (event.data instanceof ArrayBuffer) {
      const bytes = new Uint8Array(event.data);
      if (pendingOutput + bytes.length > 2 * 1024 * 1024) {
        update(copy.overflow);
        reportPhase('failed');
        conn.close();
        return;
      }
      pendingOutput += bytes.length;
      terminal.write(bytes, () => { pendingOutput -= bytes.length; });
      const text = decoder.decode(bytes, { stream: true });
      if (ready) workflow.receive(text);
      return;
    }
    const message: { type: string; text?: string; stage?: string } = JSON.parse(event.data);
    if (message.type === 'ready') {
      ready = true;
      title.textContent = message.text || (isLocal ? (zh ? 'FleetKite 本机终端' : 'FleetKite Local Shell') : 'FleetKite SSH');
      if (isLocal && message.text) report({ kind: 'session-label', text: message.text });
      update(copy.ready);
      reportPhase('connected');
      reportSize();
      syncResponses();
      if (!embedded) terminal.focus();
    } else if (message.type === 'rtt') {
      report({ kind: 'rtt', ms: Number(message.text) || 0 });
    } else if (message.type === 'response' || message.type === 'response-secret' || message.type === 'response-error') {
      report({ kind: message.type === 'response-error' ? 'error' : message.type, text: message.text ?? '' });
    } else if (message.type === 'macro-state' && message.text) {
      try {
        const parsed = JSON.parse(message.text) as { name?: string; phase?: string; step?: number; total?: number; error?: string };
        report({
          kind: 'macro-state',
          name: parsed.name ?? '',
          phase: parsed.phase ?? 'error',
          step: Number(parsed.step) || 0,
          total: Number(parsed.total) || 0,
          error: parsed.error,
        });
      } catch { /* ignore malformed state */ }
    } else if (message.type === 'zmodem' && message.text) {
      try {
        const parsed = JSON.parse(message.text) as { state?: string; name?: string; error?: string };
        report({
          kind: 'zmodem',
          state: parsed.state ?? 'error',
          name: parsed.name,
          error: parsed.error,
        });
      } catch { /* ignore malformed zmodem event */ }
    } else if (message.type === 'expired') {
      expired = true;
      update(copy.expired);
      reportPhase('expired');
    } else if (message.type === 'exit' || message.type === 'error') {
      ready = false;
      workflow.stop();
      if (isLocal) {
        update(message.text ? `${copy.disconnected}\n${message.text}` : copy.disconnected);
      } else {
        update([sshDiagnostic(message.stage, zh, message.text), message.text].filter(Boolean).join('\n') || copy.disconnected);
      }
      reportPhase(message.type === 'error' ? 'failed' : 'disconnected');
    }
  };
  conn.onclose = () => {
    socket = undefined;
    ready = false;
    workflow.stop();
    const prior = status.textContent;
    update(prior === copy.connecting || prior === copy.ready ? copy.disconnected : prior || copy.disconnected);
    if (phase !== 'expired' && phase !== 'failed') reportPhase('disconnected');
  };
}

function send(bytes: Uint8Array) {
  if (!ready || socket?.readyState !== WebSocket.OPEN) return false;
  if (socket.bufferedAmount + bytes.length > 256 * 1024) {
    update(copy.pasteLimit);
    return false;
  }
  for (let offset = 0; offset < bytes.length; offset += 16 * 1024) {
    socket.send(bytes.subarray(offset, offset + 16 * 1024));
  }
  return true;
}

window.addEventListener('message', event => {
  if (parent === window || event.source !== parent || !token || event.data?.token !== token) return;
  if (event.data.type === terminalAppearanceMessage) {
    applyAppearance(normalizeTerminalAppearance(event.data.appearance));
    return;
  }
  if (event.data.type === terminalPreferencesMessage) {
    applyPreferences(normalizeTerminalPreferences(event.data.preferences));
    return;
  }
  if (!isLocal && event.data.type === terminalMacroShortcutsMessage && Array.isArray(event.data.shortcuts)) {
    registeredMacroShortcuts = new Set(event.data.shortcuts.filter((item: unknown): item is string => typeof item === 'string'));
    return;
  }
  if (event.data.type === terminalBridge) {
    const detail: TerminalControl = event.data.detail;
    if (detail.kind === 'disconnect') socket?.close(1000);
    if (detail.kind === 'focus') { fit.fit(); reportSize(); terminal.focus(); }
    if (detail.kind === 'clear') { terminal.clear(); clearLineDecorations(); terminal.focus(); }
    if (detail.kind === 'select-all') { terminal.selectAll(); }
    if (detail.kind === 'copy-selection') {
      const sel = terminal.getSelection();
      if (sel) copyText(sel);
    }
    if (detail.kind === 'export-log') {
      exportBufferLog(detail.includeTimestamps);
    }
    if (!isLocal && detail.kind === 'keepalive' && socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'keepalive', keepAliveSec: detail.seconds }));
    }
    if (!isLocal && detail.kind === 'macro-run' && socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'macro-run', text: detail.id }));
    }
    if (!isLocal && detail.kind === 'macro-stop' && socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'macro-stop' }));
    }
    if (!isLocal && detail.kind === 'responses') { responsesEnabled = detail.enabled; syncResponses(); }
    if (!ready) return;
    if (detail.kind === 'paste') {
      if (/[\r\n]/.test(detail.text)) openPasteConfirm(detail.text, false);
      else pasteText(detail.text, false);
    }
    if (!isLocal && detail.kind === 'approve') socket?.send(JSON.stringify({ type: 'response-approve', text: detail.id }));
    if (detail.kind === 'input') {
      workflow.stop();
      send(detail.binary ? Uint8Array.from(detail.data, value => value.charCodeAt(0) & 255) : encoder.encode(detail.data));
    }
    if (detail.kind === 'quick' && detail.text.trim() &&
      validTerminalLine(detail.text.replace(/\n/g, ''), 8192) && detail.text.length <= 8192) {
      workflow.stop();
      const multi = detail.text.includes('\n');
      if (!detail.execute && multi && !terminal.modes.bracketedPasteMode) {
        report({ kind: 'error', text: zh ? '当前程序未启用括号粘贴，无法安全地仅填入多行指令。'
          : 'The current program does not support bracketed paste, so multiline insertion is unavailable.' });
        return;
      }
      if (multi && terminal.modes.bracketedPasteMode) {
        suppressInput = true;
        try { terminal.paste(detail.text); } finally { suppressInput = false; }
        if (detail.execute) send(encoder.encode('\r'));
      } else {
        send(encoder.encode(detail.text.replace(/\n/g, '\r') + (detail.execute ? '\r' : '')));
      }
      if (!detail.execute && Number.isInteger(detail.left) && detail.left > 0 && detail.left <= 8192) {
        send(encoder.encode('\x1b[D'.repeat(detail.left)));
      }
    }
    return;
  }
  if (event.data.type !== terminalActionMessage) return;
  const action = event.data.action;
  if (action?.kind === 'stop') workflow.stop();
  if (!ready || workflow.active) return;
  if (action?.kind === 'command' && validTerminalLine(action.command, 4096) && action.command.trim()) {
    send(encoder.encode(action.command + (action.execute === true ? '\r' : '')));
    terminal.focus();
  } else if (!isLocal && action?.kind === 'workflow' && validWorkflow(action.command, action.steps)) {
    socket?.send(JSON.stringify({ type: 'responses', enabled: false }));
    workflow.start(action.command, action.steps);
  }
});

function interactiveInput(data: string, binary: boolean) {
  if (!ready) return;
  workflow.stop();
  const bytes = binary ? Uint8Array.from(data, value => value.charCodeAt(0) & 255) : encoder.encode(data);
  if (!send(bytes) || suppressInput) return;
  if (localPaste?.share) report({ kind: 'paste', text: localPaste.text });
  else if (!localPaste) report({ kind: 'input', data, binary });
}

function pasteText(text: string, share: boolean) {
  localPaste = { text, share };
  try { terminal.paste(text); } finally { localPaste = undefined; }
}

let lastReportedCwd = '';
let lastOsc7At = 0;
let cwdFallbackTimer: number | undefined;

function emitCwd(nextPath: string | null, fromOsc7: boolean) {
  if (!nextPath) return;
  if (fromOsc7) lastOsc7At = Date.now();
  if (!fromOsc7 && nextPath === lastReportedCwd) return;
  lastReportedCwd = nextPath;
  report({ kind: 'cwd', text: nextPath });
}

terminal.parser.registerOscHandler(7, data => {
  emitCwd(parseOsc7Path(data), true);
  return false;
});

const urlTooltip = document.createElement('div');
urlTooltip.className = 'terminal-url-tooltip';
urlTooltip.hidden = true;
document.body.appendChild(urlTooltip);

function hideUrlTooltip() {
  urlTooltip.hidden = true;
}

terminal.registerLinkProvider({
  provideLinks(bufferLineNumber, callback) {
    const line = terminal.buffer.active.getLine(bufferLineNumber - 1)?.translateToString(true) ?? '';
    if (!line || !/https?:\/\//i.test(line)) {
      callback(undefined);
      return;
    }
    const matches = findTerminalURLs(line);
    if (!matches.length) {
      callback(undefined);
      return;
    }
    const hint = zh ? '⌘/Ctrl + 点击打开链接' : '⌘/Ctrl + Click to open link';
    callback(matches.map(item => ({
      range: {
        start: { x: item.startCol, y: bufferLineNumber },
        end: { x: item.endCol, y: bufferLineNumber },
      },
      text: item.url,
      hover(event) {
        urlTooltip.textContent = `${hint} · ${item.url}`;
        urlTooltip.hidden = false;
        const left = Math.max(8, Math.min(event.clientX + 10, window.innerWidth - 280));
        const top = Math.max(8, event.clientY - 30);
        urlTooltip.style.left = `${left}px`;
        urlTooltip.style.top = `${top}px`;
      },
      leave() {
        hideUrlTooltip();
      },
      activate(event, text) {
        hideUrlTooltip();
        if (!(event.metaKey || event.ctrlKey)) return;
        const safe = validateExternalURL(text);
        if (!safe) return;
        if (embedded) {
          report({ kind: 'open-url', text: safe });
        } else {
          window.open(safe, '_blank', 'noopener,noreferrer');
        }
      },
    })));
  },
});
window.addEventListener('blur', hideUrlTooltip);

function scheduleCwdFallback() {
  if (cwdFallbackTimer !== undefined) window.clearTimeout(cwdFallbackTimer);
  cwdFallbackTimer = window.setTimeout(() => {
    cwdFallbackTimer = undefined;
    if (Date.now() - lastOsc7At < 1500) return;
    const buffer = terminal.buffer.active;
    if (buffer.type !== 'normal') return;
    const line = buffer.getLine(buffer.baseY + buffer.cursorY)?.translateToString(true) ?? '';
    const candidate = extractPromptPath(line);
    if (candidate) emitCwd(candidate, false);
  }, 260);
}

terminal.onData(data => interactiveInput(data, false));
terminal.onBinary(data => interactiveInput(data, true));
terminal.onWriteParsed(() => {
  scheduleHighlights();
  scheduleCwdFallback();
});
terminal.buffer.onBufferChange(() => refreshHighlights(true));
let selectionCopyTimer: number | undefined;
terminal.onSelectionChange(() => {
  if (!preferences.copyOnSelect) return;
  window.clearTimeout(selectionCopyTimer);
  selectionCopyTimer = window.setTimeout(() => {
    const selected = terminal.getSelection();
    if (selected) copyText(selected);
  }, 120);
});
terminal.onResize(({ cols, rows }) => {
  reportSize();
  if (socket?.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({ type: 'resize', cols: Math.min(500, cols), rows: Math.min(300, rows) }));
  }
});
screen.addEventListener('focusin', () => report({ kind: 'focus' }));
terminal.attachCustomKeyEventHandler(event => {
  if (event.type !== 'keydown') return true;
  if (embedded && registeredMacroShortcuts.size > 0) {
    const shortcut = shortcutFromKeyboardEvent(event);
    if (shortcut && registeredMacroShortcuts.has(shortcut)) {
      event.preventDefault();
      report({ kind: 'macro-shortcut', text: shortcut });
      return false;
    }
  }
  const key = event.key.toLowerCase();
  if (!(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey) return true;
  if (key === 'f') {
    event.preventDefault();
    searchBar.hidden = false;
    searchInput.focus();
    searchInput.select();
    return false;
  }
  if (embedded && (key === 'b' || key === 'k')) {
    event.preventDefault();
    report({ kind: 'shortcut', key });
    return false;
  }
  return true;
});

const pasteDialog = document.querySelector<HTMLDialogElement>('#terminal-paste')!;
const pasteTitle = pasteDialog.querySelector('strong')!;
const pastePreview = pasteDialog.querySelector('pre')!;
const confirmPaste = pasteDialog.querySelector<HTMLButtonElement>('#confirm-paste')!;
confirmPaste.textContent = zh ? '粘贴' : 'Paste';
const cancelPaste = pasteDialog.querySelector<HTMLButtonElement>('#cancel-paste')!;
cancelPaste.textContent = zh ? '取消' : 'Cancel';
let pendingPaste = '';
let pendingPasteShare = true;
function openPasteConfirm(text: string, share: boolean) {
  pendingPaste = text;
  pendingPasteShare = share;
  const count = text.split(/\r\n|[\r\n]/).length;
  pasteTitle.textContent = zh ? `粘贴 ${count} 行到终端？` : `Paste ${count} lines into the terminal?`;
  pastePreview.textContent = text.slice(0, 1600) + (text.length > 1600 ? '…' : '');
  if (!pasteDialog.open) pasteDialog.showModal();
  cancelPaste.focus();
}
screen.addEventListener('paste', event => {
  const text = event.clipboardData?.getData('text/plain') ?? '';
  if (!text) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  if (!/[\r\n]/.test(text)) { pasteText(text, true); return; }
  openPasteConfirm(text, true);
}, true);
cancelPaste.addEventListener('click', () => pasteDialog.close());
confirmPaste.addEventListener('click', () => {
  const text = pendingPaste;
  const share = pendingPasteShare;
  pasteDialog.close();
  pasteText(text, share);
});
pasteDialog.addEventListener('close', () => { pendingPaste = ''; pastePreview.textContent = ''; terminal.focus(); });

const contextMenu = document.querySelector<HTMLElement>('#terminal-context-menu')!;
const menuCopyLabels: Record<string, string> = {
  copy: copy.menuCopy,
  paste: copy.menuPaste,
  'copy-line': copy.menuCopyLine,
  search: copy.menuSearch,
  'select-all': copy.menuSelectAll,
  clear: copy.menuClear,
  'export-log': copy.menuExportLog,
};
for (const button of contextMenu.querySelectorAll<HTMLButtonElement>('button[data-cmd]')) {
  const cmd = button.dataset.cmd ?? '';
  if (menuCopyLabels[cmd]) button.textContent = menuCopyLabels[cmd];
}
function hideContextMenu() {
  contextMenu.hidden = true;
}
screen.addEventListener('contextmenu', event => {
  event.preventDefault();
  const selection = terminal.getSelection();
  if (preferences.rightClickMode === 'paste') {
    hideContextMenu();
    if (selection) {
      copyText(selection);
      terminal.clearSelection();
    } else if (ready) {
      requestPasteFromHost();
    }
    return;
  }
  const hasSelection = selection.length > 0;
  for (const button of contextMenu.querySelectorAll<HTMLButtonElement>('button[data-cmd]')) {
    const cmd = button.dataset.cmd;
    if (cmd === 'copy' || cmd === 'search') button.disabled = !hasSelection;
    else if (cmd === 'paste') button.disabled = !ready;
    else button.disabled = false;
  }
  contextMenu.hidden = false;
  const rect = contextMenu.getBoundingClientRect();
  const left = Math.max(6, Math.min(event.clientX, window.innerWidth - rect.width - 6));
  const top = Math.max(6, Math.min(event.clientY, window.innerHeight - rect.height - 6));
  contextMenu.style.left = `${left}px`;
  contextMenu.style.top = `${top}px`;
});
contextMenu.addEventListener('click', event => {
  const target = (event.target as HTMLElement).closest<HTMLButtonElement>('button[data-cmd]');
  if (!target || target.disabled) return;
  const cmd = target.dataset.cmd;
  hideContextMenu();
  if (cmd === 'copy') {
    copyText(terminal.getSelection());
    terminal.focus();
  } else if (cmd === 'paste') {
    requestPasteFromHost();
  } else if (cmd === 'copy-line') {
    const buffer = terminal.buffer.active;
    const line = buffer.getLine(buffer.baseY + buffer.cursorY)?.translateToString(true) ?? '';
    if (line) copyText(line);
    terminal.focus();
  } else if (cmd === 'search') {
    const selected = terminal.getSelection().trim();
    searchBar.hidden = false;
    if (selected) searchInput.value = selected.slice(0, 200);
    searchInput.focus();
    searchInput.select();
    if (searchInput.value) find(false, false);
  } else if (cmd === 'select-all') {
    terminal.selectAll();
    terminal.focus();
  } else if (cmd === 'clear') {
    terminal.clear();
    clearLineDecorations();
    terminal.focus();
  } else if (cmd === 'export-log') {
    exportBufferLog(preferences.logTimestamps);
    terminal.focus();
  }
});
window.addEventListener('pointerdown', event => {
  if (!contextMenu.hidden && !contextMenu.contains(event.target as Node)) hideContextMenu();
});
window.addEventListener('blur', hideContextMenu);
window.addEventListener('keydown', event => {
  if (event.key === 'Escape' && !contextMenu.hidden) {
    event.preventDefault();
    hideContextMenu();
    terminal.focus();
  }
});
reconnect.addEventListener('click', () => {
  if (!isLocal) connect();
});
disconnect.addEventListener('click', () => {
  update(copy.disconnected);
  socket?.close(1000);
});
window.addEventListener('pagehide', () => socket?.close(1000));
// 通知父窗口终端脚本与消息监听已就绪，便于立即同步当前外观配置
report({ kind: 'ready' });
if (token) connect();
else update(copy.missing);
