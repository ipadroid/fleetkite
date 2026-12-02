export type RightClickMode = 'menu' | 'paste';

export interface TerminalHighlightRule {
  id: string;
  name: string;
  pattern: string;
  foreground?: string;
  background?: string;
  enabled: boolean;
}

export interface TerminalPreferences {
  copyOnSelect: boolean;
  rightClickMode: RightClickMode;
  keepAliveSeconds: number;
  autoReconnect: boolean;
  autoReconnectMaxAttempts: number;
  highlightEnabled: boolean;
  highlightRules: TerminalHighlightRule[];
  logTimestamps: boolean;
  followCwd: boolean;
  showMonitorBar: boolean;
}

export const terminalPreferencesKey = 'fleetkite.terminal.preferences';
export const terminalPreferencesMessage = 'fleetkite:terminal-preferences';
export const keepAliveOptions = [0, 15, 30, 60] as const;

export const defaultHighlightRules: TerminalHighlightRule[] = [
  {
    id: 'builtin-error',
    name: 'ERROR / FATAL / Exception',
    pattern: '\\b(?:ERROR|FATAL|PANIC|CRITICAL|Exception)\\b',
    foreground: '#ffffff',
    background: '#b91c1c',
    enabled: true,
  },
  {
    id: 'builtin-warn',
    name: 'WARN / WARNING',
    pattern: '\\bWARN(?:ING)?\\b',
    foreground: '#1f2937',
    background: '#f59e0b',
    enabled: true,
  },
  {
    id: 'builtin-ipv4',
    name: 'IPv4 Address',
    pattern: '\\b(?:25[0-5]|2[0-4]\\d|1?\\d?\\d)(?:\\.(?:25[0-5]|2[0-4]\\d|1?\\d?\\d)){3}\\b',
    foreground: '#0f172a',
    background: '#7dd3fc',
    enabled: true,
  },
  {
    id: 'builtin-http',
    name: 'HTTP 4xx / 5xx',
    pattern: '\\b(?:HTTP/\\d\\.\\d\\s+|status[=:]\\s*)[45]\\d{2}\\b',
    foreground: '#ffffff',
    background: '#9f1239',
    enabled: false,
  },
];

export const defaultTerminalPreferences: TerminalPreferences = {
  copyOnSelect: false,
  rightClickMode: 'menu',
  keepAliveSeconds: 15,
  autoReconnect: false,
  autoReconnectMaxAttempts: 3,
  highlightEnabled: true,
  highlightRules: defaultHighlightRules.map(rule => ({ ...rule })),
  logTimestamps: true,
  followCwd: false,
  showMonitorBar: false,
};

function strictHexColor(value: unknown): string | undefined {
  return typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value.trim()) ? value.trim().toLowerCase() : undefined;
}

function normalizeKeepAlive(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return defaultTerminalPreferences.keepAliveSeconds;
  if (value <= 0) return 0;
  return Math.max(5, Math.min(300, Math.round(value)));
}

export function normalizeHighlightRule(value: unknown, index = 0): TerminalHighlightRule | undefined {
  if (!value || typeof value !== 'object') return undefined;
  const raw = value as Partial<TerminalHighlightRule>;
  const pattern = typeof raw.pattern === 'string' ? raw.pattern.trim().slice(0, 256) : '';
  if (!pattern) return undefined;
  const foreground = strictHexColor(raw.foreground);
  const background = strictHexColor(raw.background);
  if (!foreground && !background) return undefined;
  const id = typeof raw.id === 'string' && raw.id.trim() ? raw.id.trim().slice(0, 64) : `hl-${index + 1}`;
  const name = typeof raw.name === 'string' && raw.name.trim() ? raw.name.trim().slice(0, 80) : pattern;
  return {
    id,
    name,
    pattern,
    ...(foreground ? { foreground } : {}),
    ...(background ? { background } : {}),
    enabled: raw.enabled !== false,
  };
}

export function normalizeTerminalPreferences(value: unknown): TerminalPreferences {
  const raw = value && typeof value === 'object' ? value as Partial<TerminalPreferences> : {};
  const rulesProvided = Array.isArray(raw.highlightRules);
  const highlightRules = rulesProvided
    ? (raw.highlightRules ?? []).slice(0, 32).map((item, idx) => normalizeHighlightRule(item, idx)).filter((item): item is TerminalHighlightRule => !!item)
    : defaultHighlightRules.map(rule => ({ ...rule }));
  return {
    copyOnSelect: raw.copyOnSelect === true,
    rightClickMode: raw.rightClickMode === 'paste' ? 'paste' : 'menu',
    keepAliveSeconds: normalizeKeepAlive(raw.keepAliveSeconds),
    autoReconnect: raw.autoReconnect === true,
    autoReconnectMaxAttempts: typeof raw.autoReconnectMaxAttempts === 'number' && Number.isFinite(raw.autoReconnectMaxAttempts)
      ? Math.max(1, Math.min(10, Math.round(raw.autoReconnectMaxAttempts)))
      : defaultTerminalPreferences.autoReconnectMaxAttempts,
    highlightEnabled: raw.highlightEnabled !== false,
    highlightRules,
    logTimestamps: raw.logTimestamps !== false,
    followCwd: raw.followCwd === true,
    showMonitorBar: raw.showMonitorBar === true,
  };
}

export function readTerminalPreferences(): TerminalPreferences {
  try {
    return normalizeTerminalPreferences(JSON.parse(localStorage.getItem(terminalPreferencesKey) || 'null'));
  } catch {
    return normalizeTerminalPreferences(null);
  }
}

export function saveTerminalPreferences(preferences: TerminalPreferences): TerminalPreferences {
  const next = normalizeTerminalPreferences(preferences);
  try {
    localStorage.setItem(terminalPreferencesKey, JSON.stringify(next));
  } catch { /* Keep in-memory session preferences. */ }
  return next;
}
