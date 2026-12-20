import { useCallback, useEffect, useMemo, useState } from 'react';
import { EventsOn } from '../../wailsjs/runtime/runtime.js';
import { ConfirmDialog } from '../components/common/ConfirmDialog';
import { useToast } from '../components/common/Toast';
import { AuditPlanDialog } from '../components/SecurityAudit/AuditPlanDialog';
import { AuditReleasePanel } from '../components/SecurityAudit/AuditReleasePanel';
import { AuditPolicyModal } from '../components/SecurityAudit/AuditPolicyModal';
import { AuditScriptModal } from '../components/SecurityAudit/AuditScriptModal';
import {
  SecurityAuditHistoryTable,
  SecurityAuditReportView,
} from '../components/SecurityAudit/SecurityAuditReportView';
import { useI18n } from '../i18n';
import {
  api,
  type AssetHostKeyStatus,
  type AuditPlanRelease,
  type Group,
  type Host,
  type Project,
  type SecurityAuditProgress,
  type SecurityAuditReport,
  type SecurityAuditReportSummary,
  type SecurityAuditScope,
  type SecurityAuditTargetRef,
} from '../services/api';
import {
  findAuditPlanRelease,
  getSecurityAuditCompletionToast,
  MAX_SECURITY_AUDIT_HOSTS,
  normalizePositiveIds,
  securityAuditInlineMessage,
  type SecurityAuditReleaseState,
  type SecurityFindingFilter,
  validateAuditPlanReleaseSelection,
  validateSecurityAuditTarget,
} from '../services/security-audit-utils';
import type { TerminalHost } from './TerminalWorkspace';
import '../App.css';
import './SecurityAudit.css';
import '../components/SecurityAudit/AuditPlanReleases.css';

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
  const { t, language } = useI18n();
  const en = language === 'en';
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
  const [auditMode, setAuditMode] = useState<'builtin' | 'playbook' | 'release'>('builtin');
  const [selectedPlaybookId, setSelectedPlaybookId] = useState<number>(0);
  const [selectedReleaseId, setSelectedReleaseId] = useState<number>(0);
  const [releases, setReleases] = useState<AuditPlanRelease[]>([]);
  const [releasesLoading, setReleasesLoading] = useState(true);
  const [releasesLoaded, setReleasesLoaded] = useState(false);
  const [releasesError, setReleasesError] = useState('');
  const [pendingReleaseRun, setPendingReleaseRun] = useState<AuditPlanRelease | null>(null);

  const [loading, setLoading] = useState(true);
  const [scanning, setScanning] = useState(false);
  const [progress, setProgress] = useState<SecurityAuditProgress | null>(null);
  const [creatingTemplate, setCreatingTemplate] = useState<string>('');
  const [creatingAuditPlaybook, setCreatingAuditPlaybook] = useState(false);
  const [planOpen, setPlanOpen] = useState(false);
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

  const loadReleases = useCallback(async () => {
    setReleasesLoading(true);
    try {
      const list = await api.security.auditPlans().ListAuditPlanReleases();
      setReleases(Array.isArray(list) ? list : []);
      setReleasesError('');
      setReleasesLoaded(true);
    } catch (err) {
      setReleases([]);
      setReleasesError(String(err));
      setReleasesLoaded(true);
    } finally {
      setReleasesLoading(false);
    }
  }, []);

  const loadBaseData = useCallback(async () => {
    void loadReleases();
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

  const targetErrorText = useCallback(
    (key: string) => securityAuditInlineMessage(key, en) || t(key, { max: MAX_SECURITY_AUDIT_HOSTS }),
    [en, t],
  );

  const releaseState: SecurityAuditReleaseState = releasesLoading
    ? 'loading'
    : releasesError
      ? 'error'
      : releasesLoaded
        ? 'loaded'
        : 'loading';
  const selectedRelease = findAuditPlanRelease(releases, selectedReleaseId);
  const releaseValidationKey =
    auditMode === 'release'
      ? validateAuditPlanReleaseSelection(selectedReleaseId, releases, releaseState, true)
      : '';
  const releaseValidationText = releaseValidationKey ? targetErrorText(releaseValidationKey) : '';

  const effectivePlaybookId = auditMode === 'playbook' && selectedPlaybookId > 0 ? selectedPlaybookId : undefined;
  const effectiveReleaseId = auditMode === 'release' && selectedReleaseId > 0 ? selectedReleaseId : undefined;

  const currentTargetRef = useMemo<SecurityAuditTargetRef>(() => {
    const selector = effectiveReleaseId
      ? { release_id: effectiveReleaseId }
      : effectivePlaybookId
        ? { playbook_id: effectivePlaybookId }
        : {};
    if (scope === 'groups') {
      return {
        scope: 'groups',
        group_ids: selectedGroupIds,
        ...selector,
      };
    }
    if (scope === 'hosts') {
      return {
        scope: 'hosts',
        host_ids: selectedHostIds,
        ...selector,
      };
    }
    return { scope: 'all', ...selector };
  }, [scope, selectedGroupIds, selectedHostIds, effectivePlaybookId, effectiveReleaseId]);

  const resolvedTargetHostIds = useMemo(() => {
    const limit = auditMode === 'release' ? undefined : MAX_SECURITY_AUDIT_HOSTS;
    if (scope === 'all') {
      return hosts.slice(0, limit).map((h) => h.id);
    }
    if (scope === 'groups') {
      const gset = new Set(selectedGroupIds);
      return hosts
        .filter((h) => (h.groups ?? []).some((gid) => gset.has(gid)))
        .slice(0, limit)
        .map((h) => h.id);
    }
    return selectedHostIds.slice(0, limit);
  }, [scope, hosts, selectedGroupIds, selectedHostIds, auditMode]);

  const releaseScopeTooLarge = auditMode === 'release' && resolvedTargetHostIds.length > MAX_SECURITY_AUDIT_HOSTS;
  const [pendingRun, setPendingRun] = useState<(() => Promise<void>) | null>(null);
  const executeAuditNow = async () => {
    if (auditMode === 'release') {
      const releaseError = validateAuditPlanReleaseSelection(selectedReleaseId, releases, releaseState, true);
      if (releaseError) {
        toast.error(targetErrorText(releaseError));
        setScanning(false);
        return;
      }
    }
    setScanning(true);
    setProgress(null);
    try {
      const rep = await api.security.runByTarget(
        scope,
        selectedGroupIds,
        selectedHostIds,
        auditMode === 'playbook' ? selectedPlaybookId : 0,
        auditMode === 'release' ? selectedReleaseId : 0,
      );
      setCurrentReport(rep);
      setSelectedHostId(rep.hosts?.[0]?.host_id ?? null);
      setActiveTab('report');
      const list = await api.security.listReports(50);
      setReports(list);
      const completedMessage = getSecurityAuditCompletionToast(rep);
      const message = t(completedMessage.key, completedMessage.params);
      if (rep.status === 'failed') toast.error(message);
      else if (rep.status === 'partial') toast.warning(message);
      else toast.success(message);
    } catch (err) {
      toast.error(String(err));
    } finally {
      setScanning(false);
    }
  };

  const beginAuditRun = async () => {
    if (scanning) return;
    setScanning(true);
    try {
      const checks = await api.security.checkHostKeys(resolvedTargetHostIds);
      const unknown = checks.filter((item) => item.status === 'unknown' && item.fingerprint);
      if (unknown.length > 0) {
        // Resume the same confirmed mode, version and target after reviewing SSH keys.
        setPendingRun(() => executeAuditNow);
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

  const confirmReleaseRun = async () => {
    if (!pendingReleaseRun || scanning) return;
    const release = pendingReleaseRun;
    setPendingReleaseRun(null);
    const releaseError = validateAuditPlanReleaseSelection(selectedReleaseId, releases, releaseState, true);
    if (auditMode !== 'release' || releaseError || selectedReleaseId !== release.id || selectedRelease?.digest !== release.digest || releaseScopeTooLarge) {
      toast.error(targetErrorText(releaseError || 'security.errorReleaseMissing'));
      return;
    }
    await beginAuditRun();
  };

  const handleStartAudit = async () => {
    if (scanning) return;
    if (auditMode === 'playbook' && selectedPlaybookId <= 0) {
      toast.error(t('security.errorSelectPlaybook'));
      return;
    }
    if (auditMode === 'release') {
      const releaseError = validateAuditPlanReleaseSelection(selectedReleaseId, releases, releaseState, true);
      if (releaseError) {
        toast.error(targetErrorText(releaseError));
        return;
      }
    }
    const validationErr = releaseScopeTooLarge ? 'security.errorHostLimit' : validateSecurityAuditTarget(currentTargetRef);
    if (validationErr) {
      toast.error(targetErrorText(validationErr));
      return;
    }
    if (resolvedTargetHostIds.length === 0) {
      toast.error(t('security.errorNoMatchingHosts'));
      return;
    }
    if (auditMode === 'release') {
      const release = findAuditPlanRelease(releases, selectedReleaseId);
      if (!release) {
        toast.error(targetErrorText('security.errorReleaseMissing'));
        return;
      }
      setPendingReleaseRun(release);
      return;
    }
    await beginAuditRun();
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
      setPendingRun(null);
      await pendingRun?.();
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
    setPendingRun(null);
    await pendingRun?.();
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
            <button className="btn btn-secondary" disabled={scanning || loading} onClick={() => setPlanOpen(true)}>
              {t('security.sourceAuditPlan')}
            </button>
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
              disabled={scanning || Boolean(releaseValidationKey)}
              onClick={() => {
                if (auditMode === 'release') {
                  const releaseError = validateAuditPlanReleaseSelection(selectedReleaseId, releases, releaseState, true);
                  if (releaseError) {
                    toast.error(targetErrorText(releaseError));
                    return;
                  }
                }
                const errKey = releaseScopeTooLarge ? 'security.errorHostLimit' : validateSecurityAuditTarget(currentTargetRef);
                if (errKey) {
                  toast.error(targetErrorText(errKey));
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
              disabled={scanning || hosts.length === 0 || Boolean(releaseValidationKey)}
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
                  { key: 'all', label: `${t('security.scopeAll')} (${auditMode === 'release' ? hosts.length : Math.min(hosts.length, MAX_SECURITY_AUDIT_HOSTS)})` },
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
                <button
                  type="button"
                  role="tab"
                  aria-selected={auditMode === 'release'}
                  className={`schedule-segmented-btn ${auditMode === 'release' ? 'active' : ''}`}
                  disabled={scanning}
                  onClick={() => setAuditMode('release')}
                >
                  {en ? 'Published plans' : '已发布方案'}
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
              {auditMode === 'release' && (
                <>
                  <select
                    className="form-input security-playbook-select"
                    aria-label={en ? 'Published audit plan version' : '已发布体检方案版本'}
                    disabled={scanning}
                    value={selectedReleaseId > 0 ? String(selectedReleaseId) : ''}
                    onChange={(e) => setSelectedReleaseId(Number(e.target.value) || 0)}
                  >
                    <option value="">{en ? 'Select published plan version' : '选择已发布体检方案版本'}</option>
                    {releases.map((release) => (
                      <option key={release.id} value={release.id}>
                        {release.name} (#{release.id})
                      </option>
                    ))}
                    {selectedReleaseId > 0 && !findAuditPlanRelease(releases, selectedReleaseId) && (
                      <option value={selectedReleaseId}>
                        {releaseState === 'loading'
                          ? (en ? `Version #${selectedReleaseId} (loading…)` : `版本 #${selectedReleaseId}（加载中…）`)
                          : (en ? `Version #${selectedReleaseId} (missing)` : `版本 #${selectedReleaseId}（缺失）`)}
                      </option>
                    )}
                  </select>
                  <button
                    type="button"
                    className="btn btn-secondary btn-sm"
                    disabled={scanning || releasesLoading}
                    onClick={() => void loadReleases()}
                  >
                    {releasesLoading ? t('common.loading') : (en ? 'Refresh versions' : '刷新版本')}
                  </button>
                </>
              )}
            </div>
            {auditMode === 'playbook' && (
              <span className="form-hint" style={{ margin: 0 }}>
                {t('security.auditModePlaybookHint')}
              </span>
            )}
          </div>

          {auditMode === 'release' && (
            <div className="security-release-detail">
              {selectedRelease && releaseState === 'loaded' && !releaseValidationKey ? (
                <AuditReleasePanel
                  en={en}
                  release={selectedRelease}
                  hint={en
                    ? 'Runs use this fixed published snapshot. Editing the draft does not change it, and a missing version never falls back.'
                    : '运行将使用该固定已发布版本；修改草稿不会改变它，版本缺失时不会自动回退。'}
                />
              ) : releaseState === 'loading' ? (
                <AuditReleasePanel
                  en={en}
                  missingId={selectedReleaseId || undefined}
                  loadingMessage={en ? 'Loading published plan versions…' : '正在加载已发布体检方案版本…'}
                />
              ) : (
                <>
                  <AuditReleasePanel
                    en={en}
                    missingId={selectedReleaseId || undefined}
                    errorMessage={releaseValidationText || (en ? 'Select a published audit plan version.' : '请选择一个已发布体检方案版本。')}
                  />
                  {releasesError && (
                    <p className="audit-release-error">
                      {en ? `Could not load published versions: ${releasesError}` : `无法加载已发布版本：${releasesError}`}
                    </p>
                  )}
                  {releaseState === 'loaded' && releases.length === 0 && (
                    <p className="audit-release-hint">
                      {en
                        ? 'No published versions yet. Open the read-only audit plan dialog, save a plan and publish a fixed version.'
                        : '暂无已发布版本。请在只读体检方案窗口中保存方案并发布固定版本。'}
                    </p>
                  )}
                </>
              )}
            </div>
          )}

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
          <SecurityAuditHistoryTable
            reports={reports}
            onOpenReport={(item) => void handleOpenReportFromHistory(item)}
            onExportHtml={(id) => void handleExportHtml(id)}
            onDeleteReport={(item) => {
              setDeleteReportError('');
              setReportToDelete(item);
            }}
          />
        ) : !currentReport ? (
          <div className="card empty-state" style={{ padding: '64px 20px' }}>
            <div className="empty-icon">🛡️</div>
            <div className="empty-title">{t('security.emptyReport')}</div>
            <div className="empty-description">{t('security.emptyReportDesc')}</div>
          </div>
        ) : (
          <SecurityAuditReportView
            report={currentReport}
            selectedHostId={selectedHostId}
            findingFilter={findingFilter}
            expandedEvidence={expandedEvidence}
            creatingTemplate={creatingTemplate}
            onSelectHost={setSelectedHostId}
            onFindingFilterChange={setFindingFilter}
            onSetEvidenceOpen={(key, open) =>
              setExpandedEvidence((prev) => ({ ...prev, [key]: open }))
            }
            onCreateRemediation={(templateId, hostId) => void handleCreateRemediation(templateId, hostId)}
            onOpenTerminal={onOpenTerminal}
          />
        )}

        {/* 已发布固定版本运行前确认弹窗 */}
        {pendingReleaseRun && (
          <div className="modal-overlay" onClick={() => { if (!scanning) setPendingReleaseRun(null); }}>
            <section
              className="modal schedule-modal-wide"
              role="dialog"
              aria-modal="true"
              aria-labelledby="security-release-confirm-title"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="modal-header">
                <h2 className="modal-title" id="security-release-confirm-title">
                  {en ? 'Confirm fixed published version run' : '确认运行已发布固定版本'}
                </h2>
                <button
                  type="button"
                  className="modal-close"
                  disabled={scanning}
                  aria-label={t('common.close')}
                  onClick={() => setPendingReleaseRun(null)}
                >
                  ✕
                </button>
              </div>
              <div className="security-release-confirm-body">
                <p className="audit-release-hint">
                  {en
                    ? 'The read-only audit will use this fixed published version. It will not use the draft, switch versions, or fall back if the version becomes unavailable.'
                    : '本次只读体检将使用以下固定已发布版本，不会使用草稿、自动换版，版本不可用时也不会回退。'}
                </p>
                <AuditReleasePanel
                  en={en}
                  release={pendingReleaseRun}
                  hint={en
                    ? `Target: ${scope === 'all' ? 'all hosts' : scope === 'groups' ? `${selectedGroupIds.length} group(s)` : `${selectedHostIds.length} selected host(s)`} · ${resolvedTargetHostIds.length} host(s) in scope.`
                    : `目标范围：${scope === 'all' ? '全部主机' : scope === 'groups' ? `${selectedGroupIds.length} 个分组` : `已选 ${selectedHostIds.length} 台主机`}，共 ${resolvedTargetHostIds.length} 台。`}
                />
              </div>
              <div className="form-actions security-release-confirm-actions">
                <button
                  type="button"
                  className="btn btn-secondary"
                  disabled={scanning}
                  onClick={() => setPendingReleaseRun(null)}
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={scanning}
                  onClick={() => void confirmReleaseRun()}
                >
                  {en ? 'Confirm and run' : '确认并运行'}
                </button>
              </div>
            </section>
          </div>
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

        {planOpen && <AuditPlanDialog hosts={hosts}
          onClose={() => { setPlanOpen(false); void loadReleases(); }}
          onReleasesChanged={() => void loadReleases()}
          onReport={report => {
            setPlanOpen(false);
            void loadReleases();
            setCurrentReport(report);
            setSelectedHostId(report.hosts[0]?.host_id ?? null);
            setFindingFilter('all');
            setExpandedEvidence({});
            setActiveTab('report');
            void api.security.listReports(50).then(setReports).catch(err => toast.error(String(err)));
          }} />}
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
