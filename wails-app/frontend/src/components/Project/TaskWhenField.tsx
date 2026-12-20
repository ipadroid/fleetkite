import { useId } from 'react';
import { TASK_WHEN_EXAMPLE, taskWhenKind, taskWhenKindLabel } from './taskCondition';
import type { TaskWhenDraft } from './taskCondition';

interface TaskWhenFieldProps {
  label: string;
  hint: string;
  zh: boolean;
  disabled?: boolean;
  draft: TaskWhenDraft;
  onChange: (text: string) => void;
}

export function TaskWhenField({ label, hint, zh, disabled, draft, onChange }: TaskWhenFieldProps) {
  const inputId = useId();
  const kind = taskWhenKind(draft.initial);
  const structured = kind !== 'none' && kind !== 'string';
  return <div className="task-when-field">
    <label htmlFor={inputId}>{label}</label>
    <textarea id={inputId} className="form-input task-yaml-input task-when-input" rows={2} spellCheck={false}
      value={draft.text} placeholder={TASK_WHEN_EXAMPLE} disabled={disabled}
      onChange={event => onChange(event.target.value)} />
    <small>{hint}</small>
    <small className="task-when-example">{zh ? '示例：' : 'Example: '}<code>{TASK_WHEN_EXAMPLE}</code></small>
    {structured && <small className="task-when-note">{zh
      ? `检测到原始${taskWhenKindLabel(draft.initial, zh)}，未修改时保持原类型；编辑时按 YAML 书写。`
      : `Original ${taskWhenKindLabel(draft.initial, zh)} detected; unchanged values keep their type and edits use YAML.`}</small>}
    {draft.text && <button type="button" className="btn btn-secondary btn-sm task-when-clear" disabled={disabled}
      onClick={() => onChange('')}>{zh ? '清除条件' : 'Clear condition'}</button>}
  </div>;
}
