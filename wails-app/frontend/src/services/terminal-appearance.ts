import type { ITheme } from '@xterm/xterm';

export const terminalThemes = ['graphite', 'ocean', 'paper', 'classic'] as const;
export type TerminalTheme = typeof terminalThemes[number];

export const terminalFontFamilies = ['system', 'menlo', 'monaco', 'courier'] as const;
export type TerminalFontFamily = typeof terminalFontFamilies[number];

export interface TerminalAppearance {
  theme: TerminalTheme;
  fontSize: number;
  fontFamily?: TerminalFontFamily;
  foreground?: string;
  background?: string;
}

export const terminalAppearanceKey = 'fleetkite.terminal.appearance';
export const terminalAppearanceMessage = 'fleetkite:terminal-appearance';
export const defaultTerminalAppearance: TerminalAppearance = { theme: 'graphite', fontSize: 14 };
export const terminalFontSizeRange = { min: 10, max: 32 };
export const terminalFontFamily = "'SF Mono', SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace";
export const terminalLineHeight = 1.25;

const fontStacks: Record<TerminalFontFamily, string> = {
  system: terminalFontFamily,
  menlo: "Menlo, Monaco, Consolas, 'Liberation Mono', monospace",
  monaco: "Monaco, Menlo, 'Courier New', monospace",
  courier: "'Courier New', Courier, monospace",
};

export function terminalFontFamilyCSS(family?: TerminalFontFamily): string {
  return family && family in fontStacks ? fontStacks[family] : terminalFontFamily;
}

const ansiKeys = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white',
  'brightBlack', 'brightRed', 'brightGreen', 'brightYellow', 'brightBlue', 'brightMagenta', 'brightCyan', 'brightWhite'] as const;

interface Palette {
  background: string;
  foreground: string;
  cursor: string;
  ansi: string[];
}

const palettes: Record<TerminalTheme, Palette> = {
  graphite: {
    background: '#171b21', foreground: '#d8dee8', cursor: '#a7caff',
    ansi: ['#222831', '#eea1a8', '#9ac8a5', '#e4bd7a', '#99bee7', '#c4a7e0', '#9bcbd2', '#d8dee8',
      '#9ca9ba', '#ffc0c4', '#b3dfbc', '#f4d79c', '#bdd6f5', '#dbc5ed', '#b5e2e8', '#f2f5f9'],
  },
  ocean: {
    background: '#0f1c2e', foreground: '#bae6fd', cursor: '#7dd3fc',
    ansi: ['#192a3e', '#f0a3b5', '#93d6bf', '#efc481', '#92b7f9', '#c3b0eb', '#8dcce5', '#bae6fd',
      '#a3b5ca', '#ffc0cf', '#b2ebd5', '#f9dca8', '#b6d0ff', '#ddccfa', '#ade5f5', '#f0f7ff'],
  },
  paper: {
    background: '#faf6ee', foreground: '#303238', cursor: '#305f86',
    ansi: ['#35373b', '#963742', '#34603f', '#795316', '#305f86', '#704779', '#2f6570', '#f5efe6',
      '#565f66', '#a3424b', '#396f47', '#895b17', '#386998', '#7b4c86', '#316e79', '#fffaf4'],
  },
  classic: {
    background: '#0b1220', foreground: '#bbf7d0', cursor: '#86efac',
    ansi: ['#2e3436', '#f87171', '#4ade80', '#facc15', '#60a5fa', '#c084fc', '#22d3ee', '#d1fae5',
      '#6b7280', '#fca5a5', '#86efac', '#fde047', '#93c5fd', '#d8b4fe', '#67e8f9', '#ecfdf5'],
  },
};

function hexColor(value: unknown): string | undefined {
  return typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value) ? value.toLowerCase() : undefined;
}

