import { useState } from 'react';
import { useI18n } from '../../i18n';

export function useCollapsedPanel(name: string) {
  const key = `fleetkite.layout.${name}.collapsed`;
  const [collapsed, setCollapsed] = useState(() => {
    try { return localStorage.getItem(key) === 'true'; }
    catch { return false; }
  });
  function toggle() {
    const next = !collapsed;
    setCollapsed(next);
    try { localStorage.setItem(key, String(next)); }
    catch { /* The current layout still updates. */ }
  }
  return [collapsed, toggle] as const;
}

export function PanelToggle({ collapsed, panel, controls, onToggle }: {
  collapsed: boolean;
  panel: string;
  controls: string;
  onToggle: () => void;
}) {
  const { t } = useI18n();
  const label = t(collapsed ? 'layout.expand' : 'layout.collapse', { panel });
  return <button type="button" className="panel-toggle" aria-label={label} aria-controls={controls}
    aria-expanded={!collapsed} title={label} onClick={onToggle}>
    <svg width="13" height="13" viewBox="0 0 12 12" fill="currentColor" aria-hidden="true">
      <path d={collapsed ? 'M4 2l5 4-5 4z' : 'M8 2 3 6l5 4z'} />
    </svg>
  </button>;
}
