import { useCallback, useEffect, useMemo, useState } from 'react';
import { EventsOn } from '../../wailsjs/runtime/runtime.js';
import { ConfirmDialog } from '../components/common/ConfirmDialog';
import { useToast } from '../components/common/Toast';
import { AuditPolicyModal } from '../components/SecurityAudit/AuditPolicyModal';
import { AuditScriptModal } from '../components/SecurityAudit/AuditScriptModal';
import { useI18n } from '../i18n';
import {
  api,
  type AssetHostKeyStatus,
  type Group,
  type Host,
  type Project,
  type SecurityAuditProgress,
  type SecurityAuditReport,
  type SecurityAuditReportSummary,
  type SecurityAuditScope,
  type SecurityAuditTargetRef,
  type SecurityHostReport,
} from '../services/api';
import {
  filterFindings,
  MAX_SECURITY_AUDIT_HOSTS,
  normalizePositiveIds,
  type SecurityFindingFilter,
  validateSecurityAuditTarget,
} from '../services/security-audit-utils';
import type { TerminalHost } from './TerminalWorkspace';
import '../App.css';
import './SecurityAudit.css';

export interface SecurityDestination {
  hostIds?: number[];
  reportId?: number;
  nonce: number;
}

interface SecurityAuditProps {
  destination?: SecurityDestination;
  onOpenProject: (projectId: number) => void;
  onOpenSchedule: (target: SecurityAuditTargetRef) => void;
  onOpenTerminal: (host: TerminalHost) => void;
}

