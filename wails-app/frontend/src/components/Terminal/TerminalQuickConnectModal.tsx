import { useEffect, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type QuickConnectResult, type SSHCredential } from '../../services/api';
import { parseQuickConnectQuery } from '../../services/terminal-tier2';
import { TerminalModal } from './TerminalLibrary';

export function TerminalQuickConnectModal({ initialQuery = '', onConnected, onClose }: {
  initialQuery?: string;
  onConnected: (result: QuickConnectResult, savedToInventory: boolean) => void;
  onClose: () => void;
}) {
  const { t, language } = useI18n();
  const parsed = initialQuery ? parseQuickConnectQuery(initialQuery) : null;
  const [host, setHost] = useState(parsed?.host ?? initialQuery.trim());
  const [port, setPort] = useState(String(parsed?.port ?? 22));
  const [user, setUser] = useState(parsed?.user ?? '');
  const [authType, setAuthType] = useState<'password' | 'key' | 'credential' | 'agent'>('password');
  const [password, setPassword] = useState('');
  const [keyPath, setKeyPath] = useState('~/.ssh/id_ed25519');
  const [keyPassphrase, setKeyPassphrase] = useState('');
  const [credentialId, setCredentialId] = useState<number>(0);
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);
  const [saveToInventory, setSaveToInventory] = useState(false);
  const [saveName, setSaveName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [trustChallenge, setTrustChallenge] = useState<{ hostKeyType: string; fingerprint: string; endpoint: string }>();

  useEffect(() => {
    let alive = true;
    api.inventory.listSSHCredentials().then(list => {
      if (!alive) return;
      setCredentials(list ?? []);
      if (list?.length) setCredentialId(list[0].id);
    }).catch(() => {});
    return () => { alive = false; };
  }, []);

  function handleHostChange(value: string) {
    setHost(value);
    setTrustChallenge(undefined);
    const spec = parseQuickConnectQuery(value);
    if (spec && (value.includes('@') || value.includes(':'))) {
      if (spec.user && !user) setUser(spec.user);
      if (spec.port) setPort(String(spec.port));
    }
  }

  async function submitConnect(trustHostKey = false) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const parsedPort = Number(port) || 22;
      const res = await api.terminal.startQuickConnect({
        host: host.trim(),
        port: parsedPort,
        user: user.trim(),
        auth_type: authType,
        password: authType === 'password' ? password : '',
        key_path: authType === 'key' ? keyPath.trim() : '',
        key_passphrase: authType === 'key' ? keyPassphrase : '',
        credential_id: authType === 'credential' ? credentialId : 0,
        trust_host_key: trustHostKey,
        trusted_fingerprint: trustHostKey ? trustChallenge?.fingerprint : '',
        save_to_inventory: saveToInventory,
        save_name: saveName.trim(),
        language,
      });
      if (res.requires_trust) {
        setTrustChallenge({
          hostKeyType: res.host_key_type || 'SSH',
          fingerprint: res.fingerprint || '',
          endpoint: `${res.user}@${res.ip}:${res.port}`,
        });
        return;
      }
      onConnected(res, saveToInventory && res.host_id > 0);
    } catch (failure) {
      setError(String(failure));
    } finally {
      setBusy(false);
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    void submitConnect(false);
  }

  return <TerminalModal title={t('terminal.quickConnect.title')} close={onClose}>
    <form className="terminal-tools-editor terminal-quick-connect-form" onSubmit={handleSubmit}>
      <label>{t('terminal.quickConnect.host')}
        <input
          autoFocus
          required
          className="form-input"
          value={host}
          placeholder="192.168.1.10 / root@10.0.0.5:2222"
          spellCheck={false}
          onChange={event => handleHostChange(event.target.value)}
        />
      </label>
      <div className="terminal-quick-connect-row">
        <label>{t('terminal.quickConnect.user')}
          <input className="form-input" value={user} placeholder="root" spellCheck={false}
            onChange={event => setUser(event.target.value)} />
        </label>
        <label>{t('terminal.quickConnect.port')}
          <input className="form-input" type="number" min={1} max={65535} value={port}
            onChange={event => setPort(event.target.value)} />
        </label>
      </div>
      <label>{t('terminal.quickConnect.authType')}
        <select className="form-input" value={authType} onChange={event => setAuthType(event.target.value as typeof authType)}>
          <option value="password">{t('terminal.quickConnect.authPassword')}</option>
          <option value="key">{t('terminal.quickConnect.authKey')}</option>
          <option value="credential" disabled={!credentials.length}>{t('terminal.quickConnect.authCredential')}</option>
          <option value="agent">{t('terminal.quickConnect.authAgent')}</option>
        </select>
      </label>
      {authType === 'password' && <label>{t('inventory.password')}
        <input className="form-input" type="password" required value={password}
          onChange={event => setPassword(event.target.value)} />
      </label>}
      {authType === 'key' && <>
        <label>{t('inventory.keyPath')}
          <input className="form-input" required value={keyPath} spellCheck={false}
            onChange={event => setKeyPath(event.target.value)} />
        </label>
        <label>{t('terminal.quickConnect.keyPassphrase')}
          <input className="form-input" type="password" value={keyPassphrase}
            onChange={event => setKeyPassphrase(event.target.value)} />
        </label>
      </>}
      {authType === 'credential' && <label>{t('terminal.lib.credential')}
        <select className="form-input" value={credentialId} onChange={event => setCredentialId(Number(event.target.value))}>
          {credentials.map(cred => <option key={cred.id} value={cred.id}>{cred.name} ({cred.user || 'default'})</option>)}
        </select>
      </label>}
      <label className="terminal-tools-check">
        <input type="checkbox" checked={saveToInventory} onChange={event => setSaveToInventory(event.target.checked)} />
        <span>{t('terminal.quickConnect.saveToInventory')}</span>
      </label>
      {saveToInventory && <label>{t('terminal.quickConnect.saveName')}
        <input className="form-input" value={saveName} placeholder={host.trim() || 'My Server'}
          onChange={event => setSaveName(event.target.value)} />
      </label>}
      {trustChallenge && <div className="terminal-quick-trust" role="alert">
        <strong>{t('terminal.quickConnect.trustTitle')}</strong>
        <p>{t('terminal.quickConnect.trustDesc', { endpoint: trustChallenge.endpoint })}</p>
        <code>{trustChallenge.hostKeyType} · {trustChallenge.fingerprint}</code>
        <div className="terminal-tools-actions">
          <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => setTrustChallenge(undefined)}>
            {t('common.cancel')}
          </button>
          <button type="button" className="btn btn-primary btn-sm" disabled={busy} onClick={() => void submitConnect(true)}>
            {busy ? t('common.loading') : t('terminal.quickConnect.trustAndConnect')}
          </button>
        </div>
      </div>}
      {error && <p className="terminal-workspace-error" role="alert">{error}</p>}
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={onClose}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary btn-sm" disabled={busy || !host.trim()}>
          {busy ? t('terminal.connecting') : t('terminal.quickConnect.connect')}
        </button>
      </div>
    </form>
  </TerminalModal>;
}
