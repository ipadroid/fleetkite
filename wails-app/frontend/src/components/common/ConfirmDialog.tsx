import React, { useEffect } from 'react';
import { useI18n } from '../../i18n';

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
  busy?: boolean;
  error?: string;
  onConfirm: () => void | Promise<void>;
  onCancel: () => void;
}

/**
 * 通用应用内确认弹窗，替代 macOS WKWebView 中不可靠的 window.confirm
 */
export function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel,
  cancelLabel,
  danger = false,
  busy = false,
  error,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const { t } = useI18n();

  useEffect(() => {
    if (!open) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        onCancel();
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [open, busy, onCancel]);

  if (!open) return null;

  return (
    <div
      className="modal-overlay"
      style={{ zIndex: 1100 }}
      onClick={() => {
        if (!busy) onCancel();
      }}
    >
      <section
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="confirm-dialog-title"
        style={{ maxWidth: '440px' }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="confirm-dialog-title">{title}</h2>
          <button
            type="button"
            className="modal-close"
            aria-label={cancelLabel || t('common.cancel')}
            disabled={busy}
            onClick={onCancel}
          >
            ✕
          </button>
        </div>
        <div className="modal-body">
          <p style={{ margin: 0, color: '#334155', fontSize: '14px', lineHeight: 1.6, overflowWrap: 'anywhere' }}>
            {message}
          </p>
          {error && (
            <p role="alert" style={{ margin: '12px 0 0', color: '#b91c1c', fontSize: '13px', overflowWrap: 'anywhere' }}>
              {error}
            </p>
          )}
        </div>
        <div className="modal-footer form-actions">
          <button
            type="button"
            className="btn btn-secondary"
            disabled={busy}
            onClick={onCancel}
          >
            {cancelLabel || t('common.cancel')}
          </button>
          <button
            type="button"
            className={danger ? 'btn btn-danger' : 'btn btn-primary'}
            disabled={busy}
            onClick={onConfirm}
          >
            {confirmLabel || t('common.confirm')}
          </button>
        </div>
      </section>
    </div>
  );
}
