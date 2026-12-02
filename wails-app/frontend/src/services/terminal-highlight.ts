import type { TerminalHighlightRule } from './terminal-preferences';

export interface CompiledHighlightRule {
  id: string;
  regex: RegExp;
  foregroundColor?: string;
  backgroundColor?: string;
}

export interface HighlightMatch {
  x: number;
  width: number;
  foregroundColor?: string;
  backgroundColor?: string;
}

const MAX_SCAN_CHARS = 2048;
const MAX_MATCHES_PER_LINE = 16;

// 编译用户与内置关键词高亮规则，过滤无效正则防止运行期抛错
export function compileHighlightRules(rules: TerminalHighlightRule[]): CompiledHighlightRule[] {
  const compiled: CompiledHighlightRule[] = [];
  for (const rule of rules) {
    if (!rule.enabled || !rule.pattern || rule.pattern.length > 256) continue;
    if (!rule.foreground && !rule.background) continue;
    try {
      const regex = new RegExp(rule.pattern, 'g');
      compiled.push({
        id: rule.id,
        regex,
        foregroundColor: rule.foreground,
        backgroundColor: rule.background,
      });
    } catch {
      // 忽略语法错误的正则规则
    }
  }
  return compiled;
}

function charDisplayWidth(codePoint: number): number {
  if (
    codePoint === 0 ||
    (codePoint >= 0x0300 && codePoint <= 0x036f) ||
    (codePoint >= 0x200b && codePoint <= 0x200f) ||
    (codePoint >= 0xfe00 && codePoint <= 0xfe0f)
  ) {
    return 0;
  }
  if (
    (codePoint >= 0x1100 && codePoint <= 0x115f) ||
    (codePoint >= 0x2e80 && codePoint <= 0x303e) ||
    (codePoint >= 0x3041 && codePoint <= 0xa4cf) ||
    (codePoint >= 0xac00 && codePoint <= 0xd7a3) ||
    (codePoint >= 0xf900 && codePoint <= 0xfaff) ||
    (codePoint >= 0xfe10 && codePoint <= 0xfe6f) ||
    (codePoint >= 0xff01 && codePoint <= 0xff60) ||
    (codePoint >= 0xffe0 && codePoint <= 0xffe6) ||
    (codePoint >= 0x1f300 && codePoint <= 0x1faff)
  ) {
    return 2;
  }
  return 1;
}

export function stringCellSpan(line: string, startChar: number, endChar: number): { x: number; width: number } {
  let x = 0;
  let width = 0;
  let idx = 0;
  while (idx < line.length && idx < endChar) {
    const cp = line.codePointAt(idx)!;
    const step = cp > 0xffff ? 2 : 1;
    const w = charDisplayWidth(cp);
    if (idx < startChar) {
      x += w;
    } else {
      width += w;
    }
    idx += step;
  }
  return { x, width };
}

export function findHighlightMatches(line: string, compiled: CompiledHighlightRule[]): HighlightMatch[] {
  if (!line || !compiled.length) return [];
  const target = line.length > MAX_SCAN_CHARS ? line.slice(0, MAX_SCAN_CHARS) : line;
  const matches: HighlightMatch[] = [];
  for (const rule of compiled) {
    rule.regex.lastIndex = 0;
    let found: RegExpExecArray | null;
    while ((found = rule.regex.exec(target)) !== null) {
      const text = found[0];
      if (!text) {
        rule.regex.lastIndex++;
        continue;
      }
      const { x, width } = stringCellSpan(target, found.index, found.index + text.length);
      if (width > 0) {
        matches.push({
          x,
          width,
          foregroundColor: rule.foregroundColor,
          backgroundColor: rule.backgroundColor,
        });
        if (matches.length >= MAX_MATCHES_PER_LINE) return matches;
      }
    }
  }
  return matches;
}
