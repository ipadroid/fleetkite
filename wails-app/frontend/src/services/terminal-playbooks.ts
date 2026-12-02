import * as yaml from 'js-yaml';
import type { QuickCommand } from './terminal-library';
import type { TerminalPreset } from './terminal-presets';
import type { Project, TerminalTransfer, TerminalTransferPhase } from './api';
import type { TerminalHost } from './terminal';

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function extractPlays(doc: unknown): Record<string, unknown>[] {
  if (Array.isArray(doc)) return doc.filter(isRecord);
  if (!isRecord(doc)) return [];
  if (Array.isArray(doc.plays)) return doc.plays.filter(isRecord);
  return [doc];
}

function makeEntryID(): string {
  return Array.from(crypto.getRandomValues(new Uint32Array(3)), value => value.toString(16)).join('-');
}

export interface TerminalPlaybookMatch {
  project: Project;
  matched: boolean;
  matchReason: 'all' | 'group' | 'host' | 'none';
  playCount: number;
  taskCount: number;
  hostsSummary: string;
  parseError?: string;
}

const ipv4RangePattern = /^(\d{1,3}\.\d{1,3}\.\d{1,3})\.(\d{1,3})-(\d{1,3})$/;
const paramPattern = /\{\{([\w\u0080-\uffff-]+)(?::([^{}\r\n]*))?\}\}/g;

/**
 * 判断 Playbook 的 hosts 表达式是否命中目标主机或所属分组。
 */
export function matchHostPattern(
  pattern: string,
  host: Pick<TerminalHost, 'ip' | 'name'> | undefined,
  groupNames: string[],
): 'all' | 'group' | 'host' | 'none' {
  if (!host) return 'none';
  const tokens = pattern
    .split(',')
    .map(part => part.trim())
    .filter(Boolean);
  if (!tokens.length) return 'none';

  const normalizedGroups = new Set(groupNames.map(name => name.trim().toLowerCase()).filter(Boolean));
  const hostIp = host.ip.trim().toLowerCase();
  const hostName = (host.name ?? '').trim().toLowerCase();

  let matchedReason: 'all' | 'group' | 'host' | 'none' = 'none';
  for (const rawToken of tokens) {
    const token = rawToken.toLowerCase();
    if (token === 'all' || token === '*') {
      if (matchedReason === 'none') matchedReason = 'all';
      continue;
    }
    if (token === hostIp || (hostName && token === hostName)) {
      return 'host';
    }
    const rangeMatch = rawToken.match(ipv4RangePattern);
    if (rangeMatch) {
      const [, prefix, startText, endText] = rangeMatch;
      const start = Number(startText);
      const end = Number(endText);
      const ipParts = host.ip.trim().split('.');
      if (
        ipParts.length === 4 &&
        `${ipParts[0]}.${ipParts[1]}.${ipParts[2]}` === prefix &&
        Number.isInteger(Number(ipParts[3]))
      ) {
        const last = Number(ipParts[3]);
        if (last >= Math.min(start, end) && last <= Math.max(start, end)) {
          return 'host';
        }
      }
    }
    if (normalizedGroups.has(token)) {
      matchedReason = 'group';
    }
  }
  return matchedReason;
}

/**
 * 解析项目 YAML 并评估与当前终端主机的关联度。
 */
