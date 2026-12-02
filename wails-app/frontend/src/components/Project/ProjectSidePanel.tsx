import { useEffect, useId, useRef, type ReactNode } from 'react';
import { useI18n } from '../../i18n';

export function ProjectSidePanel({ title, onClose, children }: {
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const panel = useRef<HTMLDialogElement>(null);
  const headingId = useId();

  useEffect(() => {
    const dialog = panel.current;
    if (!dialog) return;
    dialog.showModal();
    return () => dialog.close();
  }, []);

  const closePanel = () => {
    if (document.activeElement instanceof HTMLElement && panel.current?.contains(document.activeElement)) {
      document.activeElement.blur();
    }
    onClose();
  };

  return <dialog className="project-side-panel" ref={panel} aria-labelledby={headingId}
    onClick={event => { if (event.target === event.currentTarget) closePanel(); }}
    onCancel={event => { event.preventDefault(); closePanel(); }}>
    <div className="project-side-panel-inner">
      <div className="project-side-panel-header">
        <h2 id={headingId}>{title}</h2>
        <button type="button" className="btn btn-secondary btn-sm" autoFocus onClick={closePanel}>{t('projects.close')}</button>
      </div>
      <div className="project-side-panel-body">{children}</div>
    </div>
  </dialog>;
}
