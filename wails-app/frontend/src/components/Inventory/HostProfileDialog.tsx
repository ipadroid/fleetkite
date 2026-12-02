import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { useI18n } from '../../i18n';
import { api, type Host, type HostProfile } from '../../services/api';
import { terminalEndpoint } from '../../services/terminal';
import './HostProfileDialog.css';

const views = ['overview', 'storage', 'network'] as const;
type ProfileView = typeof views[number];

function formatMiB(amount: number) {
  if (amount < 1024) return `${amount.toLocaleString()} MiB`;
  return `${(amount / 1024).toLocaleString(undefined, { maximumFractionDigits: 2 })} GiB`;
}

export function HostProfileDialog({ host, onClose, onCollected }: {
  host: Host;
  onClose: () => void;
  onCollected?: (os: string) => void;
}) {
  const { t } = useI18n();
  const titleId = useId();
  const viewId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const [profile, setProfile] = useState<HostProfile | null>(null);
  const [view, setView] = useState<ProfileView>('overview');
  const [loading, setLoading] = useState(true);
  const [collecting, setCollecting] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const modal = dialog.current;
    if (modal && !modal.open) modal.showModal();
    let live = true;
    api.inventory.getHostProfile(host.id).then(saved => {
      if (live) setProfile(saved);
    }).catch(error => {
      if (live) setError(String(error));
    }).finally(() => {
      if (live) setLoading(false);
    });
    return () => { live = false; };
  }, [host.id]);

  async function collect() {
    setCollecting(true);
    setError('');
    try {
      const result = await api.inventory.collectHostProfile(host.id);
      setProfile(result);
      onCollected?.(result.facts.os);
    } catch (err) {
      setError(String(err));
    } finally {
      setCollecting(false);
    }
  }

  const facts = profile?.facts;

  return <dialog ref={dialog} className="modal inventory-dialog inventory-profile-dialog" data-has-profile={!!facts}
    aria-labelledby={titleId} onClose={onClose} onCancel={event => { if (collecting) event.preventDefault(); }}>
    <header className="host-profile-header">
      <div className="host-profile-identity">
        <div className="host-profile-caption" id={titleId}>{t('inventory.profileTitle')}</div>
        <h2>{host.name || host.ip}</h2>
        <code>{terminalEndpoint({ ...host, user: host.ssh_user || host.user })}</code>
      </div>
      <div className="host-profile-header-actions">
        <button type="button" className="btn btn-primary btn-sm" disabled={loading || collecting} autoFocus
          onClick={() => void collect()}>{t(collecting ? 'inventory.profileCollecting' : 'inventory.profileCollect')}</button>
        <button type="button" className="modal-close" aria-label={t('projects.close')} disabled={collecting}
          onClick={() => dialog.current?.close()}>×</button>
      </div>
      {profile && <p className="host-profile-time">
        {t('inventory.profileTime', { time: new Date(profile.collected_at).toLocaleString() })}
      </p>}
    </header>
    {facts && <nav className="host-profile-views" aria-label={t('inventory.profileTitle')}>
      {views.map(section => <button key={section} type="button" aria-controls={viewId} aria-pressed={view === section}
        onClick={() => { setView(section); if (content.current) content.current.scrollTop = 0; }}>
        {t(`inventory.profileView.${section}`)}
      </button>)}
    </nav>}
    <div className="host-profile-content" id={viewId} ref={content} aria-busy={loading || collecting}>
      {error && <p role="alert" className="host-profile-error">{error}</p>}
      {loading ? <p role="status" className="host-profile-state">{t('common.loading')}</p>
        : !facts ? <p className="host-profile-state">{t('inventory.profileEmpty')}</p>
        : view === 'overview' ? <>
          <dl className="host-profile-metrics">
            <Metric label={t('inventory.profileOS')} value={facts.os} />
            <Metric label={t('inventory.profileCPU')} value={facts.cpu_model}
              detail={facts.logical_cpus > 0 && `${facts.logical_cpus.toLocaleString()} · ${t('inventory.profileLogicalCPUs')}`} />
            <Metric label={t('inventory.profileMemory')}
              value={facts.memory_mib > 0 && formatMiB(facts.memory_mib)}
              detail={facts.memory_mib >= 1024 && `${facts.memory_mib.toLocaleString()} MiB`} />
          </dl>
          <dl className="host-profile-facts">
            <div><dt>{t('inventory.profileHostname')}</dt><dd><code>{facts.hostname || '—'}</code></dd></div>
            <div><dt>{t('inventory.profileArchitecture')}</dt><dd><code>{facts.architecture || '—'}</code></dd></div>
            <div><dt>{t('inventory.profileKernel')}</dt><dd><code>{facts.kernel || '—'}</code></dd></div>
          </dl>
        </> : view === 'storage' ? <>
          <ProfileTable title={t('inventory.profileDisks')} widths={[42, 30, 28]} numericFrom={2}
            columns={[t('inventory.profileDevice'), t('inventory.profileDiskType'), t('inventory.profileCapacity')]}
            rows={(facts.disks ?? []).map(disk => [disk.name, disk.type, disk.size_bytes > 0 ? formatMiB(disk.size_bytes / 2 ** 20) : '—'])} />
          <ProfileTable title={t('inventory.profileMounts')} widths={[24, 38, 19, 19]} numericFrom={2}
            columns={[t('inventory.profileDevice'), t('inventory.profileMountPoint'), t('inventory.profileCapacity'), t('inventory.profileFree')]}
            rows={(facts.mounts ?? []).map(mount => [mount.device, mount.path, formatMiB(mount.size_mib), formatMiB(mount.free_mib)])} />
        </> : <ProfileTable title={t('inventory.profileNetworks')} widths={[30, 45, 25]}
          columns={[t('inventory.profileInterface'), 'MAC', t('inventory.profileLinkState')]}
          rows={(facts.interfaces ?? []).map(network => [network.name, network.mac || '—', network.state || '—'])} />}
    </div>
  </dialog>;
}

function Metric({ label, value, detail }: { label: string; value: ReactNode; detail?: ReactNode }) {
  return <div><dt>{label}</dt><dd>{value || '—'}{detail && <small>{detail}</small>}</dd></div>;
}

function ProfileTable({ title, columns, rows, widths, numericFrom = columns.length }: {
  title: string;
  columns: string[];
  rows: string[][];
  widths: number[];
  numericFrom?: number;
}) {
  const { t } = useI18n();
  return <section className="host-profile-section">
    <h3>{title}</h3>
    {rows.length ? <div className="host-profile-table">
      <table className="table" aria-label={title}>
        <colgroup>{widths.map((width, index) => <col key={index} style={{ width: `${width}%` }} />)}</colgroup>
        <thead><tr>{columns.map((name, index) => <th key={name} scope="col"
          data-numeric={index >= numericFrom}>{name}</th>)}</tr></thead>
        <tbody>{rows.map((row, index) => <tr key={index}>{row.map((value, column) => <td key={column}
          data-numeric={column >= numericFrom}>{value}</td>)}</tr>)}</tbody>
      </table>
    </div> : <p className="host-profile-state">{t('inventory.profileUnavailable')}</p>}
  </section>;
}
