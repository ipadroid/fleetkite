import { useConfirmation } from '../common/useConfirmation';
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useI18n } from '../../i18n';
import { api, type Host, type SSHCredential, type SSHCredentialInput, type SSHCredentialMethod } from '../../services/api';
import { useToast } from '../common/Toast';
import './SSHCredentials.css';

const methods: SSHCredentialMethod[] = ['password', 'key', 'both'];

export function CredentialSelect({ credentials, value, onChange }: {
  credentials: SSHCredential[];
  value: number;
  onChange: (value: number) => void;
}) {
  const { t } = useI18n();
  return <select className="form-input" aria-label={t('credentials.title')} required value={value || ''}
    onChange={event => onChange(Number(event.target.value))}>
    <option value="">{t('credentials.select')}</option>
    {credentials.map(credential => <option key={credential.id} value={credential.id}>
      {credential.name} · {credential.user} · {t(`credentials.method.${credential.method}`)}
    </option>)}
  </select>;
}

function CredentialModal({ title, busy, error, children, onClose }: {
  title: string;
  busy: boolean;
  error: string;
  children: ReactNode;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const label = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current;
    if (element && !element.open) element.showModal();
  }, []);
  return <dialog className="modal inventory-dialog credential-dialog" aria-labelledby={label} ref={dialog} onClose={onClose}
    onCancel={event => { if (busy) event.preventDefault(); }}>
    <header className="modal-header">
      <h2 className="modal-title" id={label}>{title}</h2>
      <button type="button" className="modal-close" aria-label={t('projects.close')} disabled={busy}
        onClick={() => dialog.current?.close()}>×</button>
    </header>
    {error && <p className="credential-error" role="alert">{error}</p>}
    {children}
  </dialog>;
}

export function CredentialEditor({ credential, source, linkedHosts, onClose, onSaved }: {
  credential?: SSHCredential;
  source?: Host;
  linkedHosts: Host[];
  onClose: () => void;
  onSaved: (id: number) => void;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = useState<SSHCredentialInput>({
    name: credential?.name ?? source?.name ?? '',
    user: credential?.user ?? '',
    method: credential?.method ?? 'password',
    password: '',
    key_path: credential?.key_path ?? '',
    use_ssh_agent: credential?.use_ssh_agent ?? false,
    key_passphrase: '',
  });
  const [busy, setBusy] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testHost, setTestHost] = useState(0);
  const [testOK, setTestOK] = useState(false);
  const [error, setError] = useState('');
  const needPassword = draft.method !== 'key';
  const keepPassphrase = credential?.has_key_passphrase && credential.key_path === draft.key_path;
  const hasSavedPassword = credential && credential.method !== 'key';

  async function save(event: FormEvent) {
    event.preventDefault();
    if (busy || testing) return;
    setBusy(true);
    setError('');
    try {
      let id: number;
      if (source) id = await api.inventory.saveHostAsSSHCredential(source.id, draft.name);
      else if (credential) {
        await api.inventory.updateSSHCredential(credential.id, draft);
        id = credential.id;
      } else id = await api.inventory.createSSHCredential(draft);
      onSaved(id);
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
    }
  }

  async function testDraft() {
    if (!credential || !testHost) return;
    setTesting(true);
    setError('');
    setTestOK(false);
    try {
      await api.inventory.testSSHCredential(credential.id, testHost, draft);
      setTestOK(true);
    } catch (error) {
      setError(String(error));
    } finally {
      setTesting(false);
    }
  }

  function changeDraft(input: SSHCredentialInput) {
    setTestOK(false);
    setDraft(input);
  }

  const locked = busy || testing;
  const title = t(source ? 'credentials.saveFromHost' : credential ? 'credentials.edit' : 'credentials.new');
  return <CredentialModal title={title} busy={locked} error={error} onClose={onClose}>
    <form className="credential-form" onSubmit={event => void save(event)}>
      <label>{t('credentials.name')}<input className="form-input" required autoFocus maxLength={255} disabled={locked}
        value={draft.name} onChange={event => changeDraft({ ...draft, name: event.target.value })} /></label>
      {source ? <p>{t('credentials.fromHostHint', { host: source.name || source.ip })}</p> : <>
        <label>{t('inventory.user')}<input className="form-input" required maxLength={255} disabled={locked}
          value={draft.user} onChange={event => changeDraft({ ...draft, user: event.target.value })} /></label>
        <label>{t('credentials.method')}<select className="form-input" disabled={locked} value={draft.method}
          onChange={event => changeDraft({ ...draft, method: event.target.value as SSHCredentialMethod })}>
          {methods.map(method => <option key={method} value={method}>{t(`credentials.method.${method}`)}</option>)}
        </select></label>
        {needPassword && <label>{t('inventory.password')}
          <input type="password" autoComplete="new-password" className="form-input" disabled={locked}
            required={!hasSavedPassword} value={draft.password}
            placeholder={hasSavedPassword ? t('credentials.keepPassword') : undefined}
            onChange={event => changeDraft({ ...draft, password: event.target.value })} /></label>}
        {draft.method !== 'password' && <label>{t('inventory.sshKeyPath')}
          <input className="form-input" required={!draft.use_ssh_agent} disabled={locked} value={draft.key_path}
            placeholder="~/.ssh/id_ed25519" onChange={event => changeDraft({ ...draft, key_path: event.target.value })} /></label>}
        {draft.method !== 'password' && draft.key_path && <label>{t('credentials.keyPassphrase')}
          <input type="password" autoComplete="new-password" className="form-input" disabled={locked || draft.clear_key_passphrase}
            placeholder={keepPassphrase ? t('credentials.keepPassphrase') : undefined} value={draft.key_passphrase ?? ''}
            onChange={event => changeDraft({ ...draft, key_passphrase: event.target.value })} />
        </label>}
        {draft.method !== 'password' && keepPassphrase && <label>
          <input type="checkbox" disabled={locked} checked={draft.clear_key_passphrase ?? false}
            onChange={event => changeDraft({ ...draft, clear_key_passphrase: event.target.checked, key_passphrase: '' })} />
          {t('credentials.clearPassphrase')}
        </label>}
        <label><input type="checkbox" disabled={locked} checked={draft.use_ssh_agent ?? false}
          onChange={event => changeDraft({ ...draft, use_ssh_agent: event.target.checked })} />
          {t('credentials.useAgent')}</label>
        {!!credential?.linked_hosts && <p className="credential-impact">
          {t('credentials.updateImpact', { count: credential.linked_hosts })}
        </p>}
      </>}
      {!!credential && linkedHosts.length > 0 && <div className="credential-probe">
        <label>{t('credentials.testHost')}<select className="form-input" value={testHost || ''} disabled={locked}
          onChange={event => { setTestHost(Number(event.target.value)); setTestOK(false); }}>
          <option value="">{t('credentials.selectTestHost')}</option>
          {linkedHosts.map(host => <option key={host.id} value={host.id}>
            {host.name ? `${host.name} · ` : ''}{host.ip}:{host.port || 22}
          </option>)}
        </select></label>
        <button type="button" className="btn btn-secondary btn-sm" disabled={locked || !testHost}
          onClick={() => void testDraft()}>{t(testing ? 'credentials.testing' : 'credentials.testDraft')}</button>
        {testOK && <p className="credential-probe-success" role="status">{t('credentials.testOK')}</p>}
      </div>}
      <div className="form-actions">
        <button type="button" className="btn btn-secondary" disabled={locked} onClick={onClose}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary" disabled={locked}>{t('common.save')}</button>
      </div>
    </form>
  </CredentialModal>;
}

