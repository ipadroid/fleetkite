import React, { useEffect, useState } from 'react';
import { ClipboardSetText } from '../../wailsjs/runtime/runtime';
import { useToast } from '../components/common/Toast';
import { useI18n } from '../i18n';
import { api, type VaultPassSource } from '../services/api';
import './VaultSettings.css';

export function VaultSettings() {
  const { t } = useI18n();
  const { showToast } = useToast();
  const [source, setSource] = useState<VaultPassSource | null>();
  const [passphrase, setPassphrase] = useState('');
  const [plaintext, setPlaintext] = useState('');
  const [ciphertext, setCiphertext] = useState('');
  const [busy, setBusy] = useState(false);

  const loadSource = () => {
    setSource(undefined);
    api.config.getVaultPassSource().then(setSource).catch(() => setSource(null));
  };

  useEffect(loadSource, []);

  const savePassphrase = async (value: string) => {
    setBusy(true);
    try {
      setSource(await api.config.setVaultPassphrase(value));
      setPassphrase('');
      setCiphertext('');
      showToast(t(value ? 'vault.saved' : 'vault.cleared'), 'success');
    } catch {
      showToast(t('vault.saveFailed'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const encrypt = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!source || source === 'unset' || !plaintext || busy) return;
    setBusy(true);
    setCiphertext('');
    try {
      setCiphertext(await api.config.encryptVaultValue(plaintext));
      setPlaintext('');
    } catch {
      showToast(t('vault.encryptFailed'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const copyCiphertext = async () => {
    try {
      if (!(await ClipboardSetText(ciphertext))) throw new Error();
      showToast(t('vault.copied'), 'success');
    } catch {
      showToast(t('vault.copyFailed'), 'error');
    }
  };

  return (
    <section className="card vault-settings" aria-labelledby="vault-title">
      <div className="vault-settings-header">
        <span aria-hidden="true">🔐</span>
        <div>
          <h3 id="vault-title">{t('global.vaultCard')}</h3>
          <p>{t('global.vaultCardDesc')}</p>
        </div>
      </div>
      <form onSubmit={(event) => {
        event.preventDefault();
        if (source && passphrase && !busy) void savePassphrase(passphrase);
      }}>
        <label className="form-label" htmlFor="vault-passphrase">{t('vault.passphrase')}</label>
        <div className="vault-settings-row">
          <input id="vault-passphrase" className="form-input" type="password" autoComplete="new-password"
            value={passphrase} onChange={(event) => setPassphrase(event.target.value)}
            disabled={!source || busy} aria-describedby="vault-source vault-passphrase-hint" />
          <button className="btn btn-secondary" type="submit" disabled={!source || !passphrase || busy}>
            {t('vault.savePassphrase')}
          </button>
          {source === 'workspace' && (
            <button className="btn btn-secondary" type="button" disabled={busy} onClick={() => savePassphrase('')}>
              {t('vault.clearPassphrase')}
            </button>
          )}
        </div>
        <p id="vault-source" role="status">
          {source ? t(`vault.source.${source}`) : t(source === null ? 'vault.statusFailed' : 'vault.loading')}
        </p>
        {source === null && <button className="btn btn-secondary" type="button" onClick={loadSource}>{t('global.retry')}</button>}
        <p id="vault-passphrase-hint">{t('vault.passphraseHint')}</p>
      </form>
      <form className="vault-encrypt" onSubmit={encrypt}>
        <label className="form-label" htmlFor="vault-plaintext">{t('vault.plaintext')}</label>
        <textarea id="vault-plaintext" className="form-input" rows={2} spellCheck={false} autoComplete="off"
          value={plaintext} disabled={busy}
          onChange={(event) => { setPlaintext(event.target.value); setCiphertext(''); }} />
        <button className="btn btn-primary" type="submit" disabled={!source || source === 'unset' || !plaintext || busy}>
          {t('vault.encrypt')}
        </button>
        {ciphertext && (
          <div className="vault-output">
            <label className="form-label" htmlFor="vault-ciphertext">{t('vault.ciphertext')}</label>
            <textarea id="vault-ciphertext" className="form-input" rows={3} readOnly value={ciphertext} />
            <button className="btn btn-secondary" type="button" onClick={copyCiphertext}>{t('vault.copy')}</button>
          </div>
        )}
      </form>
    </section>
  );
}
