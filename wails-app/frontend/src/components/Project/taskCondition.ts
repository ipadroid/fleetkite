import * as yaml from 'js-yaml';
import { normalizeTask } from './playbookParser';
import type { TaskItem } from './pluginSchema';

export const TASK_WHEN_EXAMPLE = "fleetkite_os_family == 'RedHat'";

const whenYamlOptions = { indent: 2, lineWidth: -1, noRefs: true };

export interface TaskWhenDraft {
  initial: unknown;
  initialText: string;
  text: string;
}

export function cloneTaskWhen<T>(value: T): T {
  if (value === undefined) return value;
  return structuredClone(value);
}

/**
 * Read the exact raw when value. normalizeTask() converts booleans and lists
 * to a joined string, so rawTask.when is authoritative whenever it exists.
 */
export function readTaskWhen(task: TaskItem | null | undefined): unknown {
  if (!task) return undefined;
  if (task.rawTask && Object.prototype.hasOwnProperty.call(task.rawTask, 'when')) {
    return cloneTaskWhen(task.rawTask.when);
  }
  const fallback = (task as TaskItem & { when?: unknown }).when;
  return fallback === undefined ? undefined : cloneTaskWhen(fallback);
}

export function taskWhenToText(value: unknown): string {
  if (value === undefined) return '';
  if (typeof value === 'string') return value;
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  // Keep nested structures serialized as YAML, never flattened with join.
  return yaml.dump(value, whenYamlOptions).trimEnd();
}

export function createTaskWhenDraft(value: unknown): TaskWhenDraft {
  const initial = cloneTaskWhen(value);
  const initialText = taskWhenToText(initial);
  return { initial, initialText, text: initialText };
}

export function taskWhenKind(value: unknown): 'none' | 'string' | 'boolean' | 'list' | 'other' {
  if (value === undefined) return 'none';
  if (typeof value === 'string') return 'string';
  if (typeof value === 'boolean') return 'boolean';
  if (Array.isArray(value)) return 'list';
  return 'other';
}

export function taskWhenKindLabel(value: unknown, zh: boolean): string {
  switch (taskWhenKind(value)) {
    case 'boolean': return zh ? '布尔值 (boolean)' : 'boolean';
    case 'list': return zh ? '列表 (list)' : 'list';
    case 'other': return zh ? 'YAML 值' : 'YAML value';
    default: return '';
  }
}

/**
 * Resolve the textarea draft without rewriting untouched raw values.
 * Plain string conditions (including multiline strings) remain strings.
 * Structured originals are edited as YAML and parsed back to their types.
 */
export function resolveTaskWhenDraft(draft: TaskWhenDraft): unknown {
  const text = draft.text;
  if (!text.trim()) return undefined;
  if (text === draft.initialText) return cloneTaskWhen(draft.initial);
  const trimmed = text.trim();
  if (trimmed === 'true') return true;
  if (trimmed === 'false') return false;
  if (draft.initial === undefined || typeof draft.initial === 'string') return text;
  try {
    const parsed = yaml.load(text);
    return parsed === undefined ? text : parsed;
  } catch {
    // Leave validation of malformed expressions to validateDraft.
    return text;
  }
}

/**
 * Materialize when without losing its raw shape. The exact value lives in
 * rawTask.when; TaskItem.when keeps the parser's summary string for lists so
 * taskObject() sees an unchanged baseline and never overwrites rawTask.when.
 */
export function applyTaskWhen(task: TaskItem, when: unknown): TaskItem {
  const hasValue = when !== undefined && when !== '';
  if (!task.rawTask && !hasValue) {
    const empty: Record<string, any> = { ...task };
    delete empty.when;
    return empty as TaskItem;
  }
  const raw = task.rawTask ? cloneTaskWhen(task.rawTask) : {};
  if (hasValue) raw.when = cloneTaskWhen(when);
  else delete raw.when;
  const summary = normalizeTask(raw).when;
  const next: Record<string, any> = { ...task, rawTask: raw };
  if (summary === undefined) delete next.when;
  else next.when = summary;
  return next as TaskItem;
}
