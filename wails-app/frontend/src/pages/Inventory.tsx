import { useConfirmation } from '../components/common/useConfirmation';
import { Fragment, useState, useEffect, useMemo, useRef } from 'react';
import { useI18n } from '../i18n';
import { api, Host, Group, PingResult, type SSHCredential } from '../services/api';
import { sshDiagnostic } from '../services/ssh-diagnostics';
import { useToast } from '../components/common/Toast';
import { HostColumns, hostColumns, useHostColumns } from '../components/Inventory/HostColumns';
import { GroupEditor } from '../components/Inventory/GroupEditor';
import { CredentialBinding, CredentialEditor, SSHCredentials } from '../components/Inventory/SSHCredentials';
import { hostGroupIds } from '../services/inventory-host';
import { HostProfileDialog } from '../components/Inventory/HostProfileDialog';
import { AssetDiscovery, AdHocOperation, ReadOnlyInspection } from '../components/Inventory/AssetOperations';
import { InventoryImportDialog } from '../components/Inventory/InventoryImportDialog';
import { ExecutionConsoleModal } from '../components/Execution/ExecutionConsoleModal';
import { createPortal } from 'react-dom';
import { ClipboardSetText } from '../../wailsjs/runtime/runtime';
import { Icon, IconButton } from '../components/common/ActionIcon';
import '../App.css';
import './Inventory.css';

type TabType = 'hosts' | 'groups' | 'credentials';

const PROTOCOLS = ['ping', 'ssh'] as const;
type ProbeProtocol = typeof PROTOCOLS[number];
const PROTOCOL_LABELS: Record<ProbeProtocol, string> = { ping: 'Ping', ssh: 'SSH' };
type HostProbeStatus = { phase: 'queued' | 'testing' } | (PingResult & { phase: 'finished' });
type HostProbeStates = Partial<Record<ProbeProtocol, HostProbeStatus>>;

interface GroupProbe {
  name: string;
  hostIds: Set<number>;
}

const MAX_CONCURRENT_PROBES = 4;

function ProbeStatus({ status }: { status?: HostProbeStatus }) {
  const { t, language } = useI18n();
  if (!status) return <span className="badge badge-secondary">{t('inventory.untested')}</span>;
  if (status.phase !== 'finished') {
    return <span className="badge badge-info">{t(status.phase === 'queued' ? 'inventory.pingPending' : 'inventory.pinging')}</span>;
  }
  if (status.success) return <span className="badge badge-success">{t('inventory.probeSuccess')} ({status.latency_ms}ms)</span>;
  const diagnostic = sshDiagnostic(status.ssh_stage, language === 'zh', status.error);
  return (
    <div>
      <span className="badge badge-danger">{t('inventory.probeFailure')}</span>
      {diagnostic && <span className="inventory-probe-error">{diagnostic}</span>}
      {status.error && <span className="inventory-probe-error" title={status.error}>{status.error}</span>}
    </div>
  );
}

function hostAddress(host: Host) {
  return `${host.ip.includes(':') ? `[${host.ip}]` : host.ip}:${host.port || 22}`;
}

