import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EventsOn } from '../../wailsjs/runtime/runtime.js';
import { ConfirmDialog } from '../components/common/ConfirmDialog';
import { useToast } from '../components/common/Toast';
import { AuditPlanDialog } from '../components/SecurityAudit/AuditPlanDialog';
import { AuditReleasePanel } from '../components/SecurityAudit/AuditReleasePanel';
import { AuditPolicyModal } from '../components/SecurityAudit/AuditPolicyModal';
import { AuditRunStatus, type AuditRunPhase } from '../components/SecurityAudit/AuditRunStatus';
import {
  AuditStart,
  AuditPlans,
  AuditIcon,
  type PlanChoice,
  type EditorTarget,
} from '../components/SecurityAudit/AuditWorkspace';
import { AuditScheduleDialog } from '../components/Schedule/AuditScheduleDialog';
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
  type SecurityAuditProgress,
  type SecurityAuditReport,
  type SecurityAuditReportSummary,
  type SecurityAuditScope,
  type SecurityAuditTargetRef,
} from '../services/api';
import {
  getSecurityAuditCompletionToast,
  MAX_SECURITY_AUDIT_HOSTS,
  normalizePositiveIds,
  type SecurityFindingFilter,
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
  onOpenTerminal: (host: TerminalHost) => void;
}

