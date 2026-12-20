import { useRef, useState, type PointerEvent } from 'react';
import { useI18n } from '../../i18n';
import './TaskRowControls.css';

type TaskMove = (from: number, to: number) => void;

export function reorderTasks<T>(tasks: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= tasks.length || to >= tasks.length) return tasks;
  const next = [...tasks];
  const [task] = next.splice(from, 1);
  next.splice(to, 0, task);
  return next;
}

interface TaskDrag {
  scope: string;
  from: number;
  to: number;
  startY: number;
  moved: boolean;
}

export function useTaskRowOrder(scope: string, onMove: TaskMove) {
  const drag = useRef<TaskDrag>();
  const [drop, setDrop] = useState<TaskDrag>();

  const clear = () => {
    drag.current = undefined;
    setDrop(undefined);
  };

  const position = (event: PointerEvent<HTMLSpanElement>) => {
    const active = drag.current;
    if (!active || active.scope !== scope || !event.currentTarget.hasPointerCapture(event.pointerId)) return;
    if (!active.moved && Math.abs(event.clientY - active.startY) < 4) return;
    active.moved = true;
    const source = event.currentTarget.closest('[data-task-order-index]');
    const target = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLElement>('[data-task-order-index]');
    active.to = target && target.parentElement === source?.parentElement
      ? Number(target.dataset.taskOrderIndex) : active.from;
    setDrop(previous => previous?.scope === scope && previous.from === active.from && previous.to === active.to
      ? previous : { ...active });
    return active;
  };

  return {
    row: (index: number) => ({
      'data-task-order-index': index,
      'data-task-drop-edge': drop?.scope === scope && drop.to === index && drop.from !== index
        ? (drop.from < index ? 'after' : 'before') : undefined,
    }),
    handle: (index: number, disabled: boolean) => ({
      'data-drag-disabled': disabled || undefined,
      onPointerDown: (event: PointerEvent<HTMLSpanElement>) => {
        if (disabled || !event.isPrimary || event.button !== 0) return;
        event.preventDefault();
        event.currentTarget.setPointerCapture(event.pointerId);
        drag.current = { scope, from: index, to: index, startY: event.clientY, moved: false };
      },
      onPointerMove: position,
      onPointerUp: (event: PointerEvent<HTMLSpanElement>) => {
        const result = position(event);
        clear();
        if (!disabled && result && result.from !== result.to) onMove(result.from, result.to);
      },
      onLostPointerCapture: clear,
    }),
  };
}

export function TaskDragHandle({ order, index, disabled }: {
  order: ReturnType<typeof useTaskRowOrder>;
  index: number;
  disabled: boolean;
}) {
  const { t } = useI18n();
  return <span className="task-drag-handle" aria-hidden="true" title={disabled ? undefined : t('projects.dragHint')}
    {...order.handle(index, disabled)}>⠿</span>;
}

export function TaskConditionButton({ condition, onEdit, disabled }: {
  condition: string;
  onEdit: () => void;
  disabled?: boolean;
}) {
  const { language } = useI18n();
  const label = language === 'zh' ? '编辑执行条件' : 'Edit run condition';
  return <button type="button" className="task-condition-button" disabled={disabled}
    title={`${label} · when: ${condition}`} aria-label={`${label} (when)`} onClick={onEdit}>
    when
  </button>;
}

export function TaskRowActions({ index, count, disabled = false, onMove, onEdit, onDelete }: {
  index: number;
  count: number;
  disabled?: boolean;
  onMove: TaskMove;
  onEdit?: () => void;
  onDelete: () => void;
}) {
  const { t } = useI18n();
  const up = t('projects.moveUp');
  const down = t('projects.moveDown');
  const edit = t('projects.editTask');
  const remove = t(onEdit ? 'projects.deleteTask' : 'taskDrawer.removeChild');
  return <div className="task-row-actions">
    <button type="button" className="btn btn-secondary btn-sm" disabled={disabled || index === 0}
      title={up} aria-label={up} onClick={() => onMove(index, index - 1)}>↑</button>
    <button type="button" className="btn btn-secondary btn-sm" disabled={disabled || index === count - 1}
      title={down} aria-label={down} onClick={() => onMove(index, index + 1)}>↓</button>
    {onEdit && <button type="button" className="btn btn-secondary btn-sm" disabled={disabled}
      title={edit} aria-label={edit} onClick={onEdit}>✏️</button>}
    <button type="button" className="btn btn-secondary btn-sm" disabled={disabled}
      title={remove} aria-label={remove} onClick={onDelete}>×</button>
  </div>;
}