export function SecurityAudit({
  destination,
  onOpenProject,
  onOpenSchedule,
  onOpenTerminal,
}: SecurityAuditProps) {
  const { t } = useI18n();
  const toast = useToast();

  const [activeTab, setActiveTab] = useState<'report' | 'history'>('report');
  const [hosts, setHosts] = useState<Host[]>([]);
  const [groups, setGroups] = useState<Group[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [reports, setReports] = useState<SecurityAuditReportSummary[]>([]);
  const [currentReport, setCurrentReport] = useState<SecurityAuditReport | null>(null);
  const [selectedHostId, setSelectedHostId] = useState<number | null>(null);
  const [findingFilter, setFindingFilter] = useState<SecurityFindingFilter>('all');

  const [scope, setScope] = useState<SecurityAuditScope>('all');
  const [selectedGroupIds, setSelectedGroupIds] = useState<number[]>([]);
  const [selectedHostIds, setSelectedHostIds] = useState<number[]>([]);
  const [auditMode, setAuditMode] = useState<'builtin' | 'playbook'>('builtin');
  const [selectedPlaybookId, setSelectedPlaybookId] = useState<number>(0);

  const [loading, setLoading] = useState(true);
  const [scanning, setScanning] = useState(false);
  const [progress, setProgress] = useState<SecurityAuditProgress | null>(null);
  const [creatingTemplate, setCreatingTemplate] = useState<string>('');
  const [creatingAuditPlaybook, setCreatingAuditPlaybook] = useState(false);
  const [policyModalOpen, setPolicyModalOpen] = useState(false);
  const [scriptModalOpen, setScriptModalOpen] = useState(false);
  const [expandedEvidence, setExpandedEvidence] = useState<Record<string, boolean>>({});

  // 主机密钥首次信任弹窗状态
  const [pendingHostKeys, setPendingHostKeys] = useState<AssetHostKeyStatus[] | null>(null);
  const [pendingTargetHostIds, setPendingTargetHostIds] = useState<number[]>([]);
  const [trustSelected, setTrustSelected] = useState<number[]>([]);
  const [trustBusy, setTrustBusy] = useState(false);

  // 删除历史报告弹窗状态（使用应用内 ConfirmDialog）
  const [reportToDelete, setReportToDelete] = useState<SecurityAuditReportSummary | null>(null);
  const [deletingReport, setDeletingReport] = useState(false);
  const [deleteReportError, setDeleteReportError] = useState('');

  const loadBaseData = useCallback(async () => {
    try {
      const [hostList, groupList, projectList, historyList] = await Promise.all([
        api.inventory.listHosts(),
        api.inventory.listGroups(),
        api.projects.list(),
        api.security.listReports(50),
      ]);
      setHosts(hostList);
      setGroups(groupList);
      setProjects(projectList);
      if (projectList.length > 0) {
        setSelectedPlaybookId((prev) => (prev > 0 ? prev : projectList[0].id));
      }
      setReports(historyList);
      if (historyList.length > 0 && !currentReport && !destination?.reportId) {
        const latest = await api.security.getReport(historyList[0].id);
        setCurrentReport(latest);
        if (latest.hosts?.length) {
          setSelectedHostId(latest.hosts[0].host_id);
        }
      }
    } catch (err) {
      toast.error(String(err));
    } finally {
      setLoading(false);
    }
  }, [toast]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    void loadBaseData();
  }, [loadBaseData]);

  useEffect(() => {
    const cancelProgress = EventsOn('security:progress', (raw: unknown) => {
      const p = raw as SecurityAuditProgress | undefined;
      if (p && typeof p.total_hosts === 'number') {
        setProgress(p);
      }
    });
    const cancelUpdated = EventsOn('security:updated', () => {
      void api.security.listReports(50).then(setReports).catch(() => {});
    });
    return () => {
      if (typeof cancelProgress === 'function') cancelProgress();
      if (typeof cancelUpdated === 'function') cancelUpdated();
    };
  }, []);

  // 处理来自资产管理页或定时任务页的直达参数
  useEffect(() => {
    if (!destination) return;
    if (destination.hostIds && destination.hostIds.length > 0) {
      setScope('hosts');
      setSelectedHostIds(normalizePositiveIds(destination.hostIds).slice(0, MAX_SECURITY_AUDIT_HOSTS));
      setActiveTab('report');
    }
    if (destination.reportId && destination.reportId > 0) {
      setActiveTab('report');
      void api.security
        .getReport(destination.reportId)
        .then((rep) => {
          setCurrentReport(rep);
          setSelectedHostId(rep.hosts?.[0]?.host_id ?? null);
        })
        .catch((err) => toast.error(String(err)));
    }
  }, [destination?.nonce]); // eslint-disable-line react-hooks/exhaustive-deps

  const effectivePlaybookId = auditMode === 'playbook' && selectedPlaybookId > 0 ? selectedPlaybookId : undefined;

  const currentTargetRef = useMemo<SecurityAuditTargetRef>(() => {
    if (scope === 'groups') {
      return {
        scope: 'groups',
        group_ids: selectedGroupIds,
        ...(effectivePlaybookId ? { playbook_id: effectivePlaybookId } : {}),
      };
    }
    if (scope === 'hosts') {
      return {
        scope: 'hosts',
        host_ids: selectedHostIds,
        ...(effectivePlaybookId ? { playbook_id: effectivePlaybookId } : {}),
      };
    }
    return { scope: 'all', ...(effectivePlaybookId ? { playbook_id: effectivePlaybookId } : {}) };
  }, [scope, selectedGroupIds, selectedHostIds, effectivePlaybookId]);

  const resolvedTargetHostIds = useMemo(() => {
    if (scope === 'all') {
      return hosts.slice(0, MAX_SECURITY_AUDIT_HOSTS).map((h) => h.id);
    }
    if (scope === 'groups') {
      const gset = new Set(selectedGroupIds);
      return hosts
        .filter((h) => (h.groups ?? []).some((gid) => gset.has(gid)))
        .slice(0, MAX_SECURITY_AUDIT_HOSTS)
        .map((h) => h.id);
    }
    return selectedHostIds.slice(0, MAX_SECURITY_AUDIT_HOSTS);
  }, [scope, hosts, selectedGroupIds, selectedHostIds]);

  const executeAuditNow = async () => {
    setScanning(true);
    setProgress(null);
    try {
      const rep = await api.security.runByTarget(
        scope,
        selectedGroupIds,
        selectedHostIds,
        auditMode === 'playbook' ? selectedPlaybookId : 0,
      );
      setCurrentReport(rep);
      setSelectedHostId(rep.hosts?.[0]?.host_id ?? null);
      setActiveTab('report');
      const list = await api.security.listReports(50);
      setReports(list);
      toast.success(t('security.scanCompletedToast', { score: rep.average_score }));
    } catch (err) {
      toast.error(String(err));
    } finally {
      setScanning(false);
    }
  };

  const handleStartAudit = async () => {
    if (scanning) return;
    if (auditMode === 'playbook' && selectedPlaybookId <= 0) {
      toast.error(t('security.errorSelectPlaybook'));
      return;
    }
    const validationErr = validateSecurityAuditTarget(currentTargetRef);
    if (validationErr) {
      toast.error(t(validationErr, { max: MAX_SECURITY_AUDIT_HOSTS }));
      return;
    }
    if (resolvedTargetHostIds.length === 0) {
      toast.error(t('security.errorNoMatchingHosts'));
      return;
    }

    setScanning(true);
    try {
      const checks = await api.security.checkHostKeys(resolvedTargetHostIds);
      const unknown = checks.filter((item) => item.status === 'unknown' && item.fingerprint);
      if (unknown.length > 0) {
        setPendingHostKeys(checks);
        setPendingTargetHostIds(resolvedTargetHostIds);
        setTrustSelected(unknown.map((item) => item.host_id));
        setScanning(false);
        return;
      }
      await executeAuditNow();
    } catch (err) {
      setScanning(false);
      toast.error(String(err));
    }
  };

  const handleCreateAuditPlaybook = async () => {
    if (creatingAuditPlaybook) return;
    if (scope !== 'all') {
      const validationErr = validateSecurityAuditTarget(currentTargetRef);
      if (validationErr) {
        toast.error(t(validationErr, { max: MAX_SECURITY_AUDIT_HOSTS }));
        return;
      }
      if (resolvedTargetHostIds.length === 0) {
        toast.error(t('security.errorNoMatchingHosts'));
        return;
      }
    }
    setCreatingAuditPlaybook(true);
    try {
      const targetIds = scope === 'all' ? [] : resolvedTargetHostIds;
      const projectId = await api.security.createAuditPlaybook(targetIds);
      setScriptModalOpen(false);
      toast.success(t('security.auditPlaybookCreatedToast'));
      onOpenProject(projectId);
    } catch (err) {
      toast.error(String(err));
    } finally {
      setCreatingAuditPlaybook(false);
    }
  };

  const handleTrustAndRun = async () => {
    if (!pendingHostKeys || trustBusy) return;
    const toTrust = pendingHostKeys
      .filter((item) => item.status === 'unknown' && item.fingerprint && trustSelected.includes(item.host_id))
      .map((item) => ({ host_id: item.host_id, fingerprint: item.fingerprint! }));
    setTrustBusy(true);
    try {
      if (toTrust.length > 0) {
        await api.security.trustHostKeys(toTrust);
      }
      setPendingHostKeys(null);
      setPendingTargetHostIds([]);
      await executeAuditNow();
    } catch (err) {
      toast.error(String(err));
    } finally {
      setTrustBusy(false);
    }
  };

  const handleSkipTrustAndRun = async () => {
    if (trustBusy) return;
    setPendingHostKeys(null);
    setPendingTargetHostIds([]);
    await executeAuditNow();
  };

  const handleExportHtml = async (reportId: number) => {
    try {
      const savedPath = await api.security.exportHtml(reportId);
      if (savedPath) {
        toast.success(t('security.exportSuccess', { path: savedPath }));
      }
    } catch (err) {
      toast.error(String(err));
    }
  };

  const handleCreateRemediation = async (templateId: string, hostId: number) => {
    const key = `${templateId}:${hostId}`;
    if (creatingTemplate) return;
    setCreatingTemplate(key);
    try {
      const projectId = await api.security.createRemediationPlaybook(templateId, [hostId]);
      toast.success(t('security.remediationCreatedToast'));
      onOpenProject(projectId);
    } catch (err) {
      toast.error(String(err));
    } finally {
      setCreatingTemplate('');
    }
  };

  const handleOpenReportFromHistory = async (summary: SecurityAuditReportSummary) => {
    try {
      const rep = await api.security.getReport(summary.id);
      setCurrentReport(rep);
      setSelectedHostId(rep.hosts?.[0]?.host_id ?? null);
      setActiveTab('report');
    } catch (err) {
      toast.error(String(err));
    }
  };

  const confirmDeleteReport = async () => {
    if (!reportToDelete || deletingReport) return;
    setDeletingReport(true);
    setDeleteReportError('');
    try {
      await api.security.deleteReport(reportToDelete.id);
      if (currentReport?.id === reportToDelete.id) {
        setCurrentReport(null);
        setSelectedHostId(null);
      }
      setReportToDelete(null);
      const list = await api.security.listReports(50);
      setReports(list);
      toast.success(t('security.reportDeletedToast'));
    } catch (err) {
      setDeleteReportError(String(err));
    } finally {
      setDeletingReport(false);
    }
  };

  const selectedHost: SecurityHostReport | null = useMemo(() => {
    if (!currentReport?.hosts?.length) return null;
    return currentReport.hosts.find((h) => h.host_id === selectedHostId) ?? currentReport.hosts[0];
  }, [currentReport, selectedHostId]);

  const visibleFindings = useMemo(() => {
    if (!selectedHost?.findings) return [];
    return filterFindings(selectedHost.findings, findingFilter);
  }, [selectedHost, findingFilter]);

  const scoreRingColor = (score: number) => {
    if (score >= 90) return '#16a34a';
    if (score >= 75) return '#2563eb';
    if (score >= 50) return '#d97706';
    return '#dc2626';
  };

  const renderSeverityBadge = (sev: string) => {
    switch (sev) {
      case 'high':
        return <span className="badge badge-danger">{t('security.sev.high')}</span>;
      case 'medium':
        return <span className="badge badge-warning">{t('security.sev.medium')}</span>;
      case 'low':
        return <span className="badge badge-info">{t('security.sev.low')}</span>;
      case 'pass':
        return <span className="badge badge-success">{t('security.sev.pass')}</span>;
      default:
        return <span className="badge badge-secondary">{t('security.sev.info')}</span>;
    }
  };

  const renderGradeBadge = (grade: string) => {
    switch (grade) {
      case 'excellent':
        return <span className="badge badge-success">{t('security.grade.excellent')}</span>;
      case 'good':
        return <span className="badge badge-info">{t('security.grade.good')}</span>;
      case 'warning':
        return <span className="badge badge-warning">{t('security.grade.warning')}</span>;
      case 'critical':
        return <span className="badge badge-danger">{t('security.grade.critical')}</span>;
      default:
        return <span className="badge badge-secondary">{t('security.grade.unreachable')}</span>;
    }
  };

  const unknownKeys = (pendingHostKeys ?? []).filter((k) => k.status === 'unknown' && k.fingerprint);
  const mismatchKeys = (pendingHostKeys ?? []).filter((k) => k.status === 'mismatch');

  return (
    <div className="main-content">
      <div className="page-container">
        <div className="page-header">
          <div>
            <h1 className="page-title">{t('security.title')}</h1>
            <p className="page-subtitle">{t('security.subtitle')}</p>
          </div>
          <div className="inventory-toolbar">
            <button
              type="button"
              className="btn btn-secondary"
              disabled={scanning}
              onClick={() => setPolicyModalOpen(true)}
            >
              ⚙️ {t('security.policyBtn')}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              disabled={scanning}
              onClick={() => setScriptModalOpen(true)}
            >
              📜 {t('security.viewScriptBtn')}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              disabled={scanning || creatingAuditPlaybook}
              onClick={() => void handleCreateAuditPlaybook()}
            >
              📄 {creatingAuditPlaybook ? t('common.loading') : t('security.saveAsPlaybookBtn')}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              disabled={scanning}
              onClick={() => {
                const errKey = validateSecurityAuditTarget(currentTargetRef);
                if (errKey) {
                  toast.error(t(errKey, { max: MAX_SECURITY_AUDIT_HOSTS }));
                  return;
                }
                if (auditMode === 'playbook' && selectedPlaybookId <= 0) {
                  toast.error(t('security.errorSelectPlaybook'));
                  return;
                }
                onOpenSchedule(currentTargetRef);
              }}
            >
              ⏰ {t('security.scheduleAction')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={scanning || hosts.length === 0}
              onClick={() => void handleStartAudit()}
            >
              {scanning ? t('security.scanningBtn') : `🛡️ ${t('security.startAudit')}`}
            </button>
          </div>
        </div>

        {/* 目标范围与进度控制区 */}
        <div className="card security-control-card">
          <div className="security-control-top">
            <div className="schedule-segmented" role="tablist">
              {(
                [
                  { key: 'all', label: `${t('security.scopeAll')} (${Math.min(hosts.length, MAX_SECURITY_AUDIT_HOSTS)})` },
                  { key: 'groups', label: t('security.scopeGroups') },
                  { key: 'hosts', label: t('security.scopeHosts') },
                ] as const
              ).map((item) => (
                <button
                  key={item.key}
                  type="button"
                  role="tab"
                  aria-selected={scope === item.key}
                  className={`schedule-segmented-btn ${scope === item.key ? 'active' : ''}`}
                  disabled={scanning}
                  onClick={() => setScope(item.key)}
                >
                  {item.label}
                </button>
              ))}
            </div>
            <span className="form-hint" style={{ margin: 0 }}>
              {t('security.readOnlyNotice')}
            </span>
          </div>

          {scope === 'groups' && (
            <div className="security-scope-picker">
              {groups.length === 0 ? (
                <span className="form-hint">{t('security.noGroupsHint')}</span>
              ) : (
                <div className="security-chip-grid">
                  {groups.map((g) => {
                    const checked = selectedGroupIds.includes(g.id);
                    return (
                      <label key={g.id} className={`security-chip ${checked ? 'selected' : ''}`}>
                        <input
                          type="checkbox"
                          disabled={scanning}
                          checked={checked}
                          onChange={() =>
                            setSelectedGroupIds((prev) =>
                              checked ? prev.filter((id) => id !== g.id) : [...prev, g.id],
                            )
                          }
                        />
                        <span>{g.name}</span>
                      </label>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {scope === 'hosts' && (
            <div className="security-scope-picker">
              {hosts.length === 0 ? (
                <span className="form-hint">{t('security.noHostsHint')}</span>
              ) : (
                <div className="security-chip-grid">
                  {hosts.map((h) => {
                    const checked = selectedHostIds.includes(h.id);
                    return (
                      <label key={h.id} className={`security-chip ${checked ? 'selected' : ''}`}>
                        <input
                          type="checkbox"
                          disabled={scanning}
                          checked={checked}
                          onChange={() =>
                            setSelectedHostIds((prev) =>
                              checked ? prev.filter((id) => id !== h.id) : [...prev, h.id],
                            )
                          }
                        />
                        <span>{h.name ? `${h.name} (${h.ip})` : h.ip}</span>
                      </label>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          <div className="security-mode-row">
            <div className="security-mode-controls">
              <span style={{ fontSize: '12.5px', fontWeight: 600, color: '#334155' }}>
                {t('security.auditModeLabel')}
              </span>
              <div className="schedule-segmented" role="tablist">
                <button
                  type="button"
                  role="tab"
                  aria-selected={auditMode === 'builtin'}
                  className={`schedule-segmented-btn ${auditMode === 'builtin' ? 'active' : ''}`}
                  disabled={scanning}
                  onClick={() => setAuditMode('builtin')}
                >
                  {t('security.auditModeBuiltin')}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={auditMode === 'playbook'}
                  className={`schedule-segmented-btn ${auditMode === 'playbook' ? 'active' : ''}`}
                  disabled={scanning}
                  onClick={() => setAuditMode('playbook')}
                >
                  {t('security.auditModePlaybook')}
                </button>
              </div>
              {auditMode === 'playbook' && (
                <select
                  className="form-input security-playbook-select"
                  disabled={scanning}
                  value={selectedPlaybookId || ''}
                  onChange={(e) => setSelectedPlaybookId(Number(e.target.value) || 0)}
                >
                  {projects.length === 0 ? (
                    <option value="">{t('security.noPlaybooksOption')}</option>
                  ) : (
                    projects.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name} (#{p.id})
                      </option>
                    ))
                  )}
                </select>
              )}
            </div>
            {auditMode === 'playbook' && (
              <span className="form-hint" style={{ margin: 0 }}>
                {t('security.auditModePlaybookHint')}
              </span>
            )}
          </div>

          {scanning && (
            <div className="security-progress-box" role="status">
              <div className="security-progress-head">
                <span>
                  {progress
                    ? t('security.progressDetail', {
                        scanned: progress.scanned_hosts,
                        total: progress.total_hosts,
                        host: progress.current_host,
                      })
                    : t('security.progressStarting')}
                </span>
                <strong>
                  {progress && progress.total_hosts > 0
                    ? `${Math.round((progress.scanned_hosts / progress.total_hosts) * 100)}%`
                    : '0%'}
                </strong>
              </div>
              <div className="security-progress-track">
                <div
                  className="security-progress-fill"
                  style={{
                    width:
                      progress && progress.total_hosts > 0
                        ? `${Math.min(100, Math.round((progress.scanned_hosts / progress.total_hosts) * 100))}%`
                        : '12%',
                  }}
                />
              </div>
            </div>
          )}
        </div>

        {/* 报告与历史记录切换 */}
        <div className="security-tabs-bar">
          <div className="schedule-segmented" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'report'}
              className={`schedule-segmented-btn ${activeTab === 'report' ? 'active' : ''}`}
              onClick={() => setActiveTab('report')}
            >
              <span>{t('security.tabCurrentReport')}</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'history'}
              className={`schedule-segmented-btn ${activeTab === 'history' ? 'active' : ''}`}
              onClick={() => setActiveTab('history')}
            >
              <span>{t('security.tabHistory')}</span>
              <span className="schedule-segmented-count">{reports.length}</span>
            </button>
          </div>
          {activeTab === 'report' && currentReport && (
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => void handleExportHtml(currentReport.id)}
            >
              {t('security.exportHtml')}
            </button>
          )}
        </div>

        {loading ? (
          <div className="card loading" style={{ padding: '56px 0' }}>
            <div className="spinner" />
          </div>
        ) : activeTab === 'history' ? (
          <div className="card" style={{ padding: 0, overflow: 'hidden' }}>
            {reports.length === 0 ? (
              <div className="empty-state" style={{ padding: '56px 20px' }}>
                <div className="empty-icon">🛡️</div>
                <div className="empty-title">{t('security.emptyHistory')}</div>
                <div className="empty-description">{t('security.emptyHistoryDesc')}</div>
              </div>
            ) : (
              <div className="table-container" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th style={{ paddingLeft: '20px' }}>{t('security.colTime')}</th>
                      <th>{t('security.colSource')}</th>
                      <th>{t('security.colTarget')}</th>
                      <th>{t('security.colScore')}</th>
                      <th>{t('security.colRisks')}</th>
                      <th style={{ textAlign: 'right', paddingRight: '20px' }}>{t('schedules.colActions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {reports.map((item) => (
                      <tr key={item.id}>
                        <td style={{ paddingLeft: '20px', fontSize: '12.5px', color: '#334155' }}>
                          <div>{new Date(item.started_at).toLocaleString()}</div>
                          <div style={{ fontSize: '11.5px', color: '#64748b' }}>#{item.id} · {item.duration_ms} ms</div>
                        </td>
                        <td>
                          <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap' }}>
                            {item.trigger_source === 'schedule' ? (
                              <span className="badge badge-info">
                                {t('security.sourceSchedule')}{item.scheduled_task_name ? ` · ${item.scheduled_task_name}` : ''}
                              </span>
                            ) : (
                              <span className="badge badge-secondary">{t('security.sourceManual')}</span>
                            )}
                            {item.source_type === 'playbook' ? (
                              <span className="badge badge-warning">
                                {t('security.sourcePlaybookBadge')}
                                {item.playbook_name ? ` · ${item.playbook_name}` : ''}
                              </span>
                            ) : (
                              <span className="badge badge-secondary">{t('security.sourceBuiltinBadge')}</span>
                            )}
                          </div>
                        </td>
                        <td style={{ fontSize: '12.5px', color: '#334155' }}>
                          <div>{item.target_summary}</div>
                          <div style={{ fontSize: '11.5px', color: '#64748b' }}>
                            {t('security.hostCoverage', { scanned: item.scanned_hosts, total: item.total_hosts })}
                          </div>
                        </td>
                        <td>
                          <strong style={{ color: scoreRingColor(item.average_score), fontSize: '15px' }}>
                            {item.average_score}
                          </strong>
                        </td>
                        <td>
                          <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap' }}>
                            {item.high_count > 0 && <span className="badge badge-danger">{t('security.sev.high')} {item.high_count}</span>}
                            {item.medium_count > 0 && <span className="badge badge-warning">{t('security.sev.medium')} {item.medium_count}</span>}
                            {item.low_count > 0 && <span className="badge badge-info">{t('security.sev.low')} {item.low_count}</span>}
                            {item.high_count === 0 && item.medium_count === 0 && item.low_count === 0 && (
                              <span className="badge badge-success">{t('security.sev.pass')}</span>
                            )}
                          </div>
                        </td>
                        <td style={{ textAlign: 'right', paddingRight: '20px' }}>
                          <div style={{ display: 'inline-flex', gap: '6px' }}>
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              onClick={() => void handleOpenReportFromHistory(item)}
                            >
                              {t('security.viewReport')}
                            </button>
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              onClick={() => void handleExportHtml(item.id)}
                            >
                              HTML
                            </button>
                            <button
                              type="button"
                              className="btn btn-danger btn-sm"
                              onClick={() => {
                                setDeleteReportError('');
                                setReportToDelete(item);
                              }}
                            >
                              {t('common.delete')}
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        ) : !currentReport ? (
          <div className="card empty-state" style={{ padding: '64px 20px' }}>
            <div className="empty-icon">🛡️</div>
            <div className="empty-title">{t('security.emptyReport')}</div>
            <div className="empty-description">{t('security.emptyReportDesc')}</div>
          </div>
        ) : (
          <>
            {/* 报告总览区 */}
            <div className="security-overview-grid">
              <div className="card security-score-card">
                <div className="security-score-ring-wrap">
                  <svg width="124" height="124" viewBox="0 0 124 124">
                    <circle cx="62" cy="62" r="52" fill="none" stroke="#e2e8f0" strokeWidth="10" />
                    <circle
                      cx="62"
                      cy="62"
                      r="52"
                      fill="none"
                      stroke={scoreRingColor(currentReport.average_score)}
                      strokeWidth="10"
                      strokeLinecap="round"
                      strokeDasharray={`${(Math.max(0, Math.min(100, currentReport.average_score)) / 100) * 326.7} 326.7`}
                      transform="rotate(-90 62 62)"
                    />
                  </svg>
                  <div className="security-score-ring-text">
                    <span className="security-score-number">{currentReport.average_score}</span>
                    <span className="security-score-unit">/ 100</span>
                  </div>
                </div>
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap', justifyContent: 'center' }}>
                  <strong>{t('security.avgHealthScore')}</strong>
                  {renderGradeBadge(
                    currentReport.scanned_hosts === 0
                      ? 'unreachable'
                      : currentReport.average_score >= 90
                        ? 'excellent'
                        : currentReport.average_score >= 75
                          ? 'good'
                          : currentReport.average_score >= 50
                            ? 'warning'
                            : 'critical',
                  )}
                </div>
                <div style={{ fontSize: '12px', color: '#64748b' }}>
                  #{currentReport.id} · {currentReport.target_summary} · {currentReport.duration_ms} ms
                </div>
                <div style={{ display: 'flex', justifyContent: 'center' }}>
                  {currentReport.source_type === 'playbook' ? (
                    <span className="badge badge-warning">
                      {t('security.sourcePlaybookBadge')}
                      {currentReport.playbook_name
                        ? ` · ${currentReport.playbook_name}`
                        : currentReport.playbook_id
                          ? ` #${currentReport.playbook_id}`
                          : ''}
                    </span>
                  ) : (
                    <span className="badge badge-secondary">{t('security.sourceBuiltinBadge')}</span>
                  )}
                </div>
              </div>

              <div className="card security-summary-card">
                <div className="security-stat-cards">
                  <div className="security-stat-box high">
                    <div className="security-stat-count" style={{ color: '#dc2626' }}>{currentReport.high_count}</div>
                    <div className="security-stat-label">{t('security.sev.high')}</div>
                  </div>
                  <div className="security-stat-box medium">
                    <div className="security-stat-count" style={{ color: '#d97706' }}>{currentReport.medium_count}</div>
                    <div className="security-stat-label">{t('security.sev.medium')}</div>
                  </div>
                  <div className="security-stat-box low">
                    <div className="security-stat-count" style={{ color: '#2563eb' }}>{currentReport.low_count}</div>
                    <div className="security-stat-label">{t('security.sev.low')}</div>
                  </div>
                  <div className="security-stat-box pass">
                    <div className="security-stat-count" style={{ color: '#16a34a' }}>{currentReport.pass_count}</div>
                    <div className="security-stat-label">{t('security.sev.pass')}</div>
                  </div>
                </div>

                <div style={{ fontSize: '12.5px', color: '#475569' }}>
                  {t('security.hostCoverage', {
                    scanned: currentReport.scanned_hosts,
                    total: currentReport.total_hosts,
                  })}
                  {currentReport.unreachable_hosts > 0 &&
                    ` · ${t('security.unreachableCount', { count: currentReport.unreachable_hosts })}`}
                  {` · ${new Date(currentReport.started_at).toLocaleString()}`}
                </div>

                {currentReport.top_risks?.length > 0 && (
                  <div>
                    <div style={{ fontSize: '12.5px', fontWeight: 600, marginBottom: '6px', color: '#0f172a' }}>
                      {t('security.topRisksTitle')}
                    </div>
                    <ul className="security-top-risks">
                      {currentReport.top_risks.map((risk, idx) => (
                        <li key={idx}>{risk}</li>
                      ))}
                    </ul>
                  </div>
                )}
              </div>
            </div>

            {/* 主机列表与风险明细 */}
            <div className="security-workspace-split">
              <div className="card security-host-list">
                <div style={{ fontSize: '12.5px', fontWeight: 700, color: '#334155', padding: '2px 4px' }}>
                  {t('security.hostsListTitle')} ({currentReport.hosts.length})
                </div>
                {currentReport.hosts.map((h) => {
                  const isActive = selectedHost?.host_id === h.host_id;
                  const dotClass =
                    h.status !== 'scanned' || h.high_count > 0 ? 'high' : h.medium_count > 0 ? 'medium' : 'ok';
                  return (
                    <div
                      key={h.host_id}
                      role="button"
                      tabIndex={0}
                      className={`security-host-item ${isActive ? 'active' : ''}`}
                      onClick={() => setSelectedHostId(h.host_id)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          setSelectedHostId(h.host_id);
                        }
                      }}
                    >
                      <div className="security-host-item-top">
                        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                          <span className={`security-host-dot ${dotClass}`} />
                          <strong style={{ fontSize: '13px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                            {h.name || h.ip}
                          </strong>
                        </div>
                        <span style={{ fontSize: '13px', fontWeight: 700, color: h.status === 'scanned' ? scoreRingColor(h.score) : '#dc2626' }}>
                          {h.status === 'scanned' ? `${h.score}` : t('security.grade.unreachable')}
                        </span>
                      </div>
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '6px', fontSize: '11.5px', color: '#64748b' }}>
                        <span>{h.user ? `${h.user}@` : ''}{h.ip}:{h.port || 22}</span>
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          style={{ padding: '2px 8px', fontSize: '11px' }}
                          onClick={(e) => {
                            e.stopPropagation();
                            onOpenTerminal({ id: h.host_id, name: h.name || h.ip, ip: h.ip, port: h.port || 22, user: h.user });
                          }}
                        >
                          {t('security.openTerminal')}
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>

              <div className="card security-findings-panel">
                {selectedHost && (
                  <>
                    <div className="security-host-detail-header">
                      <div>
                        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                          <h2 style={{ margin: 0, fontSize: '17px' }}>
                            {selectedHost.name ? `${selectedHost.name} (${selectedHost.ip})` : selectedHost.ip}
                          </h2>
                          {renderGradeBadge(selectedHost.grade)}
                        </div>
                        <div style={{ fontSize: '12.5px', color: '#64748b', marginTop: '4px' }}>
                          {selectedHost.user}@{selectedHost.ip}:{selectedHost.port || 22}
                          {selectedHost.hostname ? ` · ${selectedHost.hostname}` : ''}
                          {selectedHost.os ? ` · ${selectedHost.os}` : ''}
                        </div>
                      </div>

                      <div className="schedule-segmented">
                        {(
                          [
                            { key: 'all', label: t('security.filterAll') },
                            { key: 'risks', label: t('security.filterRisks') },
                            { key: 'high', label: t('security.sev.high') },
                            { key: 'medium', label: t('security.sev.medium') },
                          ] as const
                        ).map((item) => (
                          <button
                            key={item.key}
                            type="button"
                            className={`schedule-segmented-btn ${findingFilter === item.key ? 'active' : ''}`}
                            onClick={() => setFindingFilter(item.key)}
                          >
                            {item.label}
                          </button>
                        ))}
                      </div>
                    </div>

                    {selectedHost.error && (
                      <div className="security-finding-card sev-high" style={{ background: '#fef2f2' }}>
                        <strong>{t('security.hostErrorTitle')}</strong>
                        <div style={{ fontSize: '13px', color: '#991b1b' }}>{selectedHost.error}</div>
                      </div>
                    )}

                    {selectedHost.status === 'scanned' && visibleFindings.length === 0 && (
                      <div className="empty-state" style={{ padding: '36px 16px' }}>
                        <div className="empty-title">{t('security.noMatchingFindings')}</div>
                      </div>
                    )}

                    {visibleFindings.map((finding) => {
                      const evKey = `${selectedHost.host_id}:${finding.id}`;
                      const evOpen = expandedEvidence[evKey] ?? (finding.severity === 'high' || finding.severity === 'medium');
                      const busyKey = `${finding.remediation_template}:${selectedHost.host_id}`;
                      return (
                        <div key={finding.id} className={`security-finding-card sev-${finding.severity}`}>
                          <div className="security-finding-head">
                            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                              {renderSeverityBadge(finding.severity)}
                              <strong style={{ fontSize: '14px', color: '#0f172a' }}>
                                {finding.title_key ? t(finding.title_key) : finding.title}
                              </strong>
                            </div>
                            {finding.evidence && (
                              <button
                                type="button"
                                className="btn btn-secondary btn-sm"
                                onClick={() => setExpandedEvidence((prev) => ({ ...prev, [evKey]: !evOpen }))}
                              >
                                {evOpen ? t('security.hideEvidence') : t('security.showEvidence')}
                              </button>
                            )}
                          </div>

                          <div style={{ fontSize: '13.5px', color: '#1e293b' }}>{finding.summary}</div>

                          {finding.recommendation && (
                            <div style={{ fontSize: '12.5px', color: '#475569' }}>
                              <strong>{t('security.recommendationLabel')}：</strong>
                              {finding.recommendation}
                            </div>
                          )}

                          {evOpen && finding.evidence && (
                            <pre className="security-finding-evidence">{finding.evidence}</pre>
                          )}

                          {finding.remediation_template && (
                            <div className="security-remediation-row">
                              <button
                                type="button"
                                className="btn btn-primary btn-sm"
                                disabled={Boolean(creatingTemplate)}
                                onClick={() => void handleCreateRemediation(finding.remediation_template!, selectedHost.host_id)}
                              >
                                {creatingTemplate === busyKey ? t('common.loading') : t('security.generateRemediationBtn')}
                              </button>
                              <span className="security-remediation-hint">{t('security.remediationDryRunHint')}</span>
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </>
                )}
              </div>
            </div>
          </>
        )}

        {/* 首次主机 SSH 公钥指纹信任确认弹窗 */}
        {pendingHostKeys && (
          <div className="modal-overlay" onClick={() => { if (!trustBusy) setPendingHostKeys(null); }}>
            <section
              className="modal schedule-modal-wide"
              role="dialog"
              aria-modal="true"
              aria-labelledby="security-trust-modal-title"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="modal-header">
                <h2 className="modal-title" id="security-trust-modal-title">
                  {t('operations.inspectTrustTitle')}
                </h2>
                <button
                  type="button"
                  className="modal-close"
                  disabled={trustBusy}
                  aria-label={t('common.close')}
                  onClick={() => setPendingHostKeys(null)}
                >
                  ✕
                </button>
              </div>
              <p style={{ fontSize: '13px', color: '#475569', margin: 0 }}>
                {t('operations.inspectTrustDesc', { count: unknownKeys.length })}
              </p>
              <div className="security-trust-modal-list">
                {unknownKeys.map((item) => (
                  <label key={item.host_id} className="security-trust-row">
                    <input
                      type="checkbox"
                      disabled={trustBusy}
                      checked={trustSelected.includes(item.host_id)}
                      onChange={(e) =>
                        setTrustSelected((prev) =>
                          e.target.checked ? [...prev, item.host_id] : prev.filter((id) => id !== item.host_id),
                        )
                      }
                    />
                    <div>
                      <div style={{ fontSize: '13px', fontWeight: 600 }}>
                        {item.name ? `${item.name} · ` : ''}{item.ip}:{item.port}
                      </div>
                      <code>{item.key_type || 'SSH'} · {item.fingerprint}</code>
                    </div>
                  </label>
                ))}
              </div>
              {mismatchKeys.length > 0 && (
                <div className="schedule-last-error" style={{ marginBottom: '12px' }}>
                  <strong>{t('operations.inspectMismatchTitle')}</strong>
                  {mismatchKeys.map((item) => (
                    <div key={item.host_id}>{item.ip}:{item.port} — {item.error || item.fingerprint}</div>
                  ))}
                </div>
              )}
              <div className="form-actions">
                <button
                  type="button"
                  className="btn btn-secondary"
                  disabled={trustBusy}
                  onClick={() => {
                    setPendingHostKeys(null);
                    setPendingTargetHostIds([]);
                  }}
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  className="btn btn-secondary"
                  disabled={trustBusy}
                  onClick={() => void handleSkipTrustAndRun()}
                >
                  {t('security.skipTrustAndRun')}
                </button>
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={trustBusy || trustSelected.length === 0 || pendingTargetHostIds.length === 0}
                  onClick={() => void handleTrustAndRun()}
                >
                  {trustBusy ? t('common.loading') : t('security.trustAndRun', { count: trustSelected.length })}
                </button>
              </div>
            </section>
          </div>
        )}

        <ConfirmDialog
          open={Boolean(reportToDelete)}
          title={t('security.deleteReportTitle')}
          message={t('security.deleteReportConfirm', { id: reportToDelete?.id ?? 0 })}
          confirmLabel={t('common.delete')}
          danger
          busy={deletingReport}
          error={deleteReportError}
          onConfirm={confirmDeleteReport}
          onCancel={() => setReportToDelete(null)}
        />

        <AuditPolicyModal
          open={policyModalOpen}
          onClose={() => setPolicyModalOpen(false)}
          onSaved={() => toast.success(t('security.policySavedToast'))}
        />

        <AuditScriptModal
          open={scriptModalOpen}
          creatingPlaybook={creatingAuditPlaybook}
          onClose={() => setScriptModalOpen(false)}
          onSaveAsPlaybook={() => void handleCreateAuditPlaybook()}
        />
      </div>
    </div>
  );
}