export function CredentialBinding({ hosts, credentials, onClose, onSaved }: {
  hosts: Host[];
  credentials: SSHCredential[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const [selected, setSelected] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function bind(event: FormEvent) {
    event.preventDefault();
    if (!selected || !hosts.length) return;
    setBusy(true);
    setError('');
    try {
      await api.inventory.bindSSHCredential(hosts.map(host => host.id), selected);
      onSaved();
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
    }
  }

  return <CredentialModal title={t('credentials.bindCount', { count: hosts.length })} onClose={onClose} error={error} busy={busy}>
    <form className="credential-form" onSubmit={event => void bind(event)}>
      <p>{t('credentials.bindHint')}</p>
      <ul className="credential-host-list" aria-label={t('credentials.linkedHosts')}>
        {hosts.map(host => <li key={host.id}>{host.name || host.ip}<small>{host.name ? host.ip : ''}</small></li>)}
      </ul>
      <fieldset disabled={busy}><CredentialSelect credentials={credentials} value={selected} onChange={setSelected} /></fieldset>
      <div className="form-actions">
        <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary" disabled={busy || !selected}>{t('credentials.bind')}</button>
      </div>
    </form>
  </CredentialModal>;
}

export function SSHCredentials({ credentials, hosts, onEdit, onReload }: {
  credentials: SSHCredential[];
  hosts: Host[];
  onEdit: (credential: SSHCredential) => void;
  onReload: () => void;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const { requestConfirm, confirmation } = useConfirmation();
  const [removing, setRemoving] = useState<number>();
  const linkedByCredential = new Map<number, Host[]>();
  for (const host of hosts) {
    if (!host.credential_id) continue;
    const list = linkedByCredential.get(host.credential_id) ?? [];
    list.push(host);
    linkedByCredential.set(host.credential_id, list);
  }

  async function remove(credential: SSHCredential) {
    if (credential.linked_hosts || !await requestConfirm({
      title: t('credentials.deleteTitle'),
      message: t('credentials.removeConfirm', { name: credential.name }),
      confirmLabel: t('common.delete'),
      danger: true,
    })) return;
    setRemoving(credential.id);
    try {
      await api.inventory.deleteSSHCredential(credential.id);
      onReload();
    } catch (error) {
      toast.error(String(error));
      onReload();
    } finally {
      setRemoving(undefined);
    }
  }

  if (!credentials.length) return <p className="credential-empty">{t('credentials.empty')}</p>;
  return <div className="table-container credential-table">{confirmation}<table className="table">
    <thead><tr>
      <th scope="col">{t('credentials.name')}</th><th scope="col">{t('inventory.user')}</th>
      <th scope="col">{t('credentials.method')}</th><th scope="col">{t('credentials.linkedHosts')}</th>
      <th scope="col">{t('inventory.actions')}</th>
    </tr></thead>
    <tbody>{credentials.map(credential => <tr key={credential.id}>
      <td>{credential.name}</td><td>{credential.user}</td><td>{t(`credentials.method.${credential.method}`)}</td>
      <td>{credential.linked_hosts ? <details className="credential-linked">
        <summary>{credential.linked_hosts}</summary>
        <ul className="credential-host-list">{linkedByCredential.get(credential.id)?.map(host => <li key={host.id}>
          {host.name || host.ip}<small>{host.name ? host.ip : ''}</small>
        </li>)}</ul>
      </details> : '0'}</td>
      <td><div className="credential-row-actions">
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => onEdit(credential)}>{t('inventory.edit')}</button>
        <button type="button" className="btn btn-secondary btn-sm" disabled={!!credential.linked_hosts || removing !== undefined}
          title={credential.linked_hosts ? t('credentials.removeInUse') : undefined}
          onClick={() => void remove(credential)}>{t('inventory.delete')}</button>
      </div></td>
    </tr>)}</tbody>
  </table></div>;
}
