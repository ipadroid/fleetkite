import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useI18n } from '../../i18n';
import { api, type AssetHostKeyStatus, type DiscoveryResult, type Host } from '../../services/api';

export const MAX_ASSET_OPERATION_TARGETS = 32;

function OperationDialog({ title, children, onClose, busy }: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  busy: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const { t } = useI18n();
  useEffect(() => { ref.current?.showModal(); }, []);
  return <dialog ref={ref} className="modal inventory-dialog asset-operation" aria-labelledby="asset-operation-title"
    onClose={onClose} onCancel={event => { if (busy) event.preventDefault(); }}>
    <header className="modal-header">
      <h2 className="modal-title" id="asset-operation-title">{title}</h2>
      <button type="button" className="modal-close" aria-label={t('projects.close')} disabled={busy}
        onClick={() => ref.current?.close()}>×</button>
    </header>
    {children}
  </dialog>;
}

export function AssetDiscovery({ onClose, onImported }: {
  onClose: () => void;
  onImported: (added: number, skipped: number) => void;
}) {
  const { t } = useI18n();
  const [cidr, setCIDR] = useState('');
  const [port, setPort] = useState('22');
  const [user, setUser] = useState('');
  const [result, setResult] = useState<DiscoveryResult>();
  const [selected, setSelected] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function discover() {
    setBusy(true);
    setError('');
    setResult(undefined);
    setSelected([]);
    try {
      const data = await api.inventory.discover(cidr, Number(port));
      setResult(data);
      setSelected(data.candidates.map((_, index) => index));
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
    }
  }

  async function importSelection() {
    if (!result) return;
    setBusy(true);
    setError('');
    try {
      const imported = await api.inventory.importDiscovered(selected.map(index => result.candidates[index]), user);
      onImported(imported.added, imported.skipped);
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
    }
  }

  return <OperationDialog title={t('operations.discover')} busy={busy} onClose={onClose}>
    <form className="asset-operation-fields" onSubmit={event => { event.preventDefault(); void discover(); }}>
      <label>{t('operations.cidr')}<input className="form-input" required disabled={busy} value={cidr}
        placeholder="192.168.1.0/24" onChange={event => setCIDR(event.target.value)} /></label>
      <label>{t('inventory.port')}<input className="form-input" type="number" required min={1} max={65535}
        disabled={busy} value={port} onChange={event => setPort(event.target.value)} /></label>
      <button className="btn btn-primary" disabled={busy}>{t('operations.scan')}</button>
    </form>
    <p>{t('operations.scope')}</p>
    {result && <>
      <p role="status">{t('operations.found', { checked: result.checked, found: result.candidates.length })}</p>
      {!!result.candidates.length && <>
        <div className="asset-operation-targets">{result.candidates.map((candidate, index) => <label key={candidate.ip}>
          <input type="checkbox" disabled={busy} checked={selected.includes(index)} onChange={event =>
            setSelected(event.target.checked ? [...selected, index] : selected.filter(value => value !== index))} />
          {candidate.ip}:{candidate.port}
        </label>)}</div>
        <label>{t('operations.importUser')}<input className="form-input" disabled={busy} maxLength={128}
          value={user} onChange={event => setUser(event.target.value)} /></label>
        <button className="btn btn-primary" type="button" disabled={busy || !selected.length}
          onClick={() => void importSelection()}>{t('operations.import', { count: selected.length })}</button>
      </>}
    </>}
    {busy && <p role="status">{t('common.loading')}</p>}
    {error && <p role="alert">{error}</p>}
  </OperationDialog>;
}

export function AdHocOperation({ hosts, onClose, onStart }: {
  hosts: Host[];
  onClose: () => void;
  onStart: (id: number) => void;
}) {
  const { t } = useI18n();
  const [command, setCommand] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function start() {
    setBusy(true);
    setError('');
    try {
      onStart(await api.inventory.startAdHoc(hosts.map(host => host.id), command));
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
    }
  }

  return <OperationDialog title={t('operations.adhoc')} busy={busy} onClose={onClose}>
    <form onSubmit={event => { event.preventDefault(); void start(); }}>
      <p>{t('operations.confirmTargets', { count: hosts.length })}</p>
      <ul className="asset-operation-targets">{hosts.map(host => <li key={host.id}>
        {host.name && `${host.name} · `}{host.ip}:{host.port || 22} · #{host.id}
      </li>)}</ul>
      <label>{t('operations.command')}<textarea className="form-input" rows={4} required disabled={busy}
        value={command} onChange={event => setCommand(event.target.value)} spellCheck={false} maxLength={8192} /></label>
      <p>{t('operations.commandHint')}</p>
      {error && <p role="alert">{error}</p>}
      <button className="btn btn-primary" disabled={busy || !command.trim() || hosts.length > MAX_ASSET_OPERATION_TARGETS}>
        {busy ? t('common.loading') : t('operations.run')}
      </button>
    </form>
  </OperationDialog>;
}