export function SecurityAudit({ destination, onOpenProject, onOpenTerminal }: SecurityAuditProps) {
  const { t, language } = useI18n();
  const en = language === 'en';
  const toast = useToast();

  const [view, setView] = useState<'start' | 'plans' | 'history' | 'report'>('start');
  const [editor, setEditor] = useState<EditorTarget | null>(null);
  const [schedule, setSchedule] = useState<SecurityAuditTargetRef | null>(null);
  const [choice, setChoice] = useState<PlanChoice>('standard');
  const [disabledCount, setDisabledCount] = useState<number>();
  const [drafts, setDrafts] = useState<{ id: number; name: string }[]>([]);
  const [plansError, setPlansError] = useState('');
  const [preparing, setPreparing] = useState(false);
  const planRequest = useRef(0);
  const reportRequest = useRef(0);
  const [hosts, setHosts] = useState<Host[]>([]);
  const [groups, setGroups] = useState<Group[]>([]);
  const [reports, setReports] = useState<SecurityAuditReportSummary[]>([]);
  const [currentReport, setCurrentReport] = useState<SecurityAuditReport | null>(null);
  const [selectedHostId, setSelectedHostId] = useState<number | null>(null);
  const [findingFilter, setFindingFilter] = useState<SecurityFindingFilter>('all');

  const [scope, setScope] = useState<SecurityAuditScope>('hosts');
  const [selectedGroupIds, setSelectedGroupIds] = useState<number[]>([]);
  const [selectedHostIds, setSelectedHostIds] = useState<number[]>([]);
  const [releases, setReleases] = useState<AuditPlanRelease[]>([]);
  const [pendingReleaseRun, setPendingReleaseRun] = useState<AuditPlanRelease | null>(null);

  const [loading, setLoading] = useState(true);
  const [scanning, setScanning] = useState(false);
  const [progress, setProgress] = useState<SecurityAuditProgress | null>(null);
  const [runPhase, setRunPhase] = useState<AuditRunPhase | null>(null);
  const [runMeta, setRunMeta] = useState<{ planName: string; hostCount: number } | null>(null);
  const [runStartedAt, setRunStartedAt] = useState<number | null>(null);
  const [elapsedMs, setElapsedMs] = useState(0);
  const [runError, setRunError] = useState('');
  const statusAnchorRef = useRef<HTMLDivElement | null>(null);
  const [creatingTemplate, setCreatingTemplate] = useState<string>('');
  const [policyModalOpen, setPolicyModalOpen] = useState(false);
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

  const loadPlans = useCallback(async () => {
    const request = ++planRequest.current;
    try {
      const bridge = api.security.auditPlans();
      const [plans, versions] = await Promise.all([bridge.ListAuditPlans(), bridge.ListAuditPlanReleases()]);
      if (request !== planRequest.current) return;
      setDrafts(plans ?? []);
      setReleases(versions ?? []);
      setPlansError('');
    } catch (err) {
      if (request === planRequest.current) setPlansError(String(err));
    }
  }, []);

  const loadBaseData = useCallback(async () => {
    void loadPlans();
    void api.security
      .getPolicy()
      .then((p) => setDisabledCount(p.disabled_checks?.length ?? 0))
      .catch((err) => toast.error(String(err)));
    void api.security
      .listReports(50)
      .then(setReports)
      .catch((err) => toast.error(String(err)));
    try {
      const [hostList, groupList] = await Promise.all([api.inventory.listHosts(), api.inventory.listGroups()]);
      setHosts(hostList ?? []);
      setGroups(groupList ?? []);
    } catch (err) {
      toast.error(String(err));
    } finally {
      setLoading(false);
    }
  }, [loadPlans, toast]);

  useEffect(() => {
    void loadBaseData();
  }, [loadBaseData]);

  useEffect(() => {
    const cancelProgress = EventsOn('security:manual-progress', (raw: unknown) => {
      const p = raw as SecurityAuditProgress | undefined;
      if (p && typeof p.total_hosts === 'number' && p.total_hosts > 0) {
        setProgress(previous => previous && previous.scanned_hosts > p.scanned_hosts ? previous : p);
      }
    });
    const cancelUpdated = EventsOn('security:updated', () => {
      void api.security
        .listReports(50)
        .then(setReports)
        .catch(() => {});
    });
    return () => {
      if (typeof cancelProgress === 'function') cancelProgress();
      if (typeof cancelUpdated === 'function') cancelUpdated();
    };
  }, []);

  useEffect(() => {
    if (runStartedAt === null || !runPhase) {
      setElapsedMs(0);
      return;
    }
    const tick = () => setElapsedMs(Math.max(0, Date.now() - runStartedAt));
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [runStartedAt, runPhase]);

  useEffect(() => {
    if (!runPhase && !runError) return;
    if (view !== 'start') return;
    const node = statusAnchorRef.current;
    if (!node || typeof node.scrollIntoView !== 'function') return;
    const reduceMotion =
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    node.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'nearest' });
  }, [runPhase, runError, view]);

  const showReport = (rep: SecurityAuditReport) => {
    reportRequest.current++;
    setCurrentReport(rep);
    setSelectedHostId(rep.hosts?.[0]?.host_id ?? null);
    setFindingFilter('all');
    setExpandedEvidence({});
    setView('report');
  };

  const openReport = async (id: number) => {
    const request = ++reportRequest.current;
    try {
      const rep = await api.security.getReport(id);
      if (request === reportRequest.current) showReport(rep);
    } catch (err) {
      if (request === reportRequest.current) toast.error(String(err));
    }
  };

  useEffect(() => {
    if (!destination) return;
    if (destination.hostIds?.length) {
      reportRequest.current++;
      setScope('hosts');
      setSelectedHostIds(normalizePositiveIds(destination.hostIds));
      setView('start');
    }
    if (destination.reportId) void openReport(destination.reportId);
  }, [destination?.nonce]);

  const resolvedTargetHostIds = useMemo(
    () =>
      hosts
        .filter(
          (h) =>
            scope === 'all' ||
            (scope === 'hosts'
              ? selectedHostIds.includes(h.id)
              : h.groups?.some((id) => selectedGroupIds.includes(id))),
        )
        .map((h) => h.id),
    [scope, hosts, selectedGroupIds, selectedHostIds],
  );

  const currentPlanLabel = useMemo(() => {
    if (typeof choice === 'string') {
      if (choice === 'quick') return en ? 'Quick audit' : '快速体检';
      if (choice === 'production') return en ? 'Production audit' : '生产体检';
      return en ? 'Standard audit' : '标准体检';
    }
    return `${choice.name} · #${choice.id}`;
  }, [choice, en]);

  const [pendingRun, setPendingRun] = useState<(() => Promise<void>) | null>(null);
  const busy = scanning || preparing || loading || trustBusy;
  const runBusy = scanning || preparing || trustBusy;

  const executeAuditNow = async (release: AuditPlanRelease, ids: number[]) => {
    setRunError('');
    setRunMeta({ planName: release.name, hostCount: ids.length });
    setRunStartedAt(Date.now());
    setRunPhase('running');
    setScanning(true);
    setProgress(null);
    try {
      // Freeze the exact host list shown at confirmation, even for dynamic groups.
      const rep = await api.security.runByTarget('hosts', [], ids, release.id);
      setRunPhase(null);
      setRunMeta(null);
      setRunStartedAt(null);
      setProgress(null);
      showReport(rep);
      void api.security
        .listReports(50)
        .then(setReports)
        .catch((err) => toast.error(String(err)));
      const completedMessage = getSecurityAuditCompletionToast(rep);
      const message = t(completedMessage.key, completedMessage.params);
      if (rep.status === 'failed') toast.error(message);
      else if (rep.status === 'partial') toast.warning(message);
      else toast.success(message);
    } catch (err) {
      const msg = String(err);
      setRunError(msg);
      toast.error(msg);
      setRunPhase(null);
      setRunStartedAt(null);
    } finally {
      setScanning(false);
    }
  };

  const confirmReleaseRun = async () => {
    if (!pendingReleaseRun || busy) return;
    const release = pendingReleaseRun;
    const ids = resolvedTargetHostIds;
    const run = () => executeAuditNow(release, ids);
    setPendingReleaseRun(null);
    setRunError('');
    setRunMeta({ planName: release.name, hostCount: ids.length });
    setRunStartedAt(Date.now());
    setRunPhase('checking_keys');
    setPreparing(true);
    try {
      const checks = await api.security.checkHostKeys(ids);
      const unknown = checks.filter((item) => item.status === 'unknown' && item.fingerprint);
      if (unknown.length) {
        setPendingRun(() => run);
        setPendingHostKeys(checks);
        setPendingTargetHostIds(ids);
        setTrustSelected(unknown.map((item) => item.host_id));
        setRunPhase(null);
        setRunStartedAt(null);
      } else {
        setPreparing(false);
        await run();
      }
    } catch (err) {
      const msg = String(err);
      setRunError(msg);
      toast.error(msg);
      setRunPhase(null);
      setRunStartedAt(null);
    } finally {
      setPreparing(false);
    }
  };

  const prepareAction = async (action: 'run' | 'schedule') => {
    if (busy || !resolvedTargetHostIds.length || resolvedTargetHostIds.length > MAX_SECURITY_AUDIT_HOSTS) return;
    setPreparing(true);
    if (action === 'run') {
      setRunError('');
      setRunMeta({ planName: currentPlanLabel, hostCount: resolvedTargetHostIds.length });
      setRunStartedAt(Date.now());
      setRunPhase('preparing_plan');
    }
    reportRequest.current++;
    try {
      const plans = api.security.auditPlans();
      let release: AuditPlanRelease;
      if (typeof choice === 'string') {
        release = await plans.FreezeAuditPreset(en, choice);
      } else {
        const current = (await plans.ListAuditPlanReleases()).find((r) => r.id === choice.id);
        if (!current || current.digest !== choice.digest || current.plan_id !== choice.plan_id) {
          throw new Error(en ? 'This version is unavailable. Choose another plan.' : '所选版本不可用，请重新选择方案。');
        }
        release = current;
      }
      if (!Number.isSafeInteger(release.id) || release.id <= 0 || !release.digest)
        throw new Error(en ? 'Invalid plan version' : '方案版本无效');
      const target: SecurityAuditTargetRef = {
        scope,
        release_id: release.id,
        ...(scope === 'groups' ? { group_ids: selectedGroupIds } : {}),
        ...(scope === 'hosts' ? { host_ids: resolvedTargetHostIds } : {}),
      };
      const key = validateSecurityAuditTarget(target);
      if (key) throw new Error(t(key, { max: MAX_SECURITY_AUDIT_HOSTS }));
      if (action === 'schedule') setSchedule(target);
      else {
        setRunPhase(null);
        setRunStartedAt(null);
        setPendingReleaseRun(release);
      }
    } catch (err) {
      const msg = String(err);
      if (action === 'run') {
        setRunError(msg);
        setRunPhase(null);
        setRunStartedAt(null);
      }
      toast.error(msg);
    } finally {
      setPreparing(false);
    }
  };

  const choosePlan = (next: PlanChoice) => {
    setChoice(next);
    setEditor(null);
    setView('start');
  };

  const handleTrustAndRun = async () => {
    if (!pendingHostKeys || trustBusy) return;
    const run = pendingRun;
    const toTrust = pendingHostKeys
      .filter((item) => item.status === 'unknown' && item.fingerprint && trustSelected.includes(item.host_id))
      .map((item) => ({ host_id: item.host_id, fingerprint: item.fingerprint! }));
    setRunError('');
    setRunStartedAt(Date.now());
    setRunPhase('trusting_keys');
    setTrustBusy(true);
    try {
      if (toTrust.length > 0) {
        await api.security.trustHostKeys(toTrust);
      }
      setPendingHostKeys(null);
      setPendingTargetHostIds([]);
      setPendingRun(null);
      setTrustBusy(false);
      await run?.();
    } catch (err) {
      const msg = String(err);
      setRunError(msg);
      toast.error(msg);
      setRunPhase(null);
      setRunStartedAt(null);
    } finally {
      setTrustBusy(false);
    }
  };

  const handleSkipTrustAndRun = async () => {
    if (trustBusy) return;
    const run = pendingRun;
    setPendingHostKeys(null);
    setPendingTargetHostIds([]);
    setPendingRun(null);
    await run?.();
  };

  const cancelTrustModal = () => {
    if (trustBusy) return;
    setPendingHostKeys(null);
    setPendingTargetHostIds([]);
    setPendingRun(null);
    setRunPhase(null);
    setRunStartedAt(null);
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

  const confirmDeleteReport = async () => {
    if (!reportToDelete || deletingReport) return;
    setDeletingReport(true);
    setDeleteReportError('');
    try {
      await api.security.deleteReport(reportToDelete.id);
      if (currentReport?.id === reportToDelete.id) {
        setView('history');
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
      <div className={`page-container audit-workspace${!loading && runBusy ? ' audit-busy' : ''}`}>
        <h1 className="page-title">
          <AuditIcon name="standard" size={25} />
          {t('security.title')}
        </h1>
        <nav className="aw-tabs" aria-label={t('security.title')}>
          {(['start', 'plans', 'history'] as const).map((tab, i) => (
            <button
              key={tab}
              disabled={busy}
              aria-pressed={tab === view || (tab === 'history' && view === 'report')}
              onClick={() => {
                reportRequest.current++;
                setView(tab);
                if (tab === 'plans') void loadPlans();
              }}
            >
              {(en ? ['Start audit', 'Plans', 'Reports'] : ['开始体检', '方案管理', '体检报告'])[i]}
            </button>
          ))}
        </nav>
        {loading ? (
          <div className="loading">
            <div className="spinner" />
          </div>
        ) : view === 'start' ? (
          <>
            <div ref={statusAnchorRef} className="security-run-status-anchor">
              <AuditRunStatus
                phase={runPhase}
                planName={runMeta?.planName}
                hostCount={runMeta?.hostCount}
                elapsedMs={elapsedMs}
                progress={progress}
                error={runError}
                onDismissError={() => setRunError('')}
              />
            </div>
            <AuditStart
              choice={choice}
              onChoose={choosePlan}
              onEdit={setEditor}
              onPlans={() => {
                setView('plans');
                void loadPlans();
              }}
              hosts={hosts}
              groups={groups}
              scope={scope}
              onScope={setScope}
              selected={scope === 'groups' ? selectedGroupIds : selectedHostIds}
              onSelected={scope === 'groups' ? setSelectedGroupIds : setSelectedHostIds}
              count={resolvedTargetHostIds.length}
              busy={busy}
              onAction={(action) => void prepareAction(action)}
              latest={reports[0]}
              onReport={(r) => void openReport(r.id)}
              disabledCount={disabledCount}
            />
          </>
        ) : view === 'plans' ? (
          <AuditPlans
            drafts={drafts}
            releases={releases}
            error={plansError}
            onChoose={choosePlan}
            onEdit={setEditor}
            onPolicy={() => setPolicyModalOpen(true)}
            onRetry={() => void loadPlans()}
          />
        ) : view === 'history' || !currentReport ? (
          <SecurityAuditHistoryTable
            reports={reports}
            onOpenReport={(item) => void openReport(item.id)}
            onExportHtml={(id) => void handleExportHtml(id)}
            onDeleteReport={(item) => {
              setDeleteReportError('');
              setReportToDelete(item);
            }}
          />
        ) : (
          <>
            <div className="security-tabs-bar">
              <button className="aw-link" onClick={() => setView('history')}>
                ← {t('security.tabHistory')}
              </button>
              <div className="aw-actions">
                <button
                  className="btn btn-secondary btn-sm"
                  onClick={() => void handleExportHtml(currentReport.id)}
                >
                  {t('security.exportHtml')}
                </button>
                {currentReport.release_id && currentReport.release_digest ? (
                  <button
                    className="btn btn-primary btn-sm"
                    onClick={() => {
                      setScope('hosts');
                      setSelectedHostIds(currentReport.hosts.map((h) => h.host_id));
                      choosePlan({
                        id: currentReport.release_id!,
                        plan_id: currentReport.playbook_id!,
                        digest: currentReport.release_digest!,
                        name: currentReport.playbook_name!,
                      });
                    }}
                  >
                    {en ? 'Run again' : '再次体检'}
                  </button>
                ) : null}
              </div>
            </div>
            <SecurityAuditReportView
              report={currentReport}
              selectedHostId={selectedHostId}
              findingFilter={findingFilter}
              expandedEvidence={expandedEvidence}
              creatingTemplate={creatingTemplate}
              onSelectHost={setSelectedHostId}
              onFindingFilterChange={setFindingFilter}
              onSetEvidenceOpen={(key, open) => setExpandedEvidence((prev) => ({ ...prev, [key]: open }))}
              onCreateRemediation={(templateId, hostId) => void handleCreateRemediation(templateId, hostId)}
              onOpenTerminal={onOpenTerminal}
            />
          </>
        )}

        {/* 已发布固定版本运行前确认弹窗 */}
        {pendingReleaseRun && (
          <div
            className="modal-overlay"
            onClick={() => {
              if (!scanning) setPendingReleaseRun(null);
            }}
          >
            <section
              className="modal schedule-modal-wide"
              role="dialog"
              aria-modal="true"
              aria-labelledby="security-release-confirm-title"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="modal-header">
                <h2 className="modal-title" id="security-release-confirm-title">
                  {en ? 'Confirm read-only audit' : '确认只读体检'}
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
                <strong>
                  {pendingReleaseRun.name} · {resolvedTargetHostIds.length}
                  {en ? ' hosts' : ' 台主机'}
                </strong>
                <div className="security-confirm-hosts">
                  {hosts
                    .filter((h) => resolvedTargetHostIds.includes(h.id))
                    .map((h) => (
                      <div key={h.id}>
                        {h.name} · {h.ip}:{h.port}
                      </div>
                    ))}
                </div>
                <p className="audit-release-hint">{t('security.readOnlyNotice')}</p>
                <details>
                  <summary>
                    {en ? 'Version details' : '版本详情'} #{pendingReleaseRun.id}
                  </summary>
                  <AuditReleasePanel en={en} release={pendingReleaseRun} />
                </details>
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
          <div
            className="modal-overlay"
            onClick={cancelTrustModal}
          >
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
                  onClick={cancelTrustModal}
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
                        {item.name ? `${item.name} · ` : ''}
                        {item.ip}:{item.port}
                      </div>
                      <code>
                        {item.key_type || 'SSH'} · {item.fingerprint}
                      </code>
                    </div>
                  </label>
                ))}
              </div>
              {mismatchKeys.length > 0 && (
                <div className="schedule-last-error" style={{ marginBottom: '12px' }}>
                  <strong>{t('operations.inspectMismatchTitle')}</strong>
                  {mismatchKeys.map((item) => (
                    <div key={item.host_id}>
                      {item.ip}:{item.port} — {item.error || item.fingerprint}
                    </div>
                  ))}
                </div>
              )}
              <div className="form-actions">
                <button
                  type="button"
                  className="btn btn-secondary"
                  disabled={trustBusy}
                  onClick={cancelTrustModal}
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

        {editor && (
          <AuditPlanDialog
            {...editor}
            hosts={hosts}
            onClose={() => {
              setEditor(null);
              void loadPlans();
            }}
            onReleasesChanged={() => void loadPlans()}
            onUse={choosePlan}
            onReport={(report) => {
              setEditor(null);
              showReport(report);
              void loadPlans();
            }}
          />
        )}
        <AuditPolicyModal
          open={policyModalOpen}
          onClose={() => setPolicyModalOpen(false)}
          onSaved={(p) => {
            setDisabledCount(p.disabled_checks?.length ?? 0);
            toast.success(t('security.policySavedToast'));
          }}
        />
        {schedule && (
          <AuditScheduleDialog
            target={schedule}
            hosts={hosts}
            groups={groups}
            onClose={() => setSchedule(null)}
            onSaved={() => toast.success(en ? 'Audit scheduled' : '定时体检任务已创建')}
          />
        )}
      </div>
    </div>
  );
}
