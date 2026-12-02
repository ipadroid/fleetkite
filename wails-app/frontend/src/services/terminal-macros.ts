import type { Scope } from './terminal-library';

function randomHexID(): string {
  return Array.from(crypto.getRandomValues(new Uint32Array(3)), value => value.toString(16)).join('-');
}

export interface TerminalMacroStep {
  id: string;
  expect?: string;
  is_regex: boolean;
  action_type: 'send_text' | 'send_secret' | 'run_command';
  send_text?: string;
  secret_ref?: number;
  command_id?: string;
  append_enter: boolean;
  delay_ms?: number;
  timeout_sec: number;
}

export interface TerminalMacro extends Scope {
  id: string;
  name: string;
  shortcut?: string;
  run_on_connect: boolean;
  steps: TerminalMacroStep[];
  enabled: boolean;
}

export interface TerminalMacroState {
  name: string;
  phase: 'running' | 'done' | 'timeout' | 'stopped' | 'error' | string;
  step: number;
  total: number;
  error?: string;
}

export const terminalMacroShortcutsMessage = 'fleetkite:terminal-macro-shortcuts';

const modifierKeys = new Set(['Control', 'Meta', 'Alt', 'Shift']);

function normalizeKeyToken(rawKey: string, rawCode?: string): string {
  if (rawCode && /^Digit([0-9])$/.test(rawCode)) return rawCode.slice(5);
  if (rawCode && /^Key([A-Z])$/.test(rawCode)) return rawCode.slice(3);
  if (/^F([1-9]|1[0-2])$/i.test(rawKey)) return rawKey.toUpperCase();
  if (rawKey.length === 1 && /^[a-z0-9]$/i.test(rawKey)) return rawKey.toUpperCase();
  return '';
}

// 将键盘事件标准化为跨平台快捷键字符串（如 Mod+Shift+1 或 Alt+Shift+1）
export function shortcutFromKeyboardEvent(event: {
  key: string;
  code?: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}): string {
  if (modifierKeys.has(event.key)) return '';
  const hasMod = event.metaKey || event.ctrlKey;
  if (!hasMod && !event.altKey) return '';
  const token = normalizeKeyToken(event.key, event.code);
  if (!token) return '';
  // 避免覆盖基础编辑快捷键（无 Shift 时的 Mod+C/V/X/A/Z/F/B/K）
  if (hasMod && !event.altKey && !event.shiftKey) return '';
  const parts: string[] = [];
  if (hasMod) parts.push('Mod');
  if (event.altKey) parts.push('Alt');
  if (event.shiftKey) parts.push('Shift');
  parts.push(token);
  return parts.join('+');
}

export function normalizeMacroShortcut(value: string | undefined): string {
  if (!value) return '';
  const tokens = value.split('+').map(part => part.trim()).filter(Boolean);
  let mod = false;
  let alt = false;
  let shift = false;
  let key = '';
  for (const token of tokens) {
    const lower = token.toLowerCase();
    if (lower === 'mod' || lower === 'cmd' || lower === 'meta' || lower === 'ctrl' || lower === 'control') mod = true;
    else if (lower === 'alt' || lower === 'option') alt = true;
    else if (lower === 'shift') shift = true;
    else key = normalizeKeyToken(token);
  }
  if (!key || (!mod && !alt) || (mod && !alt && !shift)) return '';
  const out: string[] = [];
  if (mod) out.push('Mod');
  if (alt) out.push('Alt');
  if (shift) out.push('Shift');
  out.push(key);
  return out.join('+');
}

export function displayMacroShortcut(shortcut: string | undefined): string {
  const norm = normalizeMacroShortcut(shortcut);
  if (!norm) return '';
  const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent || '');
  return norm.replace(/^Mod\b/, isMac ? '⌘' : 'Ctrl').replace(/\bAlt\b/, isMac ? '⌥' : 'Alt');
}

export function findShortcutConflict(macros: TerminalMacro[], shortcut: string, excludeId?: string): TerminalMacro | undefined {
  const target = normalizeMacroShortcut(shortcut);
  if (!target) return undefined;
  return macros.find(item => item.id !== excludeId && normalizeMacroShortcut(item.shortcut) === target);
}

export function newMacroStep(): TerminalMacroStep {
  return {
    id: `step-${randomHexID()}`,
    expect: '',
    is_regex: false,
    action_type: 'send_text',
    send_text: '',
    append_enter: true,
    delay_ms: 0,
    timeout_sec: 10,
  };
}

export function newTerminalMacro(): TerminalMacro {
  return {
    id: `macro-${randomHexID()}`,
    name: '',
    scope_type: 'global',
    shortcut: '',
    run_on_connect: false,
    steps: [newMacroStep()],
    enabled: true,
  };
}
