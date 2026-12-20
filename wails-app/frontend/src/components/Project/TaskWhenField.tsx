import { useEffect, useId, useRef } from 'react';
import { TASK_WHEN_EXAMPLE, taskWhenKind, taskWhenKindLabel } from './taskCondition';
import type { TaskWhenDraft } from './taskCondition';

interface TaskWhenFieldProps {
  label: string;
  hint: string;
  zh: boolean;
  disabled?: boolean;
  error?: string;
  draft: TaskWhenDraft;
  onChange: (text: string) => void;
}

export function TaskWhenField({ label, hint, zh, disabled, error, draft, onChange }: TaskWhenFieldProps) {
  const inputId = useId();
  const input = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (error && !disabled) {
      input.current?.focus({ preventScroll: true });
      input.current?.parentElement?.scrollIntoView({ block: 'nearest' });
    }
  }, [error, disabled]);
  const kind = taskWhenKind(draft.initial);
  const structured = kind !== 'none' && kind !== 'string';
  return <div className="task-when-field">
    <label htmlFor={inputId}>{label}</label>
    {draft.text && <button type="button" className="btn btn-secondary btn-sm task-when-clear" disabled={disabled}
      onClick={() => onChange('')}>{zh ? '清除条件' : 'Clear condition'}</button>}
    <textarea ref={input} id={inputId} aria-invalid={!!error} aria-describedby={error ? inputId + '-error' : undefined} className="form-input task-yaml-input task-when-input" rows={2} spellCheck={false}
      value={draft.text} placeholder={TASK_WHEN_EXAMPLE} disabled={disabled}
      onChange={event => onChange(event.target.value)} />
    {error && <small className="task-when-error" id={inputId + '-error'} role="alert">{error}</small>}
    <small>{hint}</small>
    {draft.text && <small className="task-when-example">{zh ? '示例：' : 'Example: '}<code>{TASK_WHEN_EXAMPLE}</code></small>}
    {structured && <small className="task-when-note">{zh
      ? `原始${taskWhenKindLabel(draft.initial, zh)}。未修改时保留原类型。`
      : `Original ${taskWhenKindLabel(draft.initial, zh)} detected. Unchanged values keep their type.`}</small>}
  </div>;
}
