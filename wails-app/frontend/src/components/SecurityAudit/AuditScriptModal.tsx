import { useEffect, useState } from 'react';
import { useI18n } from '../../i18n';
import { api } from '../../services/api';
import { useToast } from '../common/Toast';

interface AuditScriptModalProps {
  open: boolean;
  creatingPlaybook: boolean;
  onClose: () => void;
  onSaveAsPlaybook: () => void;
}

export function AuditScriptModal({
  open,
  creatingPlaybook,
  onClose,
  onSaveAsPlaybook,
}: AuditScriptModalProps) {
  const { t } = useI18n();
  const toast = useToast();
  const [script, setScript] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
    setLoading(true);
    void api.security
      .getScript()
      .then((text) => setScript(text))
      .catch((err) => setError(String(err)))
      .finally(() => setLoading(false));
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !creatingPlaybook) onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [open, creatingPlaybook, onClose]);

  if (!open) return null;

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(script);
      toast.success(t('security.scriptCopiedToast'));
    } catch {
      toast.error(t('security.scriptCopyFailed'));
    }
  };

  return (
    <div className="modal-overlay" onClick={() => { if (!creatingPlaybook) onClose(); }}>
      <section
        className="modal schedule-modal-wide"
        role="dialog"
        aria-modal="true"
        aria-labelledby="security-script-modal-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="security-script-modal-title">
            {t('security.scriptModalTitle')}
          </h2>
          <button
            type="button"
            className="modal-close"
            disabled={creatingPlaybook}
            aria-label={t('common.close')}
            onClick={onClose}
          >
            ✕
          </button>
        </div>

        <p className="form-hint" style={{ marginTop: 0 }}>
          {t('security.scriptModalDesc')}
        </p>

        {loading ? (
          <div className="loading" style={{ padding: '32px 0' }}>
            <div className="spinner" />
          </div>
        ) : error ? (
          <p className="schedule-form-error" role="alert">
            {error}
          </p>
        ) : (
          <pre className="security-script-viewer">{script}</pre>
        )}

        <div className="form-actions" style={{ justifyContent: 'space-between', marginTop: '14px' }}>
          <button
            type="button"
            className="btn btn-secondary"
            disabled={loading || !script || creatingPlaybook}
            onClick={() => void handleCopy()}
          >
            {t('security.copyScriptBtn')}
          </button>
          <div style={{ display: 'flex', gap: '8px' }}>
            <button
              type="button"
              className="btn btn-secondary"
              disabled={creatingPlaybook}
              onClick={onClose}
            >
              {t('common.close')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={loading || creatingPlaybook}
              onClick={onSaveAsPlaybook}
            >
              {creatingPlaybook ? t('common.loading') : t('security.saveAsPlaybookEditBtn')}
            </button>
          </div>
        </div>
      </section>
    </div>
  );
}