function hostSSHCommand(host: Host) {
  const quote = (value: string) => "'" + value.replace(/'/g, "'\\''") + "'";
  const user = host.ssh_user || host.user;
  return `ssh -p ${host.port || 22}${user ? ` -l ${quote(user)}` : ''} -- ${quote(host.ip)}`;
}

function CompactProbe({ protocol, status, onProbe }: { protocol: ProbeProtocol; status?: HostProbeStatus; onProbe: () => void }) {
  const { t, language } = useI18n();
  const label = PROTOCOL_LABELS[protocol];
  const pending = status && status.phase !== 'finished';
  const result = status?.phase === 'finished' ? status : undefined;
  const detail = result ? result.success ? `${result.latency_ms}ms`
    : [t('inventory.probeFailure'), sshDiagnostic(result.ssh_stage, language === 'zh', result.error), result.error].filter(Boolean).join(' · ')
    : t(pending ? 'inventory.pinging' : 'inventory.untested');
  return <button type="button" className={`badge inventory-probe-pill badge-${result ? result.success ? 'success' : 'danger' : pending ? 'info' : 'secondary'}`}
    title={`${label} · ${detail}`} aria-label={`${label} · ${detail}`} disabled={pending} onClick={onProbe}>
    <span aria-hidden="true" />{label}{result?.success ? ` ${result.latency_ms}ms` : ''}
  </button>;
}

function ProbeProgress({ done, total }: { done: number; total: number }) {
  const { t } = useI18n();
  const complete = total > 0 && done === total;
  return <p role="status" className={`inventory-probe-progress${complete ? ' is-complete' : ''}`}>
    {t(complete ? 'inventory.pingProgress' : 'inventory.probeProgress', { done, total })}
  </p>;
}

function ProbeSummary({ protocol, succeeded, failed, total, running, onProbe }: {
  protocol: ProbeProtocol;
  succeeded: number;
  failed: number;
  total: number;
  running: boolean;
  onProbe: () => void;
}) {
  const { t } = useI18n();
  const label = PROTOCOL_LABELS[protocol];
  const probeTitle = t('inventory.probeOnly', { protocol: label });
  return <section className="inventory-probe-summary" aria-label={t('inventory.probeTitle', { protocol: label })}>
    <div className="inventory-probe-summary-header">
      <h3>{t('inventory.probeTitle', { protocol: label })}</h3>
      <button type="button" className="btn btn-secondary inventory-probe-trigger" onClick={onProbe}
        title={probeTitle} aria-label={probeTitle} aria-busy={running} disabled={running || total === 0}>
        <span aria-hidden="true">{running ? '↻' : '⚡'}</span>
      </button>
    </div>
    <div className="inventory-probe-counts" title={t('inventory.probeFailureCount', { count: failed })}>
      <span className="inventory-probe-success" aria-label={t('inventory.probeSuccessCount', { count: succeeded })}>{succeeded}</span>
      <small>/ {total}</small>
    </div>
    <ProbeProgress done={succeeded + failed} total={total} />
  </section>;
}

function ProbeButton({ host, statuses, onProbe }: {
  host: Host;
  statuses?: HostProbeStates;
  onProbe: (host: Host) => void;
}) {
  const { t } = useI18n();
  const running = PROTOCOLS.some(protocol => {
    const status = statuses?.[protocol];
    return status && status.phase !== 'finished';
  });
  return <button type="button" className="btn btn-secondary btn-sm" onClick={() => onProbe(host)}
    disabled={running}>⚡ {t('inventory.ping')}</button>;
}

function GroupHostsTable({ name, hosts, statuses, onProbe, onRemove, removingHosts, onOpenTerminal }: {
  name: string;
  hosts: Host[];
  statuses: Record<number, HostProbeStates>;
  onProbe: (host: Host) => void;
  onRemove?: (host: Host) => void;
  removingHosts?: Set<number>;
  onOpenTerminal?: (host: Host) => void;
}) {
  const { t } = useI18n();
  if (hosts.length === 0) return <p className="inventory-empty-members">{t('inventory.noGroupHosts')}</p>;
  return (
    <div className="table-container inventory-members-table">
      <table className="table" aria-label={t('inventory.groupHostList', { name })}>
        <thead>
          <tr>
            <th scope="col">{t('inventory.hostName')}</th>
            <th scope="col">{t('inventory.ipAddress')}</th>
            <th scope="col">{t('inventory.port')}</th>
            <th scope="col">{t('inventory.user')}</th>
            {PROTOCOLS.map(protocol => <th key={protocol} scope="col">{PROTOCOL_LABELS[protocol]}</th>)}
            <th scope="col" className="inventory-member-actions">{t('inventory.actions')}</th>
          </tr>
        </thead>
        <tbody>
          {hosts.map(host => (
            <tr key={host.id}>
              <td className="inventory-host-name">{host.name || '—'}</td>
              <td>{host.ip}</td>
              <td>{host.port || 22}</td>
              <td>{host.ssh_user || host.user}</td>
              {PROTOCOLS.map(protocol => <td key={protocol}><ProbeStatus status={statuses[host.id]?.[protocol]} /></td>)}
              <td className="inventory-member-actions">
                <div>
                  <ProbeButton host={host} statuses={statuses[host.id]} onProbe={onProbe} />
                  {onOpenTerminal && <button type="button" className="btn btn-secondary btn-sm"
                    onClick={() => onOpenTerminal(host)}>{t('inventory.terminal')}</button>}
                  {onRemove && <button type="button" className="btn btn-danger btn-sm"
                    disabled={removingHosts?.has(host.id)} onClick={() => onRemove(host)}>
                    {t('inventory.removeFromGroup')}
                  </button>}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Inventory({ onOpenTerminal, onEditHost, onSecurityAudit, hostRevision }: {
  onOpenTerminal: (host: Host) => void;
  onEditHost: (id?: number) => void;
  onSecurityAudit?: (hostIds: number[]) => void;
  hostRevision: number;
}) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const { requestConfirm, confirmation } = useConfirmation();
  const [activeTab, setActiveTab] = useState<TabType>('hosts');
  const [hosts, setHosts] = useState<Host[]>([]);
  const [groups, setGroups] = useState<Group[]>([]);
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);
  const [credentialEditor, setCredentialEditor] = useState<{ credential?: SSHCredential; source?: Host }>();
  const [credentialTargets, setCredentialTargets] = useState<Host[]>();
  const [loading, setLoading] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [rowMenu, setRowMenu] = useState<{ host: Host; trigger: HTMLButtonElement }>();
  const menuRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!rowMenu) return;
    menuRef.current?.querySelector('button')?.focus();
    const dismiss = () => setRowMenu(undefined);
    const outside = (event: PointerEvent) => {
      if (!menuRef.current?.contains(event.target as Node) && !rowMenu.trigger.contains(event.target as Node)) dismiss();
    };
    document.addEventListener('pointerdown', outside);
    window.addEventListener('resize', dismiss);
    window.addEventListener('scroll', dismiss, true);
    return () => {
      document.removeEventListener('pointerdown', outside);
      window.removeEventListener('resize', dismiss);
      window.removeEventListener('scroll', dismiss, true);
    };
  }, [rowMenu]);

  function closeRowMenu() {
    rowMenu?.trigger.focus();
    setRowMenu(undefined);
  }

  async function copyHost(value: string) {
    try {
      if (!await ClipboardSetText(value)) throw new Error();
      showToast(t('terminal.addressCopied'), 'success');
    } catch {
      showToast(t('terminal.copyFailed'), 'error');
    }
  }

  const [profileHost, setProfileHost] = useState<Host>();
  const [selectedHosts, setSelectedHosts] = useState<number[]>([]);
  const [operation, setOperation] = useState<'discovery' | 'adhoc' | 'inspection'>();
  const [adHocRun, setAdHocRun] = useState<{ id: number; mode: 'adhoc' | 'inspection' }>();
  const [importDialogOpen, setImportDialogOpen] = useState(false);
  const [moreActionsOpen, setMoreActionsOpen] = useState(false);
  const moreActionsRef = useRef<HTMLDivElement>(null);
  const moreActionsBtnRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (activeTab !== 'hosts') setMoreActionsOpen(false);
  }, [activeTab]);

  useEffect(() => {
    if (!moreActionsOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!moreActionsRef.current?.contains(event.target as Node)) {
        setMoreActionsOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setMoreActionsOpen(false);
        moreActionsBtnRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [moreActionsOpen]);
  const selectedHostIds = useMemo(() => new Set(selectedHosts), [selectedHosts]);
  const commandTargets = hosts.filter(host => selectedHostIds.has(host.id));
  const [groupFilter, setGroupFilter] = useState('');
  const [hiddenColumns, setHiddenColumns] = useHostColumns();
  const visibleColumns = hostColumns.filter(column => !hiddenColumns.includes(column.id));
  const [removingHosts, setRemovingHosts] = useState<Set<number>>(() => new Set());

  const [statusMap, setStatusMap] = useState<Record<number, HostProbeStates>>({});
  const [probingProtocols, setProbingProtocols] = useState<Set<ProbeProtocol>>(() => new Set());
  const [expandedGroups, setExpandedGroups] = useState<Set<number>>(() => new Set());
  const [groupToReveal, setGroupToReveal] = useState<number | null>(null);
  const groupJumpTarget = useRef<HTMLButtonElement>(null);
  const [groupProbe, setGroupProbe] = useState<GroupProbe | null>(null);
  const probeDialog = useRef<HTMLDialogElement>(null);
  const groupProbes = useRef(new Map<number, GroupProbe>());
  const pendingProbes = useRef(new Map<string, Promise<void>>());
  const probeQueue = useRef<(() => void)[]>([]);
  const activeProbes = useRef(0);
  const groupsById = useMemo(() => new Map(groups.map(group => [group.id, group])), [groups]);

  const hostsByGroup = useMemo(() => {
    const members = new Map<number, Host[]>();
    for (const host of hosts) {
      for (const id of new Set(hostGroupIds(host))) {
        const list = members.get(id) ?? [];
        list.push(host);
        members.set(id, list);
      }
    }
    return members;
  }, [hosts]);

  const [hostToDelete, setHostToDelete] = useState<Host | null>(null);
  const [deletingHost, setDeletingHost] = useState(false);
  const deleteDialog = useRef<HTMLDialogElement>(null);
  // 分组表单
  const [showGroupModal, setShowGroupModal] = useState(false);
  const [editingGroup, setEditingGroup] = useState<Group | null>(null);

  useEffect(() => {
    void loadData();
  }, [hostRevision]);

  useEffect(() => {
    const dialog = probeDialog.current;
    if (dialog && !dialog.open) dialog.showModal();
  }, [groupProbe]);

  useEffect(() => {
    const dialog = deleteDialog.current;
    if (dialog && !dialog.open) dialog.showModal();
  }, [hostToDelete]);

  useEffect(() => {
    if (activeTab !== 'groups' || groupToReveal === null || loading) return;
    const target = groupJumpTarget.current;
    target?.focus({ preventScroll: true });
    target?.scrollIntoView({ block: 'center' });
    setGroupToReveal(null);
  }, [activeTab, groupToReveal, loading]);

  const loadData = async () => {
    setLoading(true);
    try {
      const [hList, gList, cList] = await Promise.all([
        api.inventory.listHosts(),
        api.inventory.listGroups(),
        api.inventory.listSSHCredentials(),
      ]);
      setHosts(hList || []);
      const existingIds = new Set((hList ?? []).map(host => host.id));
      setSelectedHosts(previous => previous.filter(id => existingIds.has(id)));
      setGroups(gList || []);
      setCredentials(cList || []);
      setGroupFilter(previous => previous === 'ungrouped' || gList?.some(group => String(group.id) === previous) ? previous : '');
    } catch (err: any) {
      showToast('加载资产数据失败: ' + (err?.message || err), 'error');
    } finally {
      setLoading(false);
    }
  };

  const drainProbeQueue = () => {
    while (activeProbes.current < MAX_CONCURRENT_PROBES && probeQueue.current.length > 0) {
      const next = probeQueue.current.shift()!;
      activeProbes.current++;
      next();
    }
  };

  const probeHost = (id: number, protocol: ProbeProtocol): Promise<void> => {
    const key = `${id}:${protocol}`;
    const pending = pendingProbes.current.get(key);
    if (pending) return pending;

    const setProbeStatus = (status: HostProbeStatus) => setStatusMap(previous => ({
      ...previous, [id]: { ...previous[id], [protocol]: status },
    }));
    setProbeStatus({ phase: 'queued' });
    const result = new Promise<void>(resolve => {
      probeQueue.current.push(async () => {
        setProbeStatus({ phase: 'testing' });
        let outcome: PingResult;
        try {
          outcome = await (protocol === 'ping' ? api.inventory.probeICMP(id) : api.inventory.probeSSH(id));
        } catch (error) {
          outcome = { success: false, latency_ms: 0, error: error instanceof Error ? error.message : String(error) };
        }
        setProbeStatus({ ...outcome, phase: 'finished' });
        pendingProbes.current.delete(key);
        activeProbes.current--;
        resolve();
        drainProbeQueue();
      });
    });
    pendingProbes.current.set(key, result);
    drainProbeQueue();
    return result;
  };

  const handlePingHost = (host: Host) => Promise.all(PROTOCOLS.map(protocol => probeHost(host.id, protocol)));

  const probeInventory = async (protocols: readonly ProbeProtocol[]) => {
    if (hosts.length === 0 || protocols.some(protocol => probingProtocols.has(protocol))) return;
    setProbingProtocols(previous => new Set([...previous, ...protocols]));
    try {
      await Promise.all(hosts.flatMap(host => protocols.map(protocol => probeHost(host.id, protocol))));
    } finally {
      setProbingProtocols(previous => new Set([...previous].filter(protocol => !protocols.includes(protocol))));
    }
  };

  const handlePingGroup = async (group: Group, members: Host[]) => {
    const running = groupProbes.current.get(group.id);
    if (running) {
      setGroupProbe(running);
      return;
    }
    if (members.length === 0) return;
    const run = { name: group.name, hostIds: new Set(members.map(host => host.id)) };
    groupProbes.current.set(group.id, run);
    setGroupProbe(run);
    setExpandedGroups(previous => new Set(previous).add(group.id));
    await Promise.all(members.map(handlePingHost));
    groupProbes.current.delete(group.id);
  };

  const handleDeleteHost = async () => {
    if (!hostToDelete || deletingHost) return;
    setDeletingHost(true);
    try {
      await api.inventory.deleteHost(hostToDelete.id);
      deleteDialog.current?.close();
      showToast('主机已删除', 'info');
      loadData();
    } catch (err: any) {
      showToast('删除主机失败: ' + (err?.message || err), 'error');
    } finally {
      setDeletingHost(false);
    }
  };

  const revealGroup = (id: number) => {
    setExpandedGroups(previous => new Set(previous).add(id));
    setGroupToReveal(id);
    setActiveTab('groups');
  };

  const handleOpenCreateGroup = () => {
    setEditingGroup(null);
    setShowGroupModal(true);
  };

  const handleOpenEditGroup = (group: Group) => {
    setEditingGroup(group);
    setShowGroupModal(true);
  };

  const handleDeleteGroup = async ({ id, name }: Group) => {
    if (!await requestConfirm({
      title: t('inventory.deleteGroup'),
      message: t('inventory.confirmDeleteGroup', { name }),
      confirmLabel: t('common.delete'),
      danger: true,
    })) return;
    try {
      await api.inventory.deleteGroup(id);
      showToast('分组已删除', 'info');
      loadData();
    } catch (err: any) {
      showToast('删除分组失败: ' + (err?.message || err), 'error');
    }
  };

  const handleRemoveFromGroup = async (host: Host, group: Group) => {
    if (removingHosts.has(host.id)) return;
    setRemovingHosts(previous => new Set(previous).add(host.id));
    try {
      await api.inventory.removeHostFromGroup(host.id, group.id);
      setHosts(previous => previous.map(item => item.id === host.id
        ? { ...item, groups: hostGroupIds(item).filter(id => id !== group.id) }
        : item));
      showToast(t('inventory.removedFromGroup', { ip: host.ip, group: group.name }), 'success');
    } catch (error) {
      showToast(t('inventory.removeFromGroupFailed', { error: error instanceof Error ? error.message : String(error) }), 'error');
    } finally {
      setRemovingHosts(previous => {
        const next = new Set(previous);
        next.delete(host.id);
        return next;
      });
    }
  };

  const query = searchQuery.trim().toLowerCase();
  const filteredHosts = hosts.filter(host => {
    if (![host.name ?? '', host.ip, host.ssh_user ?? host.user, host.profile_os ?? ''].some(value => value.toLowerCase().includes(query))) return false;
    if (!groupFilter) return true;
    if (groupFilter !== 'ungrouped') return hostGroupIds(host).includes(Number(groupFilter));
    return !hostGroupIds(host).some(id => groupsById.has(id));
  });

  const probeHosts = groupProbe ? hosts.filter(host => groupProbe.hostIds.has(host.id)) : [];
  const completedGroupProbes = probeHosts.filter(host =>
    PROTOCOLS.every(protocol => statusMap[host.id]?.[protocol]?.phase === 'finished')
  ).length;
  const probeMetrics = PROTOCOLS.map(protocol => {
    let succeeded = 0;
    let failed = 0;
    for (const host of hosts) {
      const status = statusMap[host.id]?.[protocol];
      if (status?.phase !== 'finished') continue;
      if (status.success) succeeded++;
      else failed++;
    }
    return { protocol, succeeded, failed };
  });

  return (
    <div className="main-content">
      {confirmation}
      <div className="page-container inventory-page">
        {rowMenu && createPortal(<div className="inventory-row-menu" ref={menuRef}
          style={{ left: Math.max(8, rowMenu.trigger.getBoundingClientRect().right - 180),
            top: Math.min(rowMenu.trigger.getBoundingClientRect().bottom + 4, window.innerHeight - 155) }}
          onKeyDown={event => { if (event.key === 'Escape') closeRowMenu(); }}>
          <button type="button" onClick={() => { closeRowMenu(); setProfileHost(rowMenu.host); }}>{t('inventory.profileTitle')}</button>
          <button type="button" onClick={() => { closeRowMenu(); onEditHost(rowMenu.host.id); }}>{t('inventory.edit')}</button>
          <button type="button" onClick={() => { closeRowMenu(); void copyHost(hostSSHCommand(rowMenu.host)); }}>{t('inventory.copySSH')}</button>
          <hr />
          <button type="button" className="inventory-danger" onClick={() => { closeRowMenu(); setHostToDelete(rowMenu.host); }}>{t('inventory.delete')}</button>
        </div>, document.body)}
        <div className="page-header">
          <div>
            <h1 className="page-title">{t('inventory.title')}</h1>
            <p className="page-subtitle">{t('inventory.subtitle')}</p>
          </div>
          <div className="inventory-toolbar">
            <button className="btn btn-secondary" onClick={loadData} disabled={loading}>
              <Icon name="refresh" /> {t('inventory.refresh')}
            </button>
            {activeTab !== 'credentials' && <button className="btn btn-secondary" onClick={() => probeInventory(PROTOCOLS)} disabled={hosts.length === 0 || probingProtocols.size > 0}>
              <Icon name="bolt" /> {t('inventory.pingAll')}
            </button>}
            {activeTab === 'hosts' && (
              <button type="button" className="btn btn-secondary" onClick={() => setOperation('inspection')}>
                <Icon name="activity" /> {t('operations.readonlyInspect')}
              </button>
            )}
            {activeTab === 'credentials' ? (
              <button type="button" className="btn btn-primary" onClick={() => setCredentialEditor({})}>
                <span>+</span> {t('credentials.new')}
              </button>
            ) : activeTab === 'hosts' ? (
              <button className="btn btn-primary" onClick={() => onEditHost()}>
                <span>+</span> {t('inventory.addHost')}
              </button>
            ) : (
              <button className="btn btn-primary" onClick={handleOpenCreateGroup}>
                <span>+</span> {t('inventory.addGroup')}
              </button>
            )}
            {activeTab === 'hosts' && (
              <div className="project-more-actions" ref={moreActionsRef}>
                <button
                  ref={moreActionsBtnRef}
                  type="button"
                  className="btn btn-secondary project-more-trigger"
                  aria-haspopup="menu"
                  aria-expanded={moreActionsOpen}
                  onClick={() => setMoreActionsOpen(open => !open)}
                >
                  <Icon name="more" />
                  <span>{t('projects.moreActions')}</span>
                  <Icon name="chevronDown" />
                </button>
                {moreActionsOpen && (
                  <div className="project-more-menu" role="menu" aria-label={t('projects.moreActions')}>
                    <button
                      type="button"
                      role="menuitem"
                      className="project-more-item"
                      onClick={() => {
                        moreActionsBtnRef.current?.focus();
                        setMoreActionsOpen(false);
                        setImportDialogOpen(true);
                      }}
                    >
                      <Icon name="upload" />
                      <span>{t('inventoryImport.entry')}</span>
                    </button>
                    <button
                      type="button"
                      role="menuitem"
                      className="project-more-item"
                      onClick={() => {
                        moreActionsBtnRef.current?.focus();
                        setMoreActionsOpen(false);
                        setOperation('discovery');
                      }}
                    >
                      <Icon name="search" />
                      <span>{t('operations.discover')}</span>
                    </button>
                  </div>
                )}
              </div>
            )}
          </div>
        </div>

        {/* 顶部指标概览卡片群 (与项目看板保持高度统一的现代纯白卡片群) */}
        <div className="inventory-overview">
          {/* 指标卡 1: 主机总数 */}
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '9px 14px',
              border: '1px solid #eef2f6',
              boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ fontSize: '13px', color: '#64748b', fontWeight: 500 }}>{t('inventory.metricTotal')}</div>
                <div style={{ fontSize: '28px', fontWeight: 700, color: '#0f172a', lineHeight: 1.15 }}>
                  {hosts.length}
                </div>
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: '4px', fontSize: '11px', color: '#475569', background: '#f1f5f9', padding: '2px 6px', borderRadius: '4px', fontWeight: 600 }}>
                  <span>{t('inventory.metricTotalDesc')}</span>
                </div>
              </div>
              <div
                style={{
                  width: '36px',
                  height: '36px',
                  borderRadius: '50%',
                  background: '#eff6ff',
                  color: '#2563eb',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '16px',
                }}
              >
                🖥️
              </div>
            </div>
          </div>

          {/* 指标卡 2: 主机分组 */}
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '9px 14px',
              border: '1px solid #eef2f6',
              boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ fontSize: '13px', color: '#64748b', fontWeight: 500 }}>{t('inventory.metricGroups')}</div>
                <div style={{ fontSize: '28px', fontWeight: 700, color: '#0f172a', lineHeight: 1.15 }}>
                  {groups.length}
                </div>
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: '4px', fontSize: '11px', color: '#7e22ce', background: '#f3e8ff', padding: '2px 6px', borderRadius: '4px', fontWeight: 600 }}>
                  <span>{t('inventory.metricGroupsDesc')}</span>
                </div>
              </div>
              <div
                style={{
                  width: '36px',
                  height: '36px',
                  borderRadius: '50%',
                  background: '#faf5ff',
                  color: '#9333ea',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '16px',
                }}
              >
                📁
              </div>
            </div>
          </div>

          {probeMetrics.map(metric => <ProbeSummary key={metric.protocol} {...metric} total={hosts.length}
            running={probingProtocols.has(metric.protocol)} onProbe={() => probeInventory([metric.protocol])} />)}
        </div>

        {/* 现代卡片容器：分段控制器与工具条 */}
        <div className="card" style={{ padding: '0', overflow: 'hidden', border: '1px solid #eef2f6', borderRadius: '14px' }}>
          {/* 顶部分段切换与快速操作 */}
          <div className="inventory-table-toolbar"
            style={{
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              padding: '14px 20px',
              borderBottom: '1px solid #f1f5f9',
              background: '#ffffff',
            }}
          >
            {/* 现代分段选择器 (Segmented Pills) */}
            <div
              style={{
                display: 'inline-flex',
                padding: '3px',
                background: '#f1f5f9',
                borderRadius: '10px',
                gap: '2px',
              }}
            >
              <button
                onClick={() => setActiveTab('hosts')}
                style={{
                  padding: '7px 16px',
                  borderRadius: '8px',
                  border: 'none',
                  background: activeTab === 'hosts' ? '#ffffff' : 'transparent',
                  color: activeTab === 'hosts' ? '#2563eb' : '#64748b',
                  fontWeight: activeTab === 'hosts' ? 600 : 500,
                  fontSize: '13px',
                  cursor: 'pointer',
                  boxShadow: activeTab === 'hosts' ? '0 1px 3px rgba(0,0,0,0.06)' : 'none',
                  transition: 'all 0.15s ease',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px',
                }}
              >
                <span>🖥️</span> {t('inventory.tabHosts')}
                <span
                  style={{
                    padding: '1px 6px',
                    borderRadius: '10px',
                    background: activeTab === 'hosts' ? '#eff6ff' : '#e2e8f0',
                    color: activeTab === 'hosts' ? '#2563eb' : '#64748b',
                    fontSize: '11px',
                    fontWeight: 600,
                  }}
                >
                  {hosts.length}
                </span>
              </button>

              <button
                onClick={() => setActiveTab('groups')}
                style={{
                  padding: '7px 16px',
                  borderRadius: '8px',
                  border: 'none',
                  background: activeTab === 'groups' ? '#ffffff' : 'transparent',
                  color: activeTab === 'groups' ? '#2563eb' : '#64748b',
                  fontWeight: activeTab === 'groups' ? 600 : 500,
                  fontSize: '13px',
                  cursor: 'pointer',
                  boxShadow: activeTab === 'groups' ? '0 1px 3px rgba(0,0,0,0.06)' : 'none',
                  transition: 'all 0.15s ease',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px',
                }}
              >
                <span>📁</span> {t('inventory.tabGroups')}
                <span
                  style={{
                    padding: '1px 6px',
                    borderRadius: '10px',
                    background: activeTab === 'groups' ? '#eff6ff' : '#e2e8f0',
                    color: activeTab === 'groups' ? '#2563eb' : '#64748b',
                    fontSize: '11px',
                    fontWeight: 600,
                  }}
                >
                  {groups.length}
                </span>
              </button>
              <button
                onClick={() => setActiveTab('credentials')}
                title={t('credentials.savedCount', { count: credentials.length })}
                style={{
                  padding: '7px 16px',
                  borderRadius: '8px',
                  border: 'none',
                  background: activeTab === 'credentials' ? '#ffffff' : 'transparent',
                  color: activeTab === 'credentials' ? '#2563eb' : '#64748b',
                  fontWeight: activeTab === 'credentials' ? 600 : 500,
                  fontSize: '13px',
                  cursor: 'pointer',
                  boxShadow: activeTab === 'credentials' ? '0 1px 3px rgba(0,0,0,0.06)' : 'none',
                  transition: 'all 0.15s ease',
                  display: 'flex',
                  alignItems: 'center',
                  gap: '6px',
                }}
              >
                {t('credentials.title')}
                <span
                  style={{
                    padding: '1px 6px',
                    borderRadius: '10px',
                    background: activeTab === 'credentials' ? '#eff6ff' : '#e2e8f0',
                    color: activeTab === 'credentials' ? '#2563eb' : '#64748b',
                    fontSize: '11px',
                    fontWeight: 600,
                  }}
                >
                  {credentials.length}
                </span>
              </button>
            </div>

            {/* 搜索框 */}
            {activeTab === 'hosts' && (
              <div className="inventory-host-filters">
                <select className="form-input" aria-label={t('inventory.filterByGroup')}
                  value={groupFilter} onChange={event => setGroupFilter(event.target.value)}>
                  <option value="">{t('inventory.allGroups')}</option>
                  <option value="ungrouped">{t('inventory.ungrouped')}</option>
                  {groups.map(group => <option key={group.id} value={group.id}>{group.name}</option>)}
                </select>
                <div style={{ position: 'relative', flex: '1 1 185px' }}>
                  <svg
                    width="15"
                    height="15"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="#94a3b8"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    style={{ position: 'absolute', left: '11px', top: '10px', pointerEvents: 'none' }}
                  >
                    <circle cx="11" cy="11" r="8"></circle>
                    <line x1="21" y1="21" x2="16.65" y2="16.65"></line>
                  </svg>
                  <input
                    type="text"
                    className="form-input"
                    placeholder={t('inventory.searchHostsPlaceholder')}
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    style={{ paddingLeft: '32px', height: '34px', fontSize: '13px', borderRadius: '8px' }}
                  />
                </div>
                <HostColumns hidden={hiddenColumns} onChange={setHiddenColumns} />
              </div>
            )}
          </div>

          {activeTab === 'hosts' && commandTargets.length > 0 && <div className="inventory-batch">
            <strong>{t('inventory.selectedHosts', { count: commandTargets.length })}</strong>
            <button type="button" className="btn btn-secondary btn-sm"
              onClick={() => setOperation('inspection')}>{t('operations.readonlyInspect')}</button>
            {onSecurityAudit && (
              <button type="button" className="btn btn-secondary btn-sm" disabled={commandTargets.length > 32}
                onClick={() => onSecurityAudit(commandTargets.map(host => host.id))}>
                {t('security.quickAuditBtn')}
              </button>
            )}
            <button type="button" className="btn btn-secondary btn-sm" disabled={commandTargets.length > 32}
              onClick={() => setOperation('adhoc')}>{t('operations.adhoc')}</button>
            <button type="button" className="btn btn-secondary btn-sm" disabled={!credentials.length}
              title={!credentials.length ? t('credentials.batchNeedsCredential') : undefined}
              onClick={() => setCredentialTargets(commandTargets)}>{t('credentials.batch')}</button>
            <button type="button" className="btn btn-secondary btn-sm"
              onClick={() => void Promise.all(commandTargets.map(handlePingHost))}>{t('inventory.probeSelected')}</button>
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setSelectedHosts([])}>{t('inventory.clearSelection')}</button>
          </div>}

          {/* 表格内容区域 */}
          <div style={{ padding: '0' }}>
            {loading ? (
              <div className="loading" style={{ padding: '40px 0' }}>
                <div className="spinner"></div>
              </div>
            ) : activeTab === 'credentials' ? (
              <SSHCredentials credentials={credentials} hosts={hosts} onEdit={credential => setCredentialEditor({ credential })}
                onReload={() => void loadData()} />
            ) : activeTab === 'hosts' ? (
              filteredHosts.length === 0 ? (
                <div className="empty-state" style={{ padding: '60px 20px' }}>
                  <div className="empty-icon">🖥️</div>
                  <div className="empty-title">{t('inventory.noHosts')}</div>
                  <div className="empty-description">{t('inventory.noHostsDesc')}</div>
                </div>
              ) : (
                <div className="table-container inventory-hosts-table" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
                  <table className="table" style={{ minWidth: 40 + 140 + visibleColumns.reduce((width, column) =>
                    width + ({ name: 140, ip: 180, user: 140, groups: 130, status: 150, notes: 140, profileOS: 130 }[column.id]), 0) }}>
                    <colgroup><col className="inventory-col-check" />
                      {visibleColumns.map(column => <col className={`inventory-col-${column.id}`} key={column.id} />)}
                      <col className="inventory-col-actions" /></colgroup>
                    <thead>
                      <tr>
                        <th scope="col" className="inventory-select-host">
                          <input type="checkbox" aria-label={t('credentials.selectVisible')}
                            checked={filteredHosts.every(host => selectedHostIds.has(host.id))}
                            onChange={event => {
                              const ids = new Set(filteredHosts.map(host => host.id));
                              setSelectedHosts(previous => event.target.checked
                                ? [...new Set([...previous, ...ids])]
                                : previous.filter(id => !ids.has(id)));
                            }} />
                        </th>
                        {visibleColumns.map(column => <th scope="col" key={column.id}>{t(column.label)}</th>)}
                        <th className="inventory-row-actions" scope="col">{t('inventory.actions')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {filteredHosts.map((host) => {
                        const status = statusMap[host.id];
                        const groupIds = [...new Set(hostGroupIds(host))];
                        const address = hostAddress(host);
                        const groupNames = groupIds.map(id => groupsById.get(id)?.name ?? `#${id}`);
                        const probing = PROTOCOLS.some(protocol => status?.[protocol] && status[protocol]?.phase !== 'finished');

                        return (
                          <tr key={host.id} data-selected={selectedHostIds.has(host.id)}>
                            <td className="inventory-select-host">
                              <input type="checkbox" checked={selectedHostIds.has(host.id)}
                                aria-label={t('operations.selectHost', { name: host.name || host.ip, id: host.id })}
                                onChange={event => setSelectedHosts(previous => event.target.checked
                                  ? [...previous, host.id] : previous.filter(id => id !== host.id))} />
                            </td>
                            {!hiddenColumns.includes('name') && <td className="inventory-host-name">
                              <span className="inventory-truncate" title={host.name || host.ip}>{host.name || '—'}</span>
                            </td>}
                            <td><div className="inventory-address">
                              <code className="inventory-truncate" title={address}>{address}</code>
                              <IconButton icon="copy" label={t('inventory.copyAddress')} onClick={() => void copyHost(address)} />
                            </div></td>
                            {!hiddenColumns.includes('user') && <td><div className="inventory-user">
                              <span className="inventory-truncate" title={host.ssh_user || host.user}>{host.ssh_user || host.user || '—'}</span>
                              {!!host.credential_id && <span className="inventory-credential" role="img"
                                aria-label={t('credentials.useSaved')} title={t('credentials.useSaved')}><Icon name="lock" /></span>}
                            </div></td>}
                            {!hiddenColumns.includes('groups') && <td>
                              <div className="inventory-group-pills" title={groupNames.join(', ')}>
                                {groupIds.slice(0, 2).map((id, index) => <button key={id} type="button"
                                  className="badge badge-info inventory-group-link inventory-truncate" disabled={!groupsById.has(id)}
                                  onClick={() => revealGroup(id)}>{groupNames[index]}</button>)}
                                {groupIds.length > 2 && <span className="badge badge-secondary">+{groupIds.length - 2}</span>}
                                {!groupIds.length && <span className="inventory-ungrouped">{t('inventory.ungrouped')}</span>}
                              </div>
                            </td>}
                            {!hiddenColumns.includes('status') && <td><div className="inventory-probe-pills">
                              {PROTOCOLS.map(protocol => <CompactProbe key={protocol} protocol={protocol} status={status?.[protocol]}
                                onProbe={() => void probeHost(host.id, protocol)} />)}
                            </div></td>}
                            {!hiddenColumns.includes('notes') && <td><span className="inventory-truncate" title={host.notes}>{host.notes || '—'}</span></td>}
                            {!hiddenColumns.includes('profileOS') && <td><span className="inventory-truncate" title={host.profile_os}>{host.profile_os || '—'}</span></td>}
                            <td className="inventory-row-actions"><div>
                              <IconButton icon="terminal" label={t('inventory.terminal')} className="inventory-terminal-link"
                                onClick={() => onOpenTerminal(host)} />
                              <IconButton icon="bolt" label={t('inventory.connectivity')} disabled={probing} onClick={() => void handlePingHost(host)} />
                              <IconButton icon="more" label={t('inventory.actions')} aria-expanded={rowMenu?.host.id === host.id}
                                onClick={event => setRowMenu(rowMenu?.host.id === host.id ? undefined : { host, trigger: event.currentTarget })} />
                            </div></td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )
            ) : groups.length === 0 ? (
              <div className="empty-state" style={{ padding: '60px 20px' }}>
                <div className="empty-icon">📁</div>
                <div className="empty-title">{t('inventory.noGroups')}</div>
                <div className="empty-description">{t('inventory.noGroupsDesc')}</div>
              </div>
            ) : (
              <div className="table-container" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th style={{ paddingLeft: '24px' }}>{t('inventory.groupName')}</th>
                      <th>{t('inventory.vars')}</th>
                      <th style={{ textAlign: 'right', paddingRight: '24px' }}>{t('inventory.actions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {groups.map(group => {
                      const members = hostsByGroup.get(group.id) ?? [];
                      const expanded = expandedGroups.has(group.id);
                      const detailsId = `inventory-group-members-${group.id}`;
                      return <Fragment key={group.id}>
                        <tr>
                          <td style={{ paddingLeft: '24px' }}>
                            <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                              <div
                                style={{
                                  width: '32px',
                                  height: '32px',
                                  borderRadius: '8px',
                                  background: '#faf5ff',
                                  color: '#9333ea',
                                  display: 'flex',
                                  alignItems: 'center',
                                  justifyContent: 'center',
                                  fontSize: '15px',
                                }}
                              >
                                📁
                              </div>
                              <div>
                                <div className="inventory-group-name">
                                  <span style={{ fontWeight: 600, color: '#1e293b', fontSize: '14px' }}>{group.name}</span>
                                  <span className="badge badge-secondary" title={t('inventory.groupHostCount', { count: members.length })}>
                                    {members.length}
                                  </span>
                                  <button type="button" className="btn btn-secondary inventory-group-toggle"
                                    ref={groupToReveal === group.id ? groupJumpTarget : undefined}
                                    aria-expanded={expanded} aria-controls={detailsId}
                                    aria-label={t(expanded ? 'inventory.collapseGroup' : 'inventory.expandGroup', { name: group.name })}
                                    onClick={() => setExpandedGroups(previous => {
                                      const next = new Set(previous);
                                      if (next.has(group.id)) next.delete(group.id);
                                      else next.add(group.id);
                                      return next;
                                    })}>
                                    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor"
                                      strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                                      <path d="m9 18 6-6-6-6" />
                                    </svg>
                                  </button>
                                </div>
                                <div style={{ fontSize: '11px', color: '#94a3b8' }}>ID: #{group.id}</div>
                              </div>
                            </div>
                          </td>
                          <td style={{ fontFamily: 'monospace', fontSize: '12px', color: '#475569' }}>
                            {group.vars ? (
                              <code style={{ background: '#f8fafc', padding: '2px 6px', borderRadius: '4px', border: '1px solid #e2e8f0' }}>
                                {group.vars}
                              </code>
                            ) : (
                              <span style={{ color: '#cbd5e1' }}>-</span>
                            )}
                          </td>
                          <td style={{ textAlign: 'right', paddingRight: '24px' }}>
                            <div style={{ display: 'inline-flex', gap: '6px' }}>
                              <button type="button" className="btn btn-secondary btn-sm" disabled={members.length === 0}
                                aria-label={t('inventory.pingGroup', { name: group.name })}
                                title={members.length === 0 ? t('inventory.noGroupHosts') : undefined}
                                onClick={() => handlePingGroup(group, members)}>
                                ⚡ {t('inventory.ping')}
                              </button>
                              <button
                                className="btn btn-secondary btn-sm"
                                onClick={() => handleOpenEditGroup(group)}
                                style={{ borderRadius: '6px', padding: '4px 10px', fontSize: '12px' }}
                              >
                                ✏ {t('inventory.edit')}
                              </button>
                              <button
                                className="btn btn-secondary btn-sm"
                                style={{ borderRadius: '6px', padding: '4px 10px', fontSize: '12px', color: '#ef4444' }}
                                onClick={() => handleDeleteGroup(group)}
                              >
                                🗑 {t('inventory.delete')}
                              </button>
                            </div>
                          </td>
                        </tr>
                        <tr id={detailsId} hidden={!expanded} className="inventory-members-row">
                          <td colSpan={3}>
                            {expanded && <GroupHostsTable name={group.name} hosts={members} statuses={statusMap}
                              onProbe={handlePingHost} removingHosts={removingHosts} onOpenTerminal={onOpenTerminal}
                              onRemove={host => handleRemoveFromGroup(host, group)} />}
                          </td>
                        </tr>
                      </Fragment>;
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>

        {groupProbe && (
          <dialog ref={probeDialog} className="modal inventory-dialog inventory-probe-dialog" aria-labelledby="inventory-probe-title"
            onClose={() => setGroupProbe(null)}>
            <div className="modal-header">
              <h2 className="modal-title" id="inventory-probe-title">{t('inventory.pingGroup', { name: groupProbe.name })}</h2>
              <button type="button" className="modal-close" aria-label={t('inventory.closeProbe')}
                onClick={() => probeDialog.current?.close()}>✕</button>
            </div>
            <ProbeProgress done={completedGroupProbes} total={probeHosts.length} />
            <GroupHostsTable name={groupProbe.name} hosts={probeHosts} statuses={statusMap} onProbe={handlePingHost} />
          </dialog>
        )}

        {hostToDelete && (
          <dialog ref={deleteDialog} className="modal inventory-dialog" aria-labelledby="inventory-delete-host-title"
            onClose={() => setHostToDelete(null)} onCancel={event => { if (deletingHost) event.preventDefault(); }}>
            <div className="modal-header">
              <h2 className="modal-title" id="inventory-delete-host-title">{t('inventory.deleteHostTitle')}</h2>
            </div>
            <p>{t('inventory.confirmDeleteHost', { host: hostToDelete.name ? `${hostToDelete.name} (${hostToDelete.ip})` : hostToDelete.ip })}</p>
            <div className="form-actions">
              <button type="button" className="btn btn-secondary" disabled={deletingHost}
                onClick={() => deleteDialog.current?.close()}>{t('common.cancel')}</button>
              <button type="button" className="btn btn-danger" disabled={deletingHost}
                onClick={handleDeleteHost}>{t('inventory.delete')}</button>
            </div>
          </dialog>
        )}

        {/* 分组编辑/新建弹窗 */}
        {showGroupModal && (
          <GroupEditor
            key={editingGroup?.id ?? 'new'}
            group={editingGroup}
            onClose={() => setShowGroupModal(false)}
            onSaved={() => { void loadData(); }}
          />
        )}
      </div>
      {operation === 'discovery' && <AssetDiscovery onClose={() => setOperation(undefined)}
        onImported={(added, skipped) => {
          setOperation(undefined);
          showToast(t('operations.imported', { added, skipped }), 'success');
          void loadData();
        }} />}
      {importDialogOpen && <InventoryImportDialog
        onClose={() => setImportDialogOpen(false)}
        onImported={result => {
          setImportDialogOpen(false);
          showToast(t('inventoryImport.doneToast', {
            added: result.added_hosts,
            skipped: result.skipped_duplicates,
            groups: result.created_groups,
          }), 'success');
          void loadData();
        }} />}
      {operation === 'adhoc' && <AdHocOperation hosts={commandTargets} onClose={() => setOperation(undefined)}
        onStart={id => { setOperation(undefined); setSelectedHosts([]); setAdHocRun({ id, mode: 'adhoc' }); }} />}
      {operation === 'inspection' && <ReadOnlyInspection hosts={commandTargets} totalHosts={hosts.length}
        visibleHosts={filteredHosts}
        onAddHost={() => { setOperation(undefined); onEditHost(); }}
        onDiscover={() => setOperation('discovery')}
        onSelectHosts={ids => setSelectedHosts(ids)}
        onClose={() => setOperation(undefined)}
        onStart={id => { setOperation(undefined); setSelectedHosts([]); setAdHocRun({ id, mode: 'inspection' }); }} />}
      {credentialEditor && <CredentialEditor credential={credentialEditor.credential} source={credentialEditor.source}
        linkedHosts={hosts.filter(host => host.credential_id === credentialEditor.credential?.id && !!host.credential_id)}
        onClose={() => setCredentialEditor(undefined)} onSaved={() => {
          setCredentialEditor(undefined);
          showToast(t('credentials.saved'), 'success');
          void loadData();
        }} />}
      {credentialTargets && <CredentialBinding hosts={credentialTargets} credentials={credentials}
        onClose={() => setCredentialTargets(undefined)} onSaved={() => {
          setCredentialTargets(undefined);
          setSelectedHosts([]);
          showToast(t('credentials.bound'), 'success');
          void loadData();
        }} />}
      {profileHost && <HostProfileDialog key={profileHost.id} host={profileHost} onClose={() => setProfileHost(undefined)}
        onCollected={os => setHosts(previous => previous.map(host => host.id === profileHost.id
          ? { ...host, profile_os: os } : host))} />}
      {adHocRun !== undefined && <ExecutionConsoleModal isOpen executionId={adHocRun.id}
        projectName={t(adHocRun.mode === 'inspection' ? 'operations.readonlyInspect' : 'operations.adhoc')}
        defaultTab={adHocRun.mode === 'inspection' ? 'hosts' : 'console'}
        defaultExpandHostTasks={adHocRun.mode === 'inspection'}
        onOpenTerminal={assetId => {
          const target = hosts.find(host => host.id === assetId);
          if (target) {
            setAdHocRun(undefined);
            onOpenTerminal(target);
          }
        }}
        onClose={() => setAdHocRun(undefined)} />}
    </div>
  );
}