function normalizeFontFamily(value: unknown): TerminalFontFamily | undefined {
  return typeof value === 'string' && value !== 'system' && (terminalFontFamilies as readonly string[]).includes(value)
    ? value as TerminalFontFamily : undefined;
}

export function normalizeTerminalAppearance(value: unknown): TerminalAppearance {
  const candidate = value && typeof value === 'object' ? value as Partial<TerminalAppearance> : {};
  const theme = candidate.theme && terminalThemes.includes(candidate.theme) ? candidate.theme : defaultTerminalAppearance.theme;
  const fontSize = typeof candidate.fontSize === 'number' && Number.isFinite(candidate.fontSize)
    ? Math.max(terminalFontSizeRange.min, Math.min(terminalFontSizeRange.max, Math.round(candidate.fontSize)))
    : defaultTerminalAppearance.fontSize;
  const fontFamily = normalizeFontFamily(candidate.fontFamily);
  return {
    theme,
    fontSize,
    ...(fontFamily ? { fontFamily } : {}),
    foreground: hexColor(candidate.foreground),
    background: hexColor(candidate.background),
  };
}

export function readTerminalAppearance(): TerminalAppearance {
  try {
    return normalizeTerminalAppearance(JSON.parse(localStorage.getItem(terminalAppearanceKey) || 'null'));
  } catch {
    return { ...defaultTerminalAppearance };
  }
}

export function terminalAppearanceFromQuery(query: URLSearchParams): TerminalAppearance {
  const size = query.get('fontSize');
  return normalizeTerminalAppearance({ theme: query.get('theme'), fontSize: size ? Number(size) : undefined,
    fontFamily: query.get('fontFamily'),
    foreground: query.get('foreground'), background: query.get('background') });
}

export function withTerminalAppearance(address: string, appearance: TerminalAppearance): string {
  const url = new URL(address);
  const config = normalizeTerminalAppearance(appearance);
  url.searchParams.set('theme', config.theme);
  url.searchParams.set('fontSize', String(config.fontSize));
  if (config.fontFamily) url.searchParams.set('fontFamily', config.fontFamily);
  else url.searchParams.delete('fontFamily');
  if (config.foreground) url.searchParams.set('foreground', config.foreground);
  else url.searchParams.delete('foreground');
  if (config.background) url.searchParams.set('background', config.background);
  else url.searchParams.delete('background');
  return url.toString();
}

function luminance(color: string): number {
  const [red, green, blue] = [1, 3, 5].map(start => {
    const channel = parseInt(color.slice(start, start + 2), 16) / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
}

export function terminalContrast(foreground: string, background: string): number {
  const first = luminance(foreground) + 0.05;
  const second = luminance(background) + 0.05;
  return Math.max(first, second) / Math.min(first, second);
}

export function terminalAppearanceColors(appearance: TerminalAppearance) {
  const current = normalizeTerminalAppearance(appearance);
  const palette = palettes[current.theme];
  const foreground = current.foreground ?? palette.foreground;
  const background = current.background ?? palette.background;
  const ansi = Object.fromEntries(ansiKeys.map((key, index) => [key, palette.ansi[index]]));
  const cursor = terminalContrast(palette.cursor, background) >= 3
    ? palette.cursor : luminance(background) > 0.2 ? '#26313c' : '#d9e6f3';
  const theme: ITheme = { ...ansi, foreground, background, cursor, cursorAccent: background, selectionBackground: `${cursor}55` };
  // 用户显式指定低对比度自定义文字/背景色时，避免 xterm 自动改写覆盖所选颜色
  const hasCustomColor = current.foreground !== undefined || current.background !== undefined;
  const minimumContrastRatio = hasCustomColor && terminalContrast(foreground, background) < 4.5 ? 1 : 4.5;
  return { theme, foreground, background, cursor, border: `${foreground}42`, button: `${foreground}16`,
    minimumContrastRatio,
    colorScheme: luminance(background) > 0.2 ? 'light' as const : 'dark' as const };
}
