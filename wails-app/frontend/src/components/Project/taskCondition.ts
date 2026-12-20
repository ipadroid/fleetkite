import * as yaml from 'js-yaml';
import { loadEditableYaml, normalizeTask } from './playbookParser';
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
  return task.when;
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
  // A CEL expression may itself start with a list or contain YAML punctuation.
  // Only an existing list uses the structured editor.
  if (Array.isArray(draft.initial) && /^(?:-\s|\[)/.test(trimmed)) {
    try {
      return loadEditableYaml(text);
    } catch {
      throw new Error('task.when: 条件列表格式无效 · Invalid YAML condition list');
    }
  }
  return text;
}

/**
 * Materialize when without losing its raw shape. The exact value lives in
 * rawTask.when; TaskItem.when keeps the parser's summary string for lists so
 * taskObject() sees an unchanged baseline and never overwrites rawTask.when.
 */
export function applyTaskWhen(task: TaskItem, when: unknown): TaskItem {
  const next = { ...task };
  if (when === undefined || when === '') {
    delete next.when;
    if (task.rawTask) {
      next.rawTask = { ...task.rawTask };
      delete next.rawTask.when;
    }
  } else {
    next.rawTask = { ...task.rawTask, when: cloneTaskWhen(when) };
    next.when = normalizeTask({ when }).when;
  }
  return next;
}