function hostEndpointLabel(host: Host) {
  const user = host.ssh_user || host.user;
  const endpoint = `${host.ip.includes(':') ? `[${host.ip}]` : host.ip}:${host.port || 22}`;
  return `${host.name ? `${host.name} · ` : ''}${user ? `${user}@` : ''}${endpoint} · #${host.id}`;
}

export function ReadOnlyInspection({ hosts, totalHosts, visibleHosts, onAddHost, onDiscover, onSelectHosts, onClose, onStart }: {
  hosts: Host[];
  totalHosts: number;
  visibleHosts: Host[];
  onAddHost: () => void;
  onDiscover: () => void;
  onSelectHosts: (ids: number[]) => void;
  onClose: () => void;
  onStart: (id: number) => void;
}) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [hostKeyChecks, setHostKeyChecks] = useState<AssetHostKeyStatus[]>();
  const [trustSelected, setTrustSelected] = useState<number[]>([]);
  const targetKey = hosts.map(host => host.id).join(',');

  useEffect(() => {
    setHostKeyChecks(undefined);
    setTrustSelected([]);
    setError('');
  }, [targetKey]);

  const unknownKeys = (hostKeyChecks ?? []).filter(item => item.status === 'unknown' && item.fingerprint);
  const mismatchKeys = (hostKeyChecks ?? []).filter(item => item.status === 'mismatch');

  async function runInspection() {
    setBusy(true);
    setError('');
    try {
      const executionId = await api.inventory.startReadOnlyInspection(hosts.map(host => host.id));
      onStart(executionId);
    } catch (failure) {
      setError(String(failure));
    } finally {
      setBusy(false);
    }
  }

  async function confirmAndInspect() {
    if (busy || hosts.length === 0 || hosts.length > MAX_ASSET_OPERATION_TARGETS) return;
    setBusy(true);
    setError('');
    try {
      const checks = await api.inventory.checkReadOnlyInspectionHostKeys(hosts.map(host => host.id));
      const pendingTrust = checks.filter(item => item.status === 'unknown' && item.fingerprint);
      if (pendingTrust.length > 0) {
        setHostKeyChecks(checks);
        setTrustSelected([]);
        return;
      }
      const executionId = await api.inventory.startReadOnlyInspection(hosts.map(host => host.id));
      onStart(executionId);
    } catch (failure) {
      setError(String(failure));
    } finally {
      setBusy(false);
    }
  }

  async function trustAndInspect() {
    const items = unknownKeys
      .filter(item => trustSelected.includes(item.host_id) && item.fingerprint)
      .map(item => ({ host_id: item.host_id, fingerprint: item.fingerprint! }));
    if (!items.length || busy) return;
    setBusy(true);
    setError('');
    try {
      await api.inventory.trustReadOnlyInspectionHostKeys(items);
      const executionId = await api.inventory.startReadOnlyInspection(hosts.map(host => host.id));
      onStart(executionId);
    } catch (failure) {
      setError(String(failure));
    } finally {
      setBusy(false);
    }
  }

  if (totalHosts === 0) {
    return <OperationDialog title={t('operations.readonlyInspect')} busy={false} onClose={onClose}>
      <p role="status">{t('operations.inspectEmptyAssets')}</p>
      <div className="asset-operation-actions">
        <button type="button" className="btn btn-primary" onClick={onAddHost}>{t('inventory.addHost')}</button>
        <button type="button" className="btn btn-secondary" onClick={onDiscover}>{t('operations.discover')}</button>
        <button type="button" className="btn btn-secondary" onClick={onClose}>{t('common.cancel')}</button>
      </div>
    </OperationDialog>;
  }

  if (hosts.length === 0) {
    const pickable = visibleHosts.slice(0, MAX_ASSET_OPERATION_TARGETS);
    return <OperationDialog title={t('operations.readonlyInspect')} busy={false} onClose={onClose}>
      <p role="status">{t(pickable.length > 0 ? 'operations.inspectNoSelection' : 'operations.inspectNoVisibleSelection')}</p>
      <div className="asset-operation-actions">
        {pickable.length > 0 && <button type="button" className="btn btn-primary"
          onClick={() => onSelectHosts(pickable.map(host => host.id))}>
          {t('operations.inspectSelectVisible', { count: pickable.length })}
        </button>}
        <button type="button" className="btn btn-secondary" onClick={onClose}>{t('operations.inspectPickInList')}</button>
      </div>
    </OperationDialog>;
  }

  if (hosts.length > MAX_ASSET_OPERATION_TARGETS) {
    return <OperationDialog title={t('operations.readonlyInspect')} busy={false} onClose={onClose}>
      <p role="alert">{t('operations.inspectLimitExceeded', { count: hosts.length, max: MAX_ASSET_OPERATION_TARGETS })}</p>
      <div className="asset-operation-actions">
        <button type="button" className="btn btn-secondary" onClick={onClose}>{t('common.cancel')}</button>
      </div>
    </OperationDialog>;
  }

  if (unknownKeys.length > 0) {
    return <OperationDialog title={t('operations.readonlyInspect')} busy={busy} onClose={onClose}>
      <div className="asset-operation-trust" role="alert">
        <strong>{t('operations.inspectTrustTitle')}</strong>
        <p>{t('operations.inspectTrustDesc', { count: unknownKeys.length })}</p>
        <div className="asset-operation-targets">
          {unknownKeys.map(item => <label key={item.host_id} className="asset-operation-trust-item">
            <input type="checkbox" disabled={busy} checked={trustSelected.includes(item.host_id)}
              onChange={event => setTrustSelected(previous => event.target.checked
                ? [...previous, item.host_id]
                : previous.filter(id => id !== item.host_id))} />
            <div>
              <div>{item.name ? `${item.name} · ` : ''}{item.ip}:{item.port} · #{item.host_id}</div>
              <code>{item.key_type || 'SSH'} · {item.fingerprint}</code>
            </div>
          </label>)}
        </div>
      </div>
      {mismatchKeys.length > 0 && <div className="asset-operation-trust-warning" role="alert">
        <strong>{t('operations.inspectMismatchTitle')}</strong>
        <ul>{mismatchKeys.map(item => <li key={item.host_id}>
          {item.name ? `${item.name} · ` : ''}{item.ip}:{item.port} — {item.error || item.fingerprint}
        </li>)}</ul>
      </div>}
      {error && <p role="alert">{error}</p>}
      <div className="asset-operation-actions">
        <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => setHostKeyChecks(undefined)}>
          {t('common.cancel')}
        </button>
        <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => void runInspection()}>
          {t('operations.inspectSkipTrust')}
        </button>
        <button type="button" className="btn btn-primary" disabled={busy || !trustSelected.length}
          onClick={() => void trustAndInspect()}>
          {busy ? t('common.loading') : t('operations.inspectTrustAndRun', { count: trustSelected.length })}
        </button>
      </div>
    </OperationDialog>;
  }

  return <OperationDialog title={t('operations.readonlyInspect')} busy={busy} onClose={onClose}>
    <form onSubmit={event => { event.preventDefault(); void confirmAndInspect(); }}>
      <p>{t('operations.inspectConfirmTargets', { count: hosts.length })}</p>
      <ul className="asset-operation-targets">{hosts.map(host => <li key={host.id}>
        {hostEndpointLabel(host)}{host.profile_os ? ` · ${host.profile_os}` : ''}
      </li>)}</ul>
      <div className="asset-operation-scope">
        <strong>{t('operations.inspectItemsTitle')}</strong>
        <ul>
          <li>{t('operations.inspectItemHostname')}</li>
          <li>{t('operations.inspectItemSystem')}</li>
          <li>{t('operations.inspectItemDisk')}</li>
        </ul>
        <p className="asset-operation-hint">{t('operations.inspectReadOnlyHint')}</p>
      </div>
      {error && <p role="alert">{error}</p>}
      <div className="asset-operation-actions">
        <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button type="submit" className="btn btn-primary" disabled={busy}>
          {busy ? t('common.loading') : t('operations.inspectRun')}
        </button>
      </div>
    </form>
  </OperationDialog>;
}
