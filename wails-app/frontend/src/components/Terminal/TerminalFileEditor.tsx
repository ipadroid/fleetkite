import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type TerminalTextFile } from '../../services/api';
import { formatTransferSize } from '../../services/terminal-playbooks';
import { IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';

export function TerminalFileEditor({ token, remotePath, onSaved, onClose }: {
  token: string;
  remotePath: string;
  onSaved?: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const [meta, setMeta] = useState<TerminalTextFile>();
  const [content, setContent] = useState('');
  const [savedContent, setSavedContent] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [confirmDiscard, setConfirmDiscard] = useState(false);

  const dirty = !loading && !error && content !== savedContent;

  useEffect(() => {
    if (!dialogRef.current?.open) dialogRef.current?.showModal();
  }, []);

  useEffect(() => {
    let alive = true;
    setLoading(true);
    setError('');
    setConfirmDiscard(false);
    api.terminal.readTextFile(token, remotePath).then(file => {
      if (!alive) return;
      setMeta(file);
      setContent(file.content);
      setSavedContent(file.content);
    }).catch(failure => {
      if (!alive) return;
      setError(String(failure));
    }).finally(() => {
      if (alive) setLoading(false);
    });
    return () => { alive = false; };
  }, [token, remotePath]);

  async function save() {
    if (saving || loading) return;
    setSaving(true);
    setError('');
    try {
      await api.terminal.writeTextFile(token, remotePath, content);
      setSavedContent(content);
      setConfirmDiscard(false);
      setMeta(prev => prev ? { ...prev, size: new TextEncoder().encode(content).length } : prev);
      toast.success(t('terminal.files.editorSaved'));
      onSaved?.();
    } catch (failure) {
      const msg = String(failure);
      setError(msg);
      toast.error(msg);
    } finally {
      setSaving(false);
    }
  }

  function requestClose() {
    if (saving) return;
    if (dirty && !confirmDiscard) {
      setConfirmDiscard(true);
      return;
    }
    onClose();
  }

  return <dialog
    ref={dialogRef}
    className="modal inventory-dialog terminal-file-editor-modal"
    aria-label={t('terminal.files.editorTitle')}
    onCancel={event => { event.preventDefault(); requestClose(); }}
    onKeyDown={event => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's') {
        event.preventDefault();
        if (!loading && meta) void save();
      } else if (event.key === 'Escape') {
        event.preventDefault();
        requestClose();
      }
    }}
  >
    <header className="modal-header">
      <div className="terminal-file-editor-head">
        <h2 className="modal-title">
          {remotePath.split('/').pop() || remotePath}
          {dirty && <span className="terminal-file-dirty" title={t('terminal.files.unsavedChanges')}>*</span>}
        </h2>
        <small title={remotePath}>{remotePath}{meta ? ` · ${formatTransferSize(meta.size)}` : ''}</small>
      </div>
      <IconButton icon="close" label={t('common.cancel')} onClick={requestClose} />
    </header>
    <div className="terminal-file-editor-body">
      {loading && <p className="terminal-file-editor-status" role="status">{t('common.loading')}</p>}
      {!loading && error && <p className="terminal-workspace-error" role="alert">{error}</p>}
      {!loading && meta && (
        <textarea
          className="form-input terminal-file-editor-textarea"
          value={content}
          spellCheck={false}
          aria-label={remotePath}
          onChange={event => { setContent(event.target.value); setConfirmDiscard(false); }}
        />
      )}
      {confirmDiscard && (
        <div className="terminal-file-discard-bar" role="alert">
          <span>{t('terminal.files.discardConfirm')}</span>
          <div className="terminal-tools-actions">
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setConfirmDiscard(false)}>{t('common.cancel')}</button>
            <button type="button" className="btn btn-danger btn-sm" onClick={onClose}>{t('terminal.files.discard')}</button>
          </div>
        </div>
      )}
    </div>
    <footer className="terminal-file-editor-foot">
      <span className="terminal-file-editor-hint">{t('terminal.files.editorHint')}</span>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" disabled={saving} onClick={requestClose}>{t('common.cancel')}</button>
        <button type="button" className="btn btn-primary btn-sm" disabled={loading || saving || !meta || !dirty} onClick={() => void save()}>
          {saving ? t('common.loading') : t('common.save')}
        </button>
      </div>
    </footer>
  </dialog>;
}
