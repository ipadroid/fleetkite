import { useEffect, useState, type CSSProperties } from 'react';
import { useI18n } from '../../i18n';

export interface ProjectEditConflictDialogProps {
  open: boolean;
  /** Human-readable label for the file or role being edited. */
  resourceLabel: string;
  currentContent: string;
  draftContent: string;
  busy?: boolean;
  onReload: () => void | Promise<void>;
  onOverwrite: () => void | Promise<void>;
  onClose: () => void;
}

/**
 * Shows the latest server content next to the local draft and requires an
 * explicit second confirmation before overwriting the changed content.
 */
export function ProjectEditConflictDialog({
  open,
  resourceLabel,
  currentContent,
  draftContent,
  busy = false,
  onReload,
  onOverwrite,
  onClose,
}: ProjectEditConflictDialogProps) {
  const { t } = useI18n();
  const [confirmingOverwrite, setConfirmingOverwrite] = useState(false);

  useEffect(() => {
    if (!open) setConfirmingOverwrite(false);
  }, [open]);

  useEffect(() => {
    setConfirmingOverwrite(false);
  }, [currentContent, resourceLabel]);

  useEffect(() => {
    if (!open) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) onClose();
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [open, busy, onClose]);

  if (!open) return null;

  const emptyContent = t('editConflict.emptyContent');
  const paneStyle: CSSProperties = {
    margin: 0,
    minHeight: '120px',
    maxHeight: '42vh',
    overflow: 'auto',
    padding: '10px 12px',
    borderRadius: '8px',
    border: '1px solid #e2e8f0',
    background: '#f8fafc',
    color: '#0f172a',
    fontSize: '12px',
    lineHeight: 1.55,
    whiteSpace: 'pre-wrap',
    wordBreak: 'break-word',
  };

  return (
    <div
      className="modal-overlay"
      style={{ zIndex: 1150 }}
      onClick={() => {
        if (!busy) onClose();
      }}
    >
      <section
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="project-edit-conflict-title"
        style={{ maxWidth: '960px', width: 'min(960px, 94vw)' }}
        onClick={(event) => event.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="project-edit-conflict-title">{t('editConflict.title')}</h2>
          <button
            type="button"
            className="modal-close"
            aria-label={t('editConflict.close')}
            disabled={busy}
            onClick={onClose}
          >
            ✕
          </button>
        </div>
        <div className="modal-body" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
          <p style={{ margin: 0, color: '#334155', fontSize: '14px', lineHeight: 1.6 }}>
            {t('editConflict.message')}
          </p>
          <p style={{ margin: 0, color: '#475569', fontSize: '12px' }}>
            {t('editConflict.editing', { resource: resourceLabel })}
          </p>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: '12px' }}>
            <section aria-label={t('editConflict.currentLabel')}>
              <h3 style={{ margin: '0 0 6px', fontSize: '13px', fontWeight: 600, color: '#334155' }}>
                {t('editConflict.currentLabel')}
              </h3>
              <pre style={paneStyle}>{currentContent || emptyContent}</pre>
            </section>
            <section aria-label={t('editConflict.draftLabel')}>
              <h3 style={{ margin: '0 0 6px', fontSize: '13px', fontWeight: 600, color: '#334155' }}>
                {t('editConflict.draftLabel')}
              </h3>
              <pre style={paneStyle}>{draftContent || emptyContent}</pre>
            </section>
          </div>
          {confirmingOverwrite && (
            <div
              role="alert"
              style={{
                display: 'flex',
                flexDirection: 'column',
                gap: '8px',
                padding: '12px 14px',
                borderRadius: '8px',
                border: '1px solid #fecaca',
                background: '#fef2f2',
              }}
            >
              <strong style={{ color: '#991b1b', fontSize: '13px' }}>
                {t('editConflict.overwriteConfirmTitle')}
              </strong>
              <span style={{ color: '#7f1d1d', fontSize: '13px', lineHeight: 1.5 }}>
                {t('editConflict.overwriteConfirmMessage')}
              </span>
              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '8px' }}>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  disabled={busy}
                  onClick={() => setConfirmingOverwrite(false)}
                >
                  {t('editConflict.overwriteBack')}
                </button>
                <button
                  type="button"
                  className="btn btn-danger btn-sm"
                  disabled={busy}
                  onClick={() => void onOverwrite()}
                >
                  {t('editConflict.overwriteConfirm')}
                </button>
              </div>
            </div>
          )}
        </div>
        <div className="modal-footer form-actions" style={{ justifyContent: 'space-between' }}>
          <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
            {t('editConflict.close')}
          </button>
          {!confirmingOverwrite && (
            <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
              <button
                type="button"
                className="btn btn-secondary"
                disabled={busy}
                title={t('editConflict.reloadHint')}
                onClick={() => void onReload()}
              >
                {t('editConflict.reload')}
              </button>
              <button
                type="button"
                className="btn btn-danger"
                disabled={busy}
                onClick={() => setConfirmingOverwrite(true)}
              >
                {t('editConflict.overwrite')}
              </button>
            </div>
          )}
        </div>
      </section>
    </div>
  );
}
