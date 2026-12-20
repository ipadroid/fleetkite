import * as yaml from 'js-yaml';

export const AUDIT_PLAN_MAX_SOURCE_BYTES = 1 << 20;
export const AUDIT_PLAN_MAX_DEPTH = 16;
export const AUDIT_PLUGIN_ALLOWED_PERMISSIONS = ['facts.read', 'service.status'] as const;

export type AuditPlanDependencyParseError =
  | 'too_large'
  | 'unsafe_yaml'
  | 'invalid_yaml'
  | 'invalid_structure';

export interface AuditPlanDependencyParseResult {
  plugins: string[];
  error?: AuditPlanDependencyParseError;
}

export interface AuditPluginPermissionCheck {
  exceeded: string[];
  duplicated: string[];
}

const BUILTIN_AUDIT_CHECK = 'audit_check';
const PLUGIN_ID_PATTERN = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\/[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
// Ignore transport-only frontend metadata, but refuse non-standard YAML tags.
const STANDARD_TAGS = new Set(['!!str', '!!bool', '!!int', '!!float', '!!map', '!!seq', '!!null']);

function isMapping(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function byteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

function scanYamlEvents(source: string): 'ok' | 'unsafe_yaml' | 'invalid_yaml' {
  let events: yaml.Event[];
  try {
    events = yaml.parseEvents(source, { maxDepth: AUDIT_PLAN_MAX_DEPTH });
  } catch {
    return 'invalid_yaml';
  }
  let depth = 0;
  for (const event of events) {
    if (event.type === yaml.EVENT_ALIAS) return 'unsafe_yaml';
    if ('anchorStart' in event && event.anchorStart >= 0) return 'unsafe_yaml';
    if ('tagStart' in event && event.tagStart >= 0) {
      const tag = source.slice(event.tagStart, event.tagEnd);
      if (!STANDARD_TAGS.has(tag)) return 'unsafe_yaml';
    }
    if (event.type === yaml.EVENT_SEQUENCE || event.type === yaml.EVENT_MAPPING) {
      depth += 1;
      if (depth > AUDIT_PLAN_MAX_DEPTH) return 'unsafe_yaml';
    } else if (event.type === yaml.EVENT_POP) {
      depth = Math.max(0, depth - 1);
    }
  }
  return 'ok';
}

function hasMergeKey(value: unknown, depth = 0): boolean {
  if (depth > AUDIT_PLAN_MAX_DEPTH + 2) return false;
  if (Array.isArray(value)) return value.some((item) => hasMergeKey(item, depth + 1));
  if (!isMapping(value)) return false;
  for (const key of Object.keys(value)) {
    if (key === '<<') return true;
    if (hasMergeKey(value[key], depth + 1)) return true;
  }
  return false;
}

function ownString(record: Record<string, string> | null | undefined, key: string): string {
  if (!record || typeof record !== 'object' || !Object.prototype.hasOwnProperty.call(record, key)) {
    return '';
  }
  const value = (record as Record<string, unknown>)[key];
  return typeof value === 'string' ? value : '';
}

export function auditPlanPinnedDigest(pins: Record<string, string>, id: string): string {
  const pinned = ownString(pins, id);
  return pinned.trim() ? pinned : '';
}

/**
 * Strictly reads only plays[0].tasks from one YAML document and returns the
 * unique external plugin IDs in first-use order. Disabled tasks still declare
 * dependencies. The source is never rewritten.
 */
export function parseAuditPlanDependencies(source: string): AuditPlanDependencyParseResult {
  const text = typeof source === 'string' ? source : '';
  if (byteLength(text) > AUDIT_PLAN_MAX_SOURCE_BYTES) {
    return { plugins: [], error: 'too_large' };
  }
  const eventScan = scanYamlEvents(text);
  if (eventScan !== 'ok') return { plugins: [], error: eventScan };

  let document: unknown;
  try {
    document = yaml.load(text, {
      schema: yaml.CORE_SCHEMA,
      json: false,
      maxDepth: AUDIT_PLAN_MAX_DEPTH,
      maxAliases: 0,
      maxTotalMergeKeys: 0,
    });
  } catch {
    return { plugins: [], error: 'invalid_yaml' };
  }
  if (hasMergeKey(document)) return { plugins: [], error: 'unsafe_yaml' };
  if (!isMapping(document)) return { plugins: [], error: 'invalid_structure' };

  const plays = document.plays;
  if (!Array.isArray(plays) || plays.length !== 1 || !isMapping(plays[0])) {
    return { plugins: [], error: 'invalid_structure' };
  }
  const tasks = plays[0].tasks;
  if (!Array.isArray(tasks)) return { plugins: [], error: 'invalid_structure' };

  const plugins: string[] = [];
  const seen = new Set<string>();
  for (const task of tasks) {
    if (!isMapping(task)) continue;
    const taskType = task.type;
    if (typeof taskType !== 'string' || taskType === BUILTIN_AUDIT_CHECK) continue;
    if (!PLUGIN_ID_PATTERN.test(taskType)) continue;
    // Include disabled tasks: audit.enabled=false keeps the plugin dependency.
    if (seen.has(taskType)) continue;
    seen.add(taskType);
    plugins.push(taskType);
  }
  return { plugins };
}

/**
 * Returns only explicit new version selections that are referenced by the
 * current plan and have no immutable existing pin.
 */
export function auditPlanChoices(
  source: string,
  pins: Record<string, string>,
  choices: Record<string, string>,
): Record<string, string> {
  const parsed = parseAuditPlanDependencies(source);
  const result: Record<string, string> = {};
  if (parsed.error) return result;
  for (const id of parsed.plugins) {
    if (auditPlanPinnedDigest(pins, id)) continue;
    const choice = ownString(choices, id);
    if (!choice.trim()) continue;
    result[id] = choice;
  }
  return result;
}

/** Applies one exact-version selection and immediately drops stale or pinned choices. */
export function withAuditPlanChoice(
  source: string,
  pins: Record<string, string>,
  choices: Record<string, string>,
  id: string,
  digest: string,
): Record<string, string> {
  const parsed = parseAuditPlanDependencies(source);
  if (parsed.error) return {};
  const raw: Record<string, string> = {};
  for (const pluginId of parsed.plugins) {
    const selected = pluginId === id ? digest : ownString(choices, pluginId);
    if (typeof selected === 'string' && selected.trim()) raw[pluginId] = selected;
  }
  return auditPlanChoices(source, pins, raw);
}

/** Mirrors the backend audit allowlist, including rejection of duplicates. */
export function checkAuditPluginPermissions(permissions: unknown): AuditPluginPermissionCheck {
  const list = Array.isArray(permissions) ? permissions : [];
  const allowed = new Set<string>(AUDIT_PLUGIN_ALLOWED_PERMISSIONS);
  const exceeded: string[] = [];
  const duplicated: string[] = [];
  const seen = new Set<string>();
  for (const raw of list) {
    const permission = typeof raw === 'string' ? raw : String(raw);
    if (!allowed.has(permission) && !exceeded.includes(permission)) exceeded.push(permission);
    if (seen.has(permission)) {
      if (!duplicated.includes(permission)) duplicated.push(permission);
    } else {
      seen.add(permission);
    }
  }
  return { exceeded, duplicated };
}
