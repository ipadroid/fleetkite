import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../i18n';

export const hostColumns = [
  { id: 'name', label: 'inventory.hostColumnName' },
  { id: 'ip', label: 'inventory.addressPort', required: true },
  { id: 'user', label: 'inventory.userCredential' },
  { id: 'groups', label: 'inventory.groups' },
  { id: 'status', label: 'inventory.connectivityStatus' },
  { id: 'notes', label: 'inventory.hostNotes' },
  { id: 'profileOS', label: 'inventory.profileOS' },
] as const;
type HostColumnId = typeof hostColumns[number]['id'];
const preferenceKey = 'fleetkite.inventory.hiddenColumns.v3';
const defaultHidden: HostColumnId[] = ['notes', 'profileOS'];

export function useHostColumns() {
  const [hidden, setHidden] = useState<HostColumnId[]>(() => {
    try {
      const preference = localStorage.getItem(preferenceKey);
      const saved: unknown = JSON.parse(preference ?? localStorage.getItem('fleetkite.inventory.hiddenColumns.v2') ?? localStorage.getItem('fleetkite.inventory.hiddenColumns') ?? '[]');
      if (!Array.isArray(saved)) return defaultHidden;
      const previous = preference === null ? [...saved, ...defaultHidden, ...(saved.includes('ping') && saved.includes('ssh') ? ['status'] : [])] : saved;
      return hostColumns.filter(column => !('required' in column) && previous.includes(column.id)).map(column => column.id);
    } catch {
      return defaultHidden;
    }
  });
  useEffect(() => {
    try {
      localStorage.setItem(preferenceKey, JSON.stringify(hidden));
    } catch {
      // Preferences remain available for this view when storage is unavailable.
    }
  }, [hidden]);
  return [hidden, setHidden] as const;
}

export function HostColumns({ hidden, onChange }: {
  hidden: HostColumnId[];
  onChange: (hidden: HostColumnId[]) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const wrapper = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    function closeOutside(event: PointerEvent) {
      if (!wrapper.current?.contains(event.target as Node)) setOpen(false);
    }
    function closeOnEscape(event: KeyboardEvent) {
      if (event.key !== 'Escape') return;
      setOpen(false);
      trigger.current?.focus();
    }
    document.addEventListener('pointerdown', closeOutside);
    document.addEventListener('keydown', closeOnEscape);
    return () => {
      document.removeEventListener('pointerdown', closeOutside);
      document.removeEventListener('keydown', closeOnEscape);
    };
  }, [open]);

  return <div className="inventory-host-columns" ref={wrapper}>
    <button ref={trigger} className="btn btn-secondary btn-sm" type="button" aria-expanded={open}
      aria-controls={open ? 'inventory-column-options' : undefined} onClick={() => setOpen(value => !value)}>
      {t('inventory.displayColumns')}
    </button>
    {open && <div className="inventory-column-menu" id="inventory-column-options"
      role="group" aria-label={t('inventory.displayColumns')}>
      {hostColumns.map(column => <label key={column.id}>
        <input type="checkbox" checked={!hidden.includes(column.id)} disabled={'required' in column}
          onChange={event => onChange(event.target.checked ? hidden.filter(id => id !== column.id) : [...hidden, column.id])} />
        {t(column.label)}
      </label>)}
      <button className="btn btn-secondary btn-sm" type="button"
        disabled={hidden.length === defaultHidden.length && defaultHidden.every(id => hidden.includes(id))}
        onClick={() => onChange(defaultHidden)}>
        {t('inventory.resetColumns')}
      </button>
    </div>}
  </div>;
}
