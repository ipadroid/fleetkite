export interface TabColorPreset {
  id: string;
  color: string;
  labelZh: string;
  labelEn: string;
}

export const tabColorPresets: TabColorPreset[] = [
  { id: 'prod', color: '#ef4444', labelZh: '生产 · 红', labelEn: 'Prod · Red' },
  { id: 'stage', color: '#f59e0b', labelZh: '预发 · 橙', labelEn: 'Stage · Amber' },
  { id: 'test', color: '#3b82f6', labelZh: '测试 · 蓝', labelEn: 'Test · Blue' },
  { id: 'dev', color: '#10b981', labelZh: '开发 · 绿', labelEn: 'Dev · Green' },
  { id: 'ops', color: '#8b5cf6', labelZh: '运维 · 紫', labelEn: 'Ops · Purple' },
];

const tabColorsStorageKey = 'fleetkite.terminal.tabColors';

export function tabColorKey(host: { id: number; ip: string; port?: number }, kind: 'ssh' | 'local' = 'ssh'): string {
  if (kind === 'local') return 'local:shell';
  return host.id > 0 ? `host:${host.id}` : `adhoc:${host.ip}:${host.port || 22}`;
}

export function readTabColors(): Record<string, string> {
  try {
    const raw = JSON.parse(localStorage.getItem(tabColorsStorageKey) || '{}');
    if (!raw || typeof raw !== 'object') return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
      if (typeof v === 'string' && /^#[0-9a-f]{6}$/i.test(v)) {
        out[k] = v.toLowerCase();
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function writeTabColor(key: string, color?: string): Record<string, string> {
  const current = readTabColors();
  if (!color) {
    delete current[key];
  } else if (/^#[0-9a-f]{6}$/i.test(color)) {
    current[key] = color.toLowerCase();
  }
  try {
    localStorage.setItem(tabColorsStorageKey, JSON.stringify(current));
  } catch { /* Ignore storage quota errors */ }
  return current;
}

/**
 * 解析终端 OSC 7 上报的工作目录 URI（file://hostname/path/to/dir）。
 */
export function parseOsc7Path(data: string): string | null {
  const trimmed = data.trim();
  if (!trimmed) return null;
  if (!trimmed.toLowerCase().startsWith('file://')) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'file:') return null;
    const decoded = decodeURIComponent(parsed.pathname || '');
    if (!decoded.startsWith('/')) return null;
    return decoded.length > 1 ? decoded.replace(/\/+$/, '') : '/';
  } catch {
    return null;
  }
}

/**
 * 在远端 shell 未开启 OSC 7 时的保守提示符绝对路径提取，仅识别明确以 `/` 开头的路径。
 */
export function extractPromptPath(line: string): string | null {
  const trimmed = line.trim();
  if (!trimmed || trimmed.length > 240) return null;
  // 匹配 `user@host:/abs/path$ ` 或 `user@host:/abs/path# `
  const colonMatch = trimmed.match(/^[^\s@:]+@[^\s@:]+:(\/[^\s$#%>]*)\s*[$#%>]\s*$/);
  if (colonMatch?.[1]) {
    const p = colonMatch[1];
    return p.length > 1 ? p.replace(/\/+$/, '') : '/';
  }
  // 匹配 `[user@host /abs/path]# ` 或 `[user@host /abs/path]$ `
  const bracketMatch = trimmed.match(/^\[[^\s@\]]+@[^\s\]]+\s+(\/[^\s\]]*)\]\s*[$#%>]\s*$/);
  if (bracketMatch?.[1]) {
    const p = bracketMatch[1];
    return p.length > 1 ? p.replace(/\/+$/, '') : '/';
  }
  return null;
}

/**
 * 不可变地将列表中的 fromId 元素移动到 toId 所在位置。
 */
export function reorderById<T>(items: T[], fromId: number, toId: number, getId: (item: T) => number): T[] {
  if (fromId === toId) return items;
  const fromIndex = items.findIndex(item => getId(item) === fromId);
  const toIndex = items.findIndex(item => getId(item) === toId);
  if (fromIndex < 0 || toIndex < 0 || fromIndex === toIndex) return items;
  const next = items.slice();
  const [moved] = next.splice(fromIndex, 1);
  next.splice(toIndex, 0, moved);
  return next;
}

/**
 * 在快速启动器中识别临时连接目标表达式，例如 `root@10.0.0.5:2222`、`ubuntu@db.internal`、`192.168.1.2:22`。
 */
export function parseQuickConnectQuery(raw: string): { user?: string; host: string; port?: number } | null {
  const trimmed = raw.trim().replace(/^ssh:\/\//i, '');
  if (!trimmed || /\s/.test(trimmed)) return null;
  let user: string | undefined;
  let rest = trimmed;
  const at = rest.lastIndexOf('@');
  if (at >= 0) {
    user = rest.slice(0, at).trim();
    rest = rest.slice(at + 1).trim();
    if (!user || !rest) return null;
  }
  let host = rest;
  let port: number | undefined;
  if (rest.startsWith('[')) {
    const match = rest.match(/^\[([^\]]+)\](?::(\d+))?$/);
    if (!match) return null;
    host = match[1];
    if (match[2]) port = Number(match[2]);
  } else if (rest.includes(':')) {
    const parts = rest.split(':');
    if (parts.length !== 2 || !parts[0] || !/^\d+$/.test(parts[1])) return null;
    host = parts[0];
    port = Number(parts[1]);
  } else if (!user) {
    // 无 @ 且无 : 时，仅匹配明确的 IPv4 或含点的主机名，避免普通指令关键字误触发
    const isIPv4 = /^(?:\d{1,3}\.){3}\d{1,3}$/.test(rest);
    const isFqdn = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$/i.test(rest);
    if (!isIPv4 && !isFqdn) return null;
  }
  if (port !== undefined && (!Number.isInteger(port) || port < 1 || port > 65535)) return null;
  if (!host || !/^[a-z0-9._:-]+$/i.test(host)) return null;
  return { user, host, port };
}

export function formatMetricBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'K', 'M', 'G', 'T'];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  return `${value >= 10 || idx === 0 ? value.toFixed(0) : value.toFixed(1)}${units[idx]}`;
}

export function formatMetricRate(bps: number): string {
  return `${formatMetricBytes(bps)}/s`;
}

export function formatUptimeShort(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '—';
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const mins = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}

export function metricSeverity(percent: number): 'normal' | 'warn' | 'danger' {
  if (percent >= 90) return 'danger';
  if (percent >= 80) return 'warn';
  return 'normal';
}

/**
 * 严格校验终端内点击打开的外部 URL，仅放行 http: / https: 协议。
 */
export function validateExternalURL(raw: string): string | null {
  try {
    const parsed = new URL(raw.trim());
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    if (!parsed.hostname) return null;
    return parsed.toString();
  } catch {
    return null;
  }
}

function charCellWidth(codePoint: number): number {
  if (codePoint === 0) return 0;
  if (codePoint < 0x20 || (codePoint >= 0x7f && codePoint < 0xa0)) return 0;
  if (
    (codePoint >= 0x1100 && codePoint <= 0x115f) ||
    (codePoint >= 0x2e80 && codePoint <= 0x303e) ||
    (codePoint >= 0x3041 && codePoint <= 0x33ff) ||
    (codePoint >= 0x3400 && codePoint <= 0x4dbf) ||
    (codePoint >= 0x4e00 && codePoint <= 0xa4cf) ||
    (codePoint >= 0xac00 && codePoint <= 0xd7a3) ||
    (codePoint >= 0xf900 && codePoint <= 0xfaff) ||
    (codePoint >= 0xfe10 && codePoint <= 0xfe6f) ||
    (codePoint >= 0xff01 && codePoint <= 0xff60) ||
    (codePoint >= 0xffe0 && codePoint <= 0xffe6) ||
    (codePoint >= 0x1f300 && codePoint <= 0x1faff) ||
    (codePoint >= 0x20000 && codePoint <= 0x2fffd)
  ) {
    return 2;
  }
  return 1;
}

function trimTrailingPunctuation(raw: string): string {
  let url = raw;
  while (url.length > 0) {
    const last = url[url.length - 1];
    if ('.,;:!?'.includes(last)) {
      url = url.slice(0, -1);
      continue;
    }
    if (last === ')' || last === ']' || last === '}') {
      const open = last === ')' ? '(' : last === ']' ? '[' : '{';
      let opens = 0;
      let closes = 0;
      for (const ch of url) {
        if (ch === open) opens++;
        else if (ch === last) closes++;
      }
      if (closes > opens) {
        url = url.slice(0, -1);
        continue;
      }
    }
    break;
  }
  return url;
}

export interface TerminalURLMatch {
  url: string;
  startCol: number; // 1-based xterm column
  endCol: number;   // 1-based inclusive xterm column
}

/**
 * 在单行终端文本中识别所有 http(s):// 链接，返回考虑宽字符偏移的 1-based 列范围。
 */
export function findTerminalURLs(line: string): TerminalURLMatch[] {
  const results: TerminalURLMatch[] = [];
  const pattern = /https?:\/\/[^\s<>"'`]+/gi;
  let match: RegExpExecArray | null;
  while ((match = pattern.exec(line)) !== null) {
    const trimmed = trimTrailingPunctuation(match[0]);
    const safe = validateExternalURL(trimmed);
    if (!safe) continue;
    let col = 1;
    let idx = 0;
    while (idx < match.index) {
      const cp = line.codePointAt(idx) ?? 0;
      col += charCellWidth(cp);
      idx += cp > 0xffff ? 2 : 1;
    }
    let width = 0;
    let tIdx = 0;
    while (tIdx < trimmed.length) {
      const cp = trimmed.codePointAt(tIdx) ?? 0;
      width += charCellWidth(cp);
      tIdx += cp > 0xffff ? 2 : 1;
    }
    if (width > 0) {
      results.push({ url: safe, startCol: col, endCol: col + width - 1 });
    }
  }
  return results;
}
