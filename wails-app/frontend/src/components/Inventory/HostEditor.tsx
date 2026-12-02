import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type Group, type Host, type HostAuthMode, type SSHCredential } from '../../services/api';
import { hostGroupIds, hostVars } from '../../services/inventory-host';
import { useToast } from '../common/Toast';
import { emptySSHProxyDraft, SSHProxyFields, SSHProxyForm, type SSHProxyDraft } from './SSHProxyForm';
import { CredentialEditor, CredentialSelect } from './SSHCredentials';
import './HostEditor.css';

export type HostEditorTab = 'details' | 'proxy';

function initialForm(host: Host | undefined, hasCredentials: boolean, defaultGroupId?: number) {
  return {
    name: host?.name ?? '',
    notes: host?.notes ?? '',
    ip: host?.ip ?? '',
    port: (host?.port || 22) as number | '',
    user: host ? host.user || '' : 'root',
    password: '',
    key_path: host?.key_path ?? '',
    selectedGroups: host ? hostGroupIds(host) : defaultGroupId ? [defaultGroupId] : [],
    authMode: (host ? host.auth_mode ?? '' : hasCredentials ? 'credential' : 'host') as HostAuthMode,
    credentialID: host?.credential_id ?? 0,
    clearPassword: false,
  };
}

export function HostEditor({ hostID, initialTab, defaultGroupId, onClose, onSaved }: {
  hostID?: number;
  initialTab: HostEditorTab;
  defaultGroupId?: number;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const dialog = useRef<HTMLDialogElement>(null);
  const [resolvedHostID, setResolvedHostID] = useState<number | undefined>(hostID);
  const [tab, setTab] = useState<HostEditorTab>(initialTab);
  const [proxyVisited, setProxyVisited] = useState(initialTab === 'proxy');
  const [editingHost, setEditingHost] = useState<Host>();
  const [allHosts, setAllHosts] = useState<Host[]>([]);
  const [groups, setGroups] = useState<Group[]>([]);
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);
  const [credentialEditor, setCredentialEditor] = useState<{ source?: Host }>();
  const [hostForm, setHostForm] = useState<ReturnType<typeof initialForm>>();
  const [proxyDraft, setProxyDraft] = useState<SSHProxyDraft>(emptySSHProxyDraft);
  const [proxyDraftError, setProxyDraftError] = useState('');
  const [loadError, setLoadError] = useState('');
  const [saving, setSaving] = useState(false);
  const [proxySaving, setProxySaving] = useState(false);
  const busy = saving || proxySaving;
  const isEditing = resolvedHostID !== undefined;

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  useEffect(() => {
    let current = true;
    Promise.all([
      resolvedHostID === undefined ? Promise.resolve(undefined) : api.inventory.getHost(resolvedHostID),
      api.inventory.listGroups(),
      api.inventory.listSSHCredentials(),
      api.inventory.listHosts().catch(() => [] as Host[]),
    ]).then(([host, groupsList, credentialsList, hostsList]) => {
      if (!current) return;
      setEditingHost(host);
      setGroups(groupsList ?? []);
      setCredentials(credentialsList ?? []);
      setAllHosts((hostsList ?? []).filter(item => item.id !== resolvedHostID));
      setHostForm(previous => previous && resolvedHostID === hostID ? previous : initialForm(host, !!credentialsList?.length, defaultGroupId));
    }).catch(err => { if (current) setLoadError(String(err)); });
    return () => { current = false; };
  }, [resolvedHostID, hostID, defaultGroupId]);

  function selectTab(next: HostEditorTab, focus = false) {
    setTab(next);
    if (next === 'proxy') setProxyVisited(true);
    if (focus) document.getElementById(`host-edit-tab-${next}`)?.focus();
  }

  function validateNewHostProxy(): string | null {
    if (!proxyDraft.protocol) return null;
    if (proxyDraft.protocol === 'ssh_jump' && !proxyDraft.jump_host_id) {
      return t('terminal.pickJumpHost');
    }
    if (proxyDraft.protocol !== 'ssh_jump' && !proxyDraft.address.trim()) {
      return t('terminal.proxyAddress');
    }
    return null;
  }

  const handleSaveHost = async (e?: FormEvent) => {
    e?.preventDefault();
    if (saving || !hostForm) return;
    const address = hostForm.ip.trim();
    if (!address) {
      selectTab('details');
      showToast(t('inventory.hostAddressRequired'), 'warning');
      return;
    }
    if (hostForm.authMode === 'credential' && !hostForm.credentialID) {
      selectTab('details');
      showToast(t('credentials.select'), 'warning');
      return;
    }
    if (!isEditing) {
      const proxyValidation = validateNewHostProxy();
      if (proxyValidation) {
        selectTab('proxy');
        setProxyDraftError(proxyValidation);
        return;
      }
    }

    setSaving(true);
    setProxyDraftError('');
    try {
      const rawVars = editingHost?.vars;
      const vars = hostVars(rawVars);
      if (rawVars && !vars && rawVars.trim() !== 'null') throw new Error('主机变量必须是 JSON 对象');
      const hostVariables = vars ?? {};
      delete hostVariables.groups;
      const usingHostAuth = hostForm.authMode === 'host' || hostForm.authMode === '';
      const host: Partial<Host> = {
        name: hostForm.name.trim(),
        notes: hostForm.notes,
        ip: address,
        port: Number(hostForm.port) || 22,
        user: usingHostAuth ? hostForm.user.trim() : editingHost?.user ?? '',
        password: usingHostAuth ? hostForm.password : '',
        keep_password: !!editingHost?.has_password && (!usingHostAuth || (!hostForm.clearPassword && !hostForm.password)),
        key_path: usingHostAuth ? hostForm.key_path.trim() : editingHost?.key_path ?? '',
        auth_mode: hostForm.authMode,
        credential_id: hostForm.authMode === 'credential' ? hostForm.credentialID : 0,
        groups: hostForm.selectedGroups,
        vars: JSON.stringify(hostVariables),
      };
      if (editingHost) {
        await api.inventory.updateHost(editingHost.id, { ...host, id: editingHost.id });
        showToast(t('inventory.hostUpdated'), 'success');
      } else {
        const newHostID = await api.inventory.createHost(host);
        if (proxyDraft.protocol) {
          try {
            await api.terminal.saveProxy(newHostID, {
              protocol: proxyDraft.protocol,
              jump_host_id: proxyDraft.jump_host_id,
              address: proxyDraft.address.trim(),
              username: proxyDraft.username,
              password: proxyDraft.password,
              keep_password: false,
            });
          } catch (proxyErr) {
            // 主机已创建成功但代理保存失败：切至已建主机的代理页供修正，避免重复创建主机。
            onSaved();
            setResolvedHostID(newHostID);
            setProxyVisited(true);
            selectTab('proxy');
            showToast(String(proxyErr), 'error');
            return;
          }
        }
        showToast(t('inventory.hostCreated'), 'success');
      }
      onSaved();
      onClose();
    } catch (err) {
      showToast(t('inventory.hostSaveFailed', { error: String(err) }), 'error');
    } finally {
      setSaving(false);
    }
  };

  return (
    <dialog
      ref={dialog}
      className="modal inventory-dialog inventory-host-dialog"
      aria-labelledby="inventory-host-title"
      onClose={onClose}
      onCancel={event => { if (busy) event.preventDefault(); }}
    >
      <header className="modal-header">
        <h2 className="modal-title" id="inventory-host-title">
          {t(isEditing ? 'inventory.editHost' : 'inventory.addNewHost')}
        </h2>
        <button type="button" className="modal-close" aria-label={t('projects.close')} disabled={busy} onClick={onClose}>
          ×
        </button>
      </header>
      <div
        className="terminal-library-segments host-editor-tabs"
        role="tablist"
        aria-label={t(isEditing ? 'inventory.editHost' : 'inventory.addNewHost')}
        onKeyDown={event => {
          if (busy || !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
          event.preventDefault();
          selectTab(event.key === 'Home' ? 'details' : event.key === 'End' ? 'proxy' : tab === 'details' ? 'proxy' : 'details', true);
        }}
      >
        {(['details', 'proxy'] as const).map(item => (
          <button
            type="button"
            role="tab"
            key={item}
            id={`host-edit-tab-${item}`}
            aria-selected={tab === item}
            aria-controls={`host-edit-${item}`}
            tabIndex={tab === item ? 0 : -1}
            disabled={busy}
            onClick={() => selectTab(item)}
          >
            <span>{t(item === 'proxy' ? 'terminal.proxy' : 'inventory.hostDetailsTab')}</span>
            {item === 'proxy' && !isEditing && proxyDraft.protocol && (
              <span className="host-editor-tab-badge">{t('inventory.proxyConfigured')}</span>
            )}
          </button>
        ))}
      </div>
      {loadError && <p className="terminal-workspace-error" role="alert">{loadError}</p>}
      {!hostForm && !loadError && <p role="status">{t('common.loading')}</p>}
      {hostForm && (
        <form
          onSubmit={handleSaveHost}
          hidden={tab !== 'details'}
          id="host-edit-details"
          role="tabpanel"
          aria-labelledby="host-edit-tab-details"
        >
          <fieldset className="host-edit-fields" disabled={saving}>
            <div className="host-edit-fields-grid">
            <div className="form-group">
              <label className="form-label" htmlFor="inventory-host-name">{t('inventory.hostName')}</label>
              <input
                id="inventory-host-name"
                className="form-input"
                type="text"
                autoFocus={!isEditing}
                value={hostForm.name}
                onChange={event => setHostForm({ ...hostForm, name: event.target.value })}
              />
            </div>
            <div className="host-editor-row-addr">
              <div className="form-group">
                <label className="form-label" htmlFor="inventory-host-address">{t('inventory.ipAddress')} *</label>
                <input
                  id="inventory-host-address"
                  type="text"
                  className="form-input"
                  placeholder={t('inventory.hostAddressExample')}
                  autoCapitalize="none"
                  spellCheck={false}
                  value={hostForm.ip}
                  onChange={e => setHostForm({ ...hostForm, ip: e.target.value })}
                  required
                />
              </div>
              <div className="form-group">
                <label className="form-label" htmlFor="inventory-host-port">{t('inventory.port')}</label>
                <input
                  id="inventory-host-port"
                  type="number"
                  min={1}
                  max={65535}
                  required
                  className="form-input"
                  value={hostForm.port}
                  onChange={e => setHostForm({ ...hostForm, port: e.target.value === '' ? '' : Number(e.target.value) })}
                />
              </div>
            </div>

            <div className="host-editor-section">
              <div className="form-group">
                <label className="form-label" htmlFor="inventory-auth-mode">{t('credentials.auth')}</label>
                <select
                  id="inventory-auth-mode"
                  className="form-input"
                  value={hostForm.authMode}
                  onChange={event => setHostForm({ ...hostForm, authMode: event.target.value as HostAuthMode })}
                >
                  <option value="credential">{t('credentials.useSaved')}</option>
                  <option value="host">{t('credentials.useHost')}</option>
                  <option value="global">{t('credentials.useGlobal')}</option>
                  {editingHost && !editingHost.auth_mode && <option value="">{t('credentials.useLegacy')}</option>}
                </select>
              </div>
              {hostForm.authMode === 'credential' ? (
                <div className="host-auth-credential-row">
                  <CredentialSelect
                    credentials={credentials}
                    value={hostForm.credentialID}
                    onChange={credentialID => setHostForm({ ...hostForm, credentialID })}
                  />
                  <button
                    type="button"
                    className="btn btn-secondary btn-sm"
                    onClick={() => setCredentialEditor({})}
                  >
                    + {t('credentials.new')}
                  </button>
                </div>
              ) : hostForm.authMode === 'global' ? null : (
                <>
                  <div className="form-group">
                    <label className="form-label" htmlFor="inventory-host-user">{t('inventory.user')}</label>
                    <input
                      id="inventory-host-user"
                      type="text"
                      className="form-input"
                      required={hostForm.authMode === 'host'}
                      value={hostForm.user}
                      onChange={event => setHostForm({ ...hostForm, user: event.target.value })}
                      placeholder="root"
                    />
                  </div>
                  <div className="host-editor-row-2">
                    <div className="form-group">
                      <label className="form-label" htmlFor="inventory-host-password">{t('inventory.password')}</label>
                      <input
                        id="inventory-host-password"
                        type="password"
                        autoComplete="new-password"
                        className="form-input"
                        value={hostForm.password}
                        onChange={event => setHostForm({ ...hostForm, password: event.target.value, clearPassword: false })}
                        placeholder={editingHost?.has_password ? t('credentials.keepPassword') : t('inventory.passwordHint')}
                      />
                    </div>
                    <div className="form-group">
                      <label className="form-label" htmlFor="inventory-host-key">{t('inventory.sshKeyPath')}</label>
                      <input
                        id="inventory-host-key"
                        className="form-input"
                        value={hostForm.key_path}
                        onChange={event => setHostForm({ ...hostForm, key_path: event.target.value })}
                        placeholder="~/.ssh/id_ed25519"
                      />
                    </div>
                  </div>
                  <div className="host-auth-meta-actions">
                    {editingHost?.has_password && !hostForm.password && (
                      <label className="credential-keep-password">
                        <input
                          type="checkbox"
                          checked={hostForm.clearPassword}
                          onChange={event => setHostForm({ ...hostForm, clearPassword: event.target.checked })}
                        />
                        {t('credentials.clearHostPassword')}
                      </label>
                    )}
                    {editingHost && (!editingHost.auth_mode || editingHost.auth_mode === 'host') &&
                      (editingHost.has_password || editingHost.key_path) && (
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          onClick={() => setCredentialEditor({ source: editingHost })}
                        >
                          {t('credentials.saveFromHost')}
                        </button>
                      )}
                  </div>
                </>
              )}
            </div>

            {groups.length > 0 && (
              <div className="form-group">
                <label className="form-label">{t('inventory.groups')}</label>
                <div className="host-group-chips">
                  {groups.map(g => {
                    const isChecked = hostForm.selectedGroups.includes(g.id);
                    return (
                      <label key={g.id} className="host-group-chip" data-selected={isChecked}>
                        <input
                          type="checkbox"
                          checked={isChecked}
                          onChange={e => {
                            if (e.target.checked) {
                              setHostForm({ ...hostForm, selectedGroups: [...hostForm.selectedGroups, g.id] });
                            } else {
                              setHostForm({
                                ...hostForm,
                                selectedGroups: hostForm.selectedGroups.filter(id => id !== g.id),
                              });
                            }
                          }}
                        />
                        <span>{g.name}</span>
                      </label>
                    );
                  })}
                </div>
              </div>
            )}

            <div className="form-group">
              <label className="form-label" htmlFor="inventory-host-notes">{t('inventory.hostNotes')}</label>
              <textarea
                id="inventory-host-notes"
                className="form-input"
                rows={2}
                value={hostForm.notes}
                onChange={event => setHostForm({ ...hostForm, notes: event.target.value })}
              />
            </div>
            </div>
          </fieldset>
          <div className="form-actions">
            <button type="button" className="btn btn-secondary" disabled={saving} onClick={onClose}>
              {t('common.cancel')}
            </button>
            <button type="submit" className="btn btn-primary" disabled={saving}>
              {t('common.save')}
            </button>
          </div>
        </form>
      )}
      <section role="tabpanel" id="host-edit-proxy" aria-labelledby="host-edit-tab-proxy" hidden={tab !== 'proxy'}>
        {isEditing ? (
          editingHost && proxyVisited && (
            <SSHProxyForm
              host={{ ...editingHost, user: editingHost.ssh_user || editingHost.user }}
              onClose={onClose}
              onBusyChange={setProxySaving}
            />
          )
        ) : (
          <form className="terminal-proxy-form" onSubmit={handleSaveHost}>
            {proxyDraftError && <p className="terminal-workspace-error" role="alert">{proxyDraftError}</p>}
            <SSHProxyFields
              protocol={proxyDraft.protocol}
              jumpHostId={proxyDraft.jump_host_id}
              address={proxyDraft.address}
              username={proxyDraft.username}
              password={proxyDraft.password}
              hosts={allHosts}
              disabled={saving}
              onProtocolChange={protocol => {
                setProxyDraftError('');
                setProxyDraft({ ...proxyDraft, protocol, password: '' });
              }}
              onJumpHostChange={jump_host_id => {
                setProxyDraftError('');
                setProxyDraft({ ...proxyDraft, jump_host_id });
              }}
              onAddressChange={address => {
                setProxyDraftError('');
                setProxyDraft({ ...proxyDraft, address });
              }}
              onUsernameChange={username => setProxyDraft({ ...proxyDraft, username, password: '' })}
              onPasswordChange={password => setProxyDraft({ ...proxyDraft, password })}
            />
            <p className="terminal-proxy-hint">{t('terminal.proxyHint')}</p>
            <div className="form-actions">
              <button type="button" className="btn btn-secondary" disabled={saving} onClick={onClose}>
                {t('common.cancel')}
              </button>
              <button type="submit" className="btn btn-primary" disabled={saving || !hostForm}>
                {t('common.save')}
              </button>
            </div>
          </form>
        )}
      </section>
      {credentialEditor && (
        <CredentialEditor
          source={credentialEditor.source}
          linkedHosts={[]}
          onClose={() => setCredentialEditor(undefined)}
          onSaved={id => {
            setCredentialEditor(undefined);
            setHostForm(previous => previous && { ...previous, credentialID: id, authMode: 'credential' });
            showToast(t('credentials.saved'), 'success');
            onSaved();
            void api.inventory.listSSHCredentials().then(items => setCredentials(items ?? [])).catch(err =>
              showToast(String(err), 'error'));
          }}
        />
      )}
    </dialog>
  );
}
