import React, { useState } from 'react';
import { useI18n } from '../../i18n';
import { api } from '../../services/api';
import './WorkspaceBackup.css';

type BackupAction = 'export' | 'restore';

export function WorkspaceBackup() {
  const { t } = useI18n();
  const [action, setAction] = useState<BackupAction>();
  const [passphrase, setPassphrase] = useState('');
  const [confirmation, setConfirmation] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<{ action: BackupAction; path: string }>();
  const [scheduled, setScheduled] = useState(false);

  function choose(next?: BackupAction) {
    setAction(next);
    setPassphrase('');
    setConfirmation('');
    setError('');
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!action || busy) return;
    if (action === 'export' && Array.from(passphrase).length < 12) {
      setError(t('backup.exportHint'));
      return;
    }
    if (action === 'export' && passphrase !== confirmation) {
      setError(t('backup.mismatch'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const path = action === 'export'
        ? await api.config.exportWorkspaceBackup(passphrase)
        : await api.config.restoreWorkspaceBackup(passphrase);
      if (path) {
        setResult({ action, path });
        setScheduled(false);
      }
      choose();
    } catch (failure) {
      setPassphrase('');
      setConfirmation('');
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setBusy(false);
    }
  }

  async function switchWorkspace() {
    if (!result || result.action !== 'restore' || busy) return;
    setBusy(true);
    setError('');
    try {
      await api.config.useWorkspaceOnNextStart(result.path);
      setScheduled(true);
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="workspace-backup">
      <p>{t('backup.description')}</p>
      {!action ? (
        <div className="workspace-backup-actions">
          <button type="button" className="btn btn-primary" disabled={busy} onClick={() => choose('export')}>{t('backup.export')}</button>
          <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => choose('restore')}>{t('backup.restore')}</button>
        </div>
      ) : (
        <form className="workspace-backup-form" onSubmit={submit}>
          <div className="workspace-backup-fields">
            <label className="form-group">
              <span className="form-label">{t('backup.passphrase')}</span>
              <input className="form-input" type="password" required minLength={action === 'export' ? 12 : undefined}
                autoComplete={action === 'export' ? 'new-password' : 'current-password'} disabled={busy}
                value={passphrase} onChange={event => setPassphrase(event.target.value)} />
            </label>
            {action === 'export' && <label className="form-group">
              <span className="form-label">{t('backup.confirmation')}</span>
              <input className="form-input" type="password" required autoComplete="new-password" disabled={busy}
                value={confirmation} onChange={event => setConfirmation(event.target.value)} />
            </label>}
          </div>
          <p>{t(action === 'export' ? 'backup.exportHint' : 'backup.restoreHint')}</p>
          <div className="workspace-backup-actions">
            <button type="submit" className="btn btn-primary" disabled={busy}>{t(busy ? 'backup.working' : action === 'export' ? 'backup.saveFile' : 'backup.openFile')}</button>
            <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => choose()}>{t('common.cancel')}</button>
          </div>
        </form>
      )}
      {error && <p className="workspace-backup-error" role="alert">{error}</p>}
      {result && <div className="workspace-backup-result">
        <p role="status">{t(scheduled ? 'backup.restart' : result.action === 'restore' ? 'backup.restored' : 'backup.saved')}</p>
        <code>{result.path}</code>
        {result.action === 'restore' && !scheduled && <button type="button" className="btn btn-secondary" disabled={busy || Boolean(action)}
          onClick={switchWorkspace}>{t('backup.switch')}</button>}
      </div>}
    </div>
  );
}