export function analyzeProjectForHost(
  project: Project,
  host: Pick<TerminalHost, 'ip' | 'name'> | undefined,
  groupNames: string[],
): TerminalPlaybookMatch {
  let doc: unknown;
  try {
    doc = yaml.load(project.config || '');
  } catch (error) {
    return {
      project,
      matched: false,
      matchReason: 'none',
      playCount: 0,
      taskCount: 0,
      hostsSummary: '',
      parseError: error instanceof Error ? error.message : String(error),
    };
  }
  const plays = extractPlays(doc);
  if (!plays.length) {
    return {
      project,
      matched: false,
      matchReason: 'none',
      playCount: 0,
      taskCount: 0,
      hostsSummary: '',
      parseError: 'empty playbook',
    };
  }
  const hostsList: string[] = [];
  let taskCount = 0;
  let bestReason: 'all' | 'group' | 'host' | 'none' = 'none';
  const rank = { none: 0, all: 1, group: 2, host: 3 } as const;

  for (const play of plays) {
    const playHosts = String(play.hosts ?? 'all').trim() || 'all';
    if (!hostsList.includes(playHosts)) hostsList.push(playHosts);
    if (Array.isArray(play.tasks)) taskCount += play.tasks.length;
    const reason = matchHostPattern(playHosts, host, groupNames);
    if (rank[reason] > rank[bestReason]) bestReason = reason;
  }

  return {
    project,
    matched: bestReason !== 'none',
    matchReason: bestReason,
    playCount: plays.length,
    taskCount,
    hostsSummary: hostsList.join(', '),
  };
}

/**
 * 计算终端指令（快捷指令或底栏自由输入）实际发送的目标会话集合。
 */
export function resolveCommandTargets(
  activeId: number | undefined,
  connectedIds: number[],
  liveBroadcast: number[],
  broadcasting: boolean,
): number[] {
  if (activeId === undefined || !connectedIds.includes(activeId)) return [];
  if (broadcasting && liveBroadcast.includes(activeId)) return [...liveBroadcast];
  return [activeId];
}

/**
 * 将一条或多条快捷指令生成规范的 FleetKite Playbook YAML。
 */
export function buildPlaybookFromCommands(options: {
  name: string;
  targetHosts: string;
  commands: QuickCommand[];
}): string {
  const playName = options.name.trim() || '终端快捷剧本';
  const hosts = options.targetHosts.trim() || 'all';
  const vars: Record<string, string> = {};
  const tasks = options.commands.map((item, index) => {
    for (const [, name, initial = ''] of item.command.matchAll(paramPattern)) {
      if (!(name in vars)) {
        vars[name] = initial.includes('|') ? initial.split('|')[0] : initial;
      }
    }
    const renderedCommand = item.command
      .replaceAll('${cursor}', '')
      .replace(paramPattern, (_, name: string) => `{{${name}}}`)
      .trim();
    return {
      name: item.name.trim() || `Command ${index + 1}`,
      type: 'shell',
      args: {
        command: renderedCommand,
      },
    };
  });

  const play: Record<string, unknown> = {
    name: playName,
    hosts,
  };
  if (Object.keys(vars).length > 0) {
    play.vars = vars;
  }
  play.tasks = tasks;

  return yaml.dump({ plays: [play] }, { indent: 2, lineWidth: -1, noRefs: true });
}

/**
 * 将旧版 TerminalPreset 转换为新的 QuickCommand 结构以便迁移。
 */
export function presetToQuickCommand(preset: TerminalPreset): QuickCommand {
  const now = new Date().toISOString();
  return {
    id: makeEntryID(),
    name: preset.name.trim() || preset.command.trim().slice(0, 40) || 'Imported command',
    command: preset.command.trim(),
    category: 'custom',
    tags: ['migrated'],
    scope_type: 'global',
    exec_mode: 'insert',
    risk_level: 'normal',
    pinned: false,
    pin_order: 0,
    use_count: 0,
    created_at: now,
    updated_at: now,
  };
}

export function isTransferActive(phase: TerminalTransferPhase): boolean {
  return phase === 'queued' || phase === 'scanning' || phase === 'verifying' || phase === 'transferring';
}

export function transferPercent(transfer: Pick<TerminalTransfer, 'phase' | 'transferred_bytes' | 'total_bytes'>): number | null {
  if (transfer.phase === 'completed') return 100;
  if (transfer.total_bytes <= 0) return null;
  const ratio = (transfer.transferred_bytes / transfer.total_bytes) * 100;
  return Math.max(0, Math.min(100, Math.round(ratio)));
}

export function formatTransferSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  const unit = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), 4);
  return `${(bytes / 1024 ** unit).toFixed(1)} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][unit]}`;
}

export function formatTransferSpeed(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '';
  return `${formatTransferSize(bps)}/s`;
}
