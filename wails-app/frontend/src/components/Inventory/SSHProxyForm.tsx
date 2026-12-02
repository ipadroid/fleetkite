import { useEffect, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type Host, type SSHProxySettings } from '../../services/api';
import { terminalEndpoint, type TerminalHost } from '../../services/terminal';
import { useToast } from '../common/Toast';

export interface SSHProxyDraft {
  protocol: SSHProxySettings['protocol'];
  jump_host_id?: number;
  address: string;
  username: string;
  password: string;
}

export const emptySSHProxyDraft: SSHProxyDraft = {
  protocol: '',
  address: '',
  username: '',
  password: '',
};

const empty: SSHProxySettings = { protocol: '', address: '', username: '', has_password: false };

export function SSHProxyFields({
  protocol,
  jumpHostId,
  address,
  username,
  password,
  hosts,
  disabled,
  hasSavedPassword,
  keepPassword,
  clearPassword,
  onProtocolChange,
  onJumpHostChange,
  onAddressChange,
  onUsernameChange,
  onPasswordChange,
  onClearPasswordChange,
}: {
  protocol: SSHProxySettings['protocol'];
  jumpHostId?: number;
  address: string;
  username: string;
  password: string;
  hosts: Host[];
  disabled: boolean;
  hasSavedPassword?: boolean;
  keepPassword?: boolean;
  clearPassword?: boolean;
  onProtocolChange: (protocol: SSHProxySettings['protocol']) => void;
  onJumpHostChange: (id: number | undefined) => void;
  onAddressChange: (address: string) => void;
  onUsernameChange: (username: string) => void;
  onPasswordChange: (password: string) => void;
  onClearPasswordChange?: (clear: boolean) => void;
}) {
  const { t } = useI18n();
  return (
    <fieldset disabled={disabled}>
      <div className="host-proxy-fields-grid">
      <label>
        {t('terminal.proxyProtocol')}
        <select
          className="form-input"
          value={protocol}
          onChange={event => onProtocolChange(event.target.value as SSHProxySettings['protocol'])}
        >
          <option value="">{t('terminal.proxyDirect')}</option>
          <option value="socks5">SOCKS5</option>
          <option value="http">HTTP CONNECT</option>
          <option value="https">HTTPS CONNECT</option>
          <option value="ssh_jump">{t('terminal.proxyJump')}</option>
        </select>
      </label>
      {protocol === 'ssh_jump' && (
        <label>
          {t('terminal.jumpHost')}
          <select
            className="form-input"
            required
            value={jumpHostId || ''}
            onChange={event => onJumpHostChange(event.target.value ? Number(event.target.value) : undefined)}
          >
            <option value="">{t('terminal.pickJumpHost')}</option>
            {hosts.map(asset => (
              <option key={asset.id} value={asset.id}>
                {asset.name ? `${asset.name} · ` : ''}{asset.ip}
              </option>
            ))}
          </select>
        </label>
      )}
      {protocol && protocol !== 'ssh_jump' && (
        <>
          <label>
            {t('terminal.proxyAddress')}
            <input
              className="form-input"
              required
              placeholder="proxy.example.net:1080"
              value={address}
              onChange={event => onAddressChange(event.target.value)}
            />
          </label>
          <div className="host-editor-row-2">
            <label>
              {t('terminal.proxyUser')}
              <input
                className="form-input"
                value={username}
                onChange={event => onUsernameChange(event.target.value)}
                autoComplete="off"
              />
            </label>
            {username && (
              <label>
                {t('terminal.proxyPassword')}
                <input
                  className="form-input"
                  type="password"
                  autoComplete="new-password"
                  placeholder={keepPassword ? t('credentials.keepPassword') : ''}
                  value={password}
                  onChange={event => onPasswordChange(event.target.value)}
                />
              </label>
            )}
          </div>
          {username && hasSavedPassword && !password && onClearPasswordChange && (
            <label className="terminal-check">
              <input
                type="checkbox"
                checked={!!clearPassword}
                onChange={event => onClearPasswordChange(event.target.checked)}
              />
              {t('terminal.proxyClear')}
            </label>
          )}
          {username && protocol !== 'https' && <small>{t('terminal.proxyPlainHint')}</small>}
        </>
      )}
      </div>
    </fieldset>
  );
}

export function SSHProxyForm({ host, onClose, onBusyChange }: {
  host: TerminalHost;
  onClose: () => void;
  onBusyChange: (busy: boolean) => void;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const [saved, setSaved] = useState<SSHProxySettings>();
  const [draft, setDraft] = useState<SSHProxySettings>(empty);
  const [password, setPassword] = useState('');
  const [clear, setClear] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [hosts, setHosts] = useState<Host[]>([]);
  const keepPassword = !!saved?.has_password && saved.protocol === draft.protocol &&
    saved.address === draft.address.trim() && saved.username === draft.username && !clear && !password;

  useEffect(() => {
    let current = true;
    Promise.all([api.terminal.getProxy(host.id), api.inventory.listHosts()]).then(([settings, assets]) => {
      if (current) {
        setSaved(settings);
        setDraft(settings);
        setHosts(assets.filter(asset => asset.id !== host.id));
      }
    }).catch(failure => { if (current) setError(String(failure)); });
    return () => { current = false; };
  }, [host.id]);

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!saved || busy) return;
    setBusy(true);
    onBusyChange(true);
    setError('');
    try {
      const { protocol, address, username, jump_host_id } = draft;
      await api.terminal.saveProxy(host.id, { protocol, address, username, jump_host_id, password, keep_password: keepPassword });
      toast.success(t('terminal.proxySaved'));
      const next = protocol === '' || protocol === 'ssh_jump'
        ? { ...empty, protocol, jump_host_id }
        : { ...draft, address: address.trim(), has_password: !!(password || keepPassword) };
      setSaved(next);
      setDraft(next);
      setPassword('');
      setClear(false);
    } catch (failure) {
      setError(String(failure));
    } finally {
      setBusy(false);
      onBusyChange(false);
    }
  }

  return (
    <form className="terminal-proxy-form" onSubmit={save}>
      <div className="terminal-proxy-host">
        <strong>{host.name || host.ip}</strong>
        <small>{terminalEndpoint(host)}</small>
      </div>
      {!saved && !error && <p role="status">{t('common.loading')}</p>}
      {error && <p className="terminal-workspace-error" role="alert">{error}</p>}
      {saved && (
        <SSHProxyFields
          protocol={draft.protocol}
          jumpHostId={draft.jump_host_id}
          address={draft.address}
          username={draft.username}
          password={password}
          hosts={hosts}
          disabled={busy}
          hasSavedPassword={saved.has_password}
          keepPassword={keepPassword}
          clearPassword={clear}
          onProtocolChange={protocol => { setDraft({ ...draft, protocol }); setPassword(''); setClear(false); }}
          onJumpHostChange={jump_host_id => setDraft({ ...draft, jump_host_id })}
          onAddressChange={address => setDraft({ ...draft, address })}
          onUsernameChange={username => { setDraft({ ...draft, username }); setPassword(''); }}
          onPasswordChange={next => { setPassword(next); setClear(false); }}
          onClearPasswordChange={setClear}
        />
      )}
      <p className="terminal-proxy-hint">{t('terminal.proxyHint')}</p>
      <div className="form-actions">
        <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary" disabled={busy || !saved}>{t('common.save')}</button>
      </div>
    </form>
  );
}
