import React, { useDeferredValue, useEffect, useMemo, useState } from 'react';
import {
  createInitialExecutionState,
  reduceProgressBatch,
  replayExecutionDetails,
  resolveTaskCounts,
  subscribeExecutionProgress,
  type TaskExecutionItem,
} from '../../services/events';
import { executionApi } from '../../services/api';
import type { Execution, ExecutionDetails, ExecutionReport, Progress, TaskCounts } from '../../services/api';
import { useI18n } from '../../i18n';
import DiffViewer from './DiffViewer';
import TerminalLog from './TerminalLog';
import { ExecutionPagination } from './ExecutionPagination';

export interface ExecutionConsoleModalProps {
  isOpen: boolean;
  onClose?: () => void;
  embedded?: boolean;
  executionId?: number | null;
  projectId?: number;
  projectName?: string;
  initialLogText?: string;
  initialStatus?: Execution['status'];
  defaultTab?: TabType;
  defaultExpandHostTasks?: boolean;
  onOpenTerminal?: (assetId: number) => void;
}

type TabType = 'console' | 'diff' | 'hosts';
const hostPageSize = 24;
const diffPageSize = 12;
const taskPageSize = 50;

function HostTaskList({ tasks, defaultExpanded = false }: { tasks: TaskExecutionItem[]; defaultExpanded?: boolean }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(defaultExpanded);
  const [requestedPage, setRequestedPage] = useState(0);
  const pageCount = Math.ceil(tasks.length / taskPageSize);
  const page = Math.max(0, Math.min(requestedPage, pageCount - 1));
  if (!tasks.length) return null;
  return <details open={expanded} style={{ marginTop: 10, fontSize: 12 }} onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>{t('console.hostTasks')} ({tasks.length})</summary>
    {expanded && <>
      <ul style={{ paddingLeft: 20 }}>
        {tasks.slice(page * taskPageSize, (page + 1) * taskPageSize).map(task => <li key={task.id}
          style={{ marginTop: 6, overflowWrap: 'anywhere' }}>
          <strong>{task.task}</strong> · {task.status.toUpperCase()}
          {task.phase === 'compensation' && <> · {t('console.compensation')}</>}
          <small style={{ display: 'block', color: '#64748b' }}>{task.play} · {task.timestamp}</small>
          {task.line && <pre className="execution-task-output">{task.line}</pre>}
          {task.err && <span style={{ color: '#b91c1c' }}>{task.err}</span>}
        </li>)}
      </ul>
      <ExecutionPagination page={page} pageCount={pageCount} onPage={setRequestedPage} />
    </>}
  </details>;
}

export const ExecutionConsoleModal: React.FC<ExecutionConsoleModalProps> = ({
  isOpen,
  onClose,
  embedded = false,
  executionId,
  projectName = 'Playbook Execution',
  initialLogText = '',
  initialStatus = 'running',
  defaultTab = 'console',
  defaultExpandHostTasks = false,
  onOpenTerminal,
}) => {
  const { t } = useI18n();
  const [activeTab, setActiveTab] = useState<TabType>(defaultTab);
  const [isStopping, setIsStopping] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [execStatus, setExecStatus] = useState<Execution['status']>(initialStatus);
  const activeExecution = execStatus === 'running' || execStatus === 'queued';
  const [state, setState] = useState(createInitialExecutionState);
  const [savedLog, setSavedLog] = useState('');
  const [error, setError] = useState('');
  const [failureReason, setFailureReason] = useState('');
  const [logError, setLogError] = useState('');
  const [detailsError, setDetailsError] = useState('');
  const [recordedDetails, setRecordedDetails] = useState<ExecutionDetails | null>(null);
  const [detailsLoaded, setDetailsLoaded] = useState(false);
  const [executionRecord, setExecutionRecord] = useState<Execution | null>(null);
  const [durationSeconds, setDurationSeconds] = useState(0);
  const [hostSearch, setHostSearch] = useState('');
  const deferredHostSearch = useDeferredValue(hostSearch);
  const [requestedHostPage, setRequestedHostPage] = useState(0);
  const [requestedDiffPage, setRequestedDiffPage] = useState(0);

  // 重置与初始化状态
  useEffect(() => {
    if (isOpen) {
      setExecStatus(initialStatus);
      setState(createInitialExecutionState());
      setActiveTab(defaultTab);
      setSavedLog('');
      setError('');
      setFailureReason('');
      setLogError('');
      setDetailsError('');
      setRecordedDetails(null);
      setDetailsLoaded(false);
      setExecutionRecord(null);
      setDurationSeconds(0);
      setIsStopping(false);
      setHostSearch('');
      setRequestedHostPage(0);
      setRequestedDiffPage(0);
    }
  }, [isOpen, executionId]);

  // 运行计时器
  useEffect(() => {
    if (!isOpen || execStatus !== 'running') return;
    const timer = setInterval(() => {
      setDurationSeconds((s) => s + 1);
    }, 1000);
    return () => clearInterval(timer);
  }, [isOpen, execStatus]);

  useEffect(() => {
    if (!isOpen || !executionId || !activeExecution) return;
    let pending: Progress[] = [];
    let timer: ReturnType<typeof setTimeout> | undefined;
    function flush() {
      clearTimeout(timer);
      timer = undefined;
      const events = pending;
      pending = [];
      if (events.length) setState(previous => reduceProgressBatch(previous, events));
    }
    const unsubscribe = subscribeExecutionProgress(executionId, event => {
      pending.push(event);
      if (event.type === 'execution_success' || event.type === 'execution_failed' || event.type === 'execution_stopped') {
        flush();
        if (event.type === 'execution_failed') setFailureReason(event.err ?? '');
        setExecStatus(event.type === 'execution_success' ? 'success' : event.type === 'execution_failed' ? 'failed' : 'stopped');
      } else {
        timer ??= setTimeout(flush, 50);
      }
    });
    return () => { clearTimeout(timer); unsubscribe(); };
  }, [isOpen, executionId, activeExecution]);

  // Poll persisted status too, covering runs that finish before the window subscribes.
  useEffect(() => {
    if (!isOpen || !executionId || !activeExecution) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function poll() {
      try {
        const execution = await executionApi.get(executionId!);
        if (active && execution && execution.status !== execStatus) {
          setExecStatus(execution.status);
          return;
        }
      } catch {
        // Retry transient bridge errors while the console is open.
      }
      if (active) timer = setTimeout(poll, 1000);
    }
    poll();
    return () => { active = false; clearTimeout(timer); };
  }, [isOpen, executionId, execStatus]);

  useEffect(() => {
    if (!isOpen || !executionId || activeExecution) return;
    let active = true;
    executionApi.readLog(executionId).then(text => {
      if (active) setSavedLog(text);
    }).catch(err => {
      if (active) setLogError(String(err));
    });
    executionApi.readDetails(executionId).then(result => {
      if (active) setRecordedDetails(result);
    }).catch(err => {
      if (active) setDetailsError(String(err));
    }).finally(() => {
      if (active) setDetailsLoaded(true);
    });
    executionApi.get(executionId).then(record => {
      if (!active) return;
      setExecutionRecord(record);
      try {
        const summary = record?.summary ? JSON.parse(record.summary) : {};
        if (typeof summary.failure_reason === 'string') setFailureReason(summary.failure_reason);
      } catch { /* Some older records only have a log. */ }
    }).catch(() => {});
    return () => { active = false; };
  }, [isOpen, executionId, execStatus]);

  useEffect(() => {
    if (!activeExecution) setIsStopping(false);
  }, [activeExecution]);

  const handleStop = async () => {
    if (!executionId || isStopping) return;
    setIsStopping(true);
    setError('');
    try {
      await executionApi.stop(executionId);
    } catch (err) {
      setError(String(err));
      setIsStopping(false);
    }
  };

  async function exportReport() {
    if (!executionId) return;
    setExporting(true);
    setError('');
    try { await executionApi.exportReport(executionId); }
    catch (error) { setError(String(error)); }
    finally { setExporting(false); }
  }

  const replay = useMemo(() => recordedDetails && replayExecutionDetails(recordedDetails.events || []), [recordedDetails]);
  const displayedState = replay && (!recordedDetails?.truncated || initialStatus !== 'running' || state.tasks.length === 0) ? replay : state;
  const savedSummary = useMemo((): (Partial<TaskCounts> & { result?: ExecutionReport }) | undefined => {
    try {
      return executionRecord?.summary ? JSON.parse(executionRecord.summary) : undefined;
    } catch {
      return undefined;
    }
  }, [executionRecord]);
  const reportSummary = recordedDetails?.report ?? savedSummary?.result;
  const tasksByHost = useMemo(() => {
    if (activeTab !== 'hosts') return new Map<string, typeof displayedState.tasks>();
    const grouped = new Map<string, typeof displayedState.tasks>();
    for (const task of displayedState.tasks) {
      const list = grouped.get(task.hostKey) || [];
      list.push(task);
      grouped.set(task.hostKey, list);
    }
    return grouped;
  }, [activeTab, displayedState.tasks]);
  const hostList = useMemo(() => Object.values(displayedState.hosts), [displayedState.hosts]);
  const search = deferredHostSearch.trim().toLowerCase();
  const matchingHosts = useMemo(() => search
    ? hostList.filter(host => host.host.toLowerCase().includes(search) || host.address.toLowerCase().includes(search))
    : hostList, [hostList, search]);
  const hostPageCount = Math.max(1, Math.ceil(matchingHosts.length / hostPageSize));
  const hostPage = Math.min(requestedHostPage, hostPageCount - 1);
  const diffPageCount = Math.max(1, Math.ceil(displayedState.diffs.length / diffPageSize));
  const diffPage = Math.min(requestedDiffPage, diffPageCount - 1);

  if (!isOpen) return null;

  const reportTasks = recordedDetails?.report?.tasks ?? savedSummary?.result?.tasks;
  const stats = resolveTaskCounts(displayedState.stats, reportTasks, savedSummary);
  const totalSteps = stats.ok + stats.changed + stats.failed + stats.skipped + stats.stopped;
  const compensationSteps = stats.compensation_ok + stats.compensation_failed + stats.compensation_skipped + stats.compensation_stopped;
  const recordedSeconds = executionRecord?.ended_at && (Date.parse(executionRecord.ended_at) - Date.parse(executionRecord.started_at)) / 1000;
  const seconds = typeof recordedSeconds === 'number' && Number.isFinite(recordedSeconds) ? Math.max(0, Math.floor(recordedSeconds)) : durationSeconds;
  const formattedDuration = `${Math.floor(seconds / 60)}m ${seconds % 60}s`;
  const handledFailures = execStatus === 'success' && stats.failed > 0;
  const failureEventsLabel = t(handledFailures ? 'operations.handledFailures' : 'operations.failedEvents');
  const failureEventsHint = t(handledFailures ? 'operations.handledFailuresHint' : 'operations.failedEventsHint');
  const failureEventsColor = handledFailures ? '#92400e' : stats.failed > 0 ? '#b91c1c' : '#475569';
  const failureEventsBackground = handledFailures ? '#fef3c7' : stats.failed > 0 ? '#fee2e2' : '#f1f5f9';

  const review = (
      <div
        className={embedded ? "execution-review-embedded" : undefined}
        style={{
          width: '100%',
          maxWidth: embedded ? undefined : '1000px',
          maxHeight: embedded ? undefined : '90vh',
          background: '#ffffff',
          borderRadius: '12px',
          boxShadow: embedded ? undefined : '0 20px 25px -5px rgba(0, 0, 0, 0.2), 0 10px 10px -5px rgba(0, 0, 0, 0.04)',
          display: 'flex',
          flexDirection: 'column',
          overflow: 'hidden',
          border: '1px solid #e2e8f0',
        }}
      >
        {/* 顶部标题、执行统计摘要与状态栏 */}
        <div className="execution-header-bar">
          <div className="execution-header-title">
            <div
              style={{
                width: '10px',
                height: '10px',
                borderRadius: '50%',
                flexShrink: 0,
                background:
                  execStatus === 'running'
                    ? '#2563eb'
                    : execStatus === 'success'
                    ? '#10b981'
                    : execStatus === 'failed'
                    ? '#ef4444'
                    : '#94a3b8',
                boxShadow: execStatus === 'running' ? '0 0 8px #3b82f6' : 'none',
              }}
            />
            <div style={{ minWidth: 0 }}>
              <h2 style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: 0, overflowWrap: 'anywhere' }}>
                {projectName}
              </h2>
              <div style={{ fontSize: '12px', color: '#64748b', marginTop: '2px' }}>
                {executionId ? `${t('console.runId')}: #${executionId}` : t('console.replay')}{' '}
                {execStatus === 'running' && ` • ${t('console.duration')}: ${formattedDuration}`}
              </div>
            </div>
          </div>

          <div className="execution-header-summary">
            {reportSummary && (
              <div className="execution-host-recap">
                {t('operations.hostRecap', {
                  total: reportSummary.total_servers,
                  ok: reportSummary.success_servers,
                  failed: reportSummary.failed_servers,
                  unreachable: reportSummary.unreachable_servers,
                  stopped: reportSummary.stopped_servers ?? 0,
                })}
              </div>
            )}
            <div className="execution-stats-row">
              <span style={{ color: '#059669', background: '#ecfdf5', padding: '3px 8px', borderRadius: '6px', fontWeight: 600, fontSize: '12px' }}>
                OK: {stats.ok}
              </span>
              <span style={{ color: '#d97706', background: '#fef3c7', padding: '3px 8px', borderRadius: '6px', fontWeight: 600, fontSize: '12px' }}>
                Changed: {stats.changed}
              </span>
              <span title={failureEventsHint} style={{ color: failureEventsColor, background: failureEventsBackground, padding: '3px 8px', borderRadius: '6px', fontWeight: 600, fontSize: '12px' }}>
                {failureEventsLabel}: {stats.failed}
              </span>
              <span style={{ color: '#64748b', fontSize: '12px' }}>
                {t('console.taskTotals', { total: totalSteps, skipped: stats.skipped, stopped: stats.stopped })}
              </span>
              {compensationSteps > 0 && <span style={{ color: '#64748b', fontSize: '12px' }}>
                {t('console.compensationOutcomes', {
                  ok: stats.compensation_ok, failed: stats.compensation_failed,
                  skipped: stats.compensation_skipped, stopped: stats.compensation_stopped,
                })}
              </span>}
              {state.currentTask && execStatus === 'running' && (
                <span className="execution-current-task">
                  {t('console.currentTask')}: {state.currentTask}
                </span>
              )}
            </div>
          </div>

          <div className="execution-header-actions">
            {/* 状态胶囊 */}
            <span
              style={{
                fontSize: '12px',
                fontWeight: 600,
                padding: '4px 12px',
                borderRadius: '12px',
                background:
                  execStatus === 'running'
                    ? '#eff6ff'
                    : execStatus === 'success'
                    ? '#ecfdf5'
                    : execStatus === 'failed'
                    ? '#fef2f2'
                    : '#f1f5f9',
                color:
                  execStatus === 'running'
                    ? '#2563eb'
                    : execStatus === 'success'
                    ? '#059669'
                    : execStatus === 'failed'
                    ? '#dc2626'
                    : '#475569',
              }}
            >
              {execStatus === 'running'
                ? t('console.running')
                : execStatus === 'success'
                ? t('console.success')
                : execStatus === 'failed'
                ? t('console.failed')
                : execStatus === 'queued' ? t('history.queued') : execStatus === 'interrupted' ? t('history.interrupted') : t('console.stopped')}
            </span>

            {/* 终止按钮 */}
            {activeExecution && (
              <button
                onClick={handleStop}
                disabled={isStopping}
                style={{
                  padding: '5px 12px',
                  borderRadius: '6px',
                  background: '#ef4444',
                  color: '#ffffff',
                  border: 'none',
                  fontSize: '12px',
                  fontWeight: 600,
                  cursor: isStopping ? 'not-allowed' : 'pointer',
                }}
              >
                {isStopping ? t('console.stopping') : t('console.stopBtn')}
              </button>
            )}

            {executionRecord?.ended_at && <button type="button" className="btn btn-secondary btn-sm"
              disabled={exporting} onClick={() => void exportReport()}>{t('operations.report')}</button>}
            {!embedded && onClose && <button
              onClick={onClose}
              aria-label={t('projects.close')}
              style={{
                padding: '4px 8px',
                background: 'transparent',
                border: 'none',
                color: '#94a3b8',
                fontSize: '18px',
                cursor: 'pointer',
                borderRadius: '6px',
              }}
            >
              ✕
            </button>}
          </div>
        </div>

        {/* 标签栏导航 (药丸形 Segmented Pills) */}
        <div
          style={{
            display: 'flex',
            padding: '10px 24px',
            background: '#ffffff',
            borderBottom: '1px solid #f1f5f9',
            gap: '8px',
          }}
        >
          <div
            style={{
              display: 'inline-flex',
              padding: '3px',
              background: '#f1f5f9',
              borderRadius: '8px',
              gap: '2px',
            }}
          >
            <button
              onClick={() => setActiveTab('console')}
              style={{
                padding: '6px 14px',
                fontSize: '12px',
                fontWeight: activeTab === 'console' ? 600 : 500,
                border: 'none',
                borderRadius: '6px',
                background: activeTab === 'console' ? '#ffffff' : 'transparent',
                cursor: 'pointer',
                color: activeTab === 'console' ? '#2563eb' : '#64748b',
                boxShadow: activeTab === 'console' ? '0 1px 2px rgba(0,0,0,0.05)' : 'none',
              }}
            >
              {t('console.tabConsole')}
            </button>

            <button
              onClick={() => setActiveTab('diff')}
              style={{
                padding: '6px 14px',
                fontSize: '12px',
                fontWeight: activeTab === 'diff' ? 600 : 500,
                border: 'none',
                borderRadius: '6px',
                background: activeTab === 'diff' ? '#ffffff' : 'transparent',
                cursor: 'pointer',
                color: activeTab === 'diff' ? '#2563eb' : '#64748b',
                boxShadow: activeTab === 'diff' ? '0 1px 2px rgba(0,0,0,0.05)' : 'none',
                display: 'flex',
                alignItems: 'center',
                gap: '6px',
              }}
            >
              {t('console.tabDiff')}
              {displayedState.diffs.length > 0 && (
                <span
                  style={{
                    fontSize: '10px',
                    padding: '1px 5px',
                    borderRadius: '8px',
                    background: '#fef3c7',
                    color: '#b45309',
                    fontWeight: 700,
                  }}
                >
                  {displayedState.diffs.length}
                </span>
              )}
            </button>

            <button
              onClick={() => setActiveTab('hosts')}
              style={{
                padding: '6px 14px',
                fontSize: '12px',
                fontWeight: activeTab === 'hosts' ? 600 : 500,
                border: 'none',
                borderRadius: '6px',
                background: activeTab === 'hosts' ? '#ffffff' : 'transparent',
                cursor: 'pointer',
                color: activeTab === 'hosts' ? '#2563eb' : '#64748b',
                boxShadow: activeTab === 'hosts' ? '0 1px 2px rgba(0,0,0,0.05)' : 'none',
              }}
            >
              {t('console.tabHosts', { count: hostList.length })}
            </button>
          </div>
        </div>

        {/* 内容展示区 */}
        <div style={{ flex: 1, padding: '16px', overflowY: 'auto', background: '#f8fafc' }}>
          {(error || logError) && <p role="alert" style={{ color: '#b91c1c' }}>{error || logError}</p>}
          {execStatus === 'failed' && failureReason && <p role="alert"
            style={{ color: '#b91c1c', overflowWrap: 'anywhere' }}>
            {t('console.failureReason', { reason: failureReason })}
          </p>}
          {execStatus === 'interrupted' && <p role="status">{t('console.interrupted')}</p>}
          {recordedDetails?.partial && recordedDetails.saved_at && <p role="status">
            {t('console.checkpoint', { time: new Date(recordedDetails.saved_at).toLocaleString() })}
          </p>}
          {activeTab !== 'console' && !activeExecution && <>
            {!detailsLoaded && <p role="status">{t('common.loading')}</p>}
            {detailsError && <p role="alert">{t('console.detailsError')} {detailsError}</p>}
            {detailsLoaded && !detailsError && !recordedDetails && !hostList.length && <p>{t(execStatus === 'interrupted' ? 'console.checkpointUnavailable' : 'console.detailsUnavailable')}</p>}
            {recordedDetails?.truncated && <p role="status">{t('console.detailsTruncated')}</p>}
          </>}
          {activeTab === 'console' && (
            <TerminalLog
              logs={savedLog ? [] : state.logs}
              rawText={savedLog || initialLogText}
              maxHeight="520px"
            />
          )}

          {activeTab === 'diff' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
              <ExecutionPagination page={diffPage} pageCount={diffPageCount} onPage={setRequestedDiffPage} />
              {displayedState.diffs.length === 0 ? (
                <div
                  style={{
                    padding: '40px 20px',
                    textAlign: 'center',
                    color: '#64748b',
                    background: '#ffffff',
                    borderRadius: '8px',
                    border: '1px solid #e2e8f0',
                  }}
                >
                  <div style={{ fontSize: '24px', marginBottom: '8px' }}>📑</div>
                  <div style={{ fontWeight: 600 }}>{t('console.noDiff')}</div>
                  <div style={{ fontSize: '12px', color: '#94a3b8', marginTop: '4px' }}>
                    {t('console.noDiffDesc')}
                  </div>
                </div>
              ) : (
                displayedState.diffs.slice(diffPage * diffPageSize, (diffPage + 1) * diffPageSize).map((d) => (
                  <DiffViewer
                    key={d.id}
                    diff={d.diff}
                    task={d.task}
                    host={d.host}
                  />
                ))
              )}
            </div>
          )}

          {activeTab === 'hosts' && <>
            {hostList.length > 0 && <div className="execution-host-toolbar">
              <input type="search" className="form-input" aria-label={t('console.searchHosts')}
                placeholder={t('console.searchHosts')} value={hostSearch}
                onChange={event => { setHostSearch(event.target.value); setRequestedHostPage(0); }} />
              <ExecutionPagination page={hostPage} pageCount={hostPageCount} onPage={setRequestedHostPage} />
            </div>}
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 280px), 1fr))',
                alignItems: 'start',
                gap: '14px',
              }}
            >
              {matchingHosts.length === 0 ? (
                <div style={{ color: '#64748b', gridColumn: '1/-1', textAlign: 'center', padding: '30px' }}>
                  {t(hostList.length ? 'console.noMatchingHosts' : 'console.noHostRecords')}
                </div>
              ) : (
                matchingHosts.slice(hostPage * hostPageSize, (hostPage + 1) * hostPageSize).map((h) => {
                  const isHostFailed = h.status === 'failed';
                  const isHostRunning = h.status === 'running';
                  const isHostStopped = h.status === 'stopped';
                  return (
                    <div
                      key={h.key}
                      style={{
                        background: '#ffffff',
                        border: '1px solid #e2e8f0',
                        borderRadius: '8px',
                        padding: '14px',
                        boxShadow: '0 1px 3px rgba(0,0,0,0.05)',
                      }}
                    >
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                        <div style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                          <span style={{ fontWeight: 700, color: '#1e293b' }}>{h.host}</span>
                          {h.address !== h.host && <small style={{ display: 'block', color: '#64748b' }}>{h.address}</small>}
                        </div>
                        <span
                          style={{
                            fontSize: '11px',
                            fontWeight: 600,
                            padding: '2px 8px',
                            borderRadius: '4px',
                            background: isHostFailed ? '#fee2e2' : isHostRunning ? '#e0f2fe' : isHostStopped ? '#f1f5f9' : '#dcfce7',
                            color: isHostFailed ? '#b91c1c' : isHostRunning ? '#0284c7' : isHostStopped ? '#475569' : '#15803d',
                          }}
                        >
                          {execStatus === 'interrupted' && isHostRunning ? t('history.interrupted') : isHostStopped ? t('history.stopped') : h.status.toUpperCase()}
                        </span>
                      </div>

                      <div style={{ display: 'flex', gap: '10px', marginTop: '10px', fontSize: '12px' }}>
                        <span style={{ color: '#16a34a' }}>OK: {h.okCount}</span>
                        <span style={{ color: '#d97706' }}>Changed: {h.changedCount}</span>
                        <span style={{ color: h.failedCount ? failureEventsColor : '#64748b' }} title={failureEventsHint}>
                          {h.failedCount ? failureEventsLabel : t('operations.failedEvents')}: {h.failedCount}
                        </span>
                      </div>

                      {h.currentTask && (
                        <div
                          style={{
                            marginTop: '8px',
                            fontSize: '11px',
                            color: '#64748b',
                            background: '#f8fafc',
                            padding: '4px 8px',
                            borderRadius: '4px',
                          }}
                        >
                          {t('console.currentHostTask')}: {h.currentTask}
                        </div>
                      )}
                      {h.error && <p style={{ color: '#b91c1c', overflowWrap: 'anywhere', fontSize: 12 }}>{h.error}</p>}
                      {h.note && <p style={{ color: '#475569', overflowWrap: 'anywhere', fontSize: 12 }}>{h.note}</p>}
                      {isHostFailed && h.assetId && onOpenTerminal && <button type="button" className="btn btn-secondary btn-sm"
                        style={{ marginTop: 10 }} onClick={() => onOpenTerminal(h.assetId!)}>{t('inventory.terminal')}</button>}
                      <HostTaskList tasks={tasksByHost.get(h.key) ?? []} defaultExpanded={defaultExpandHostTasks} />
                    </div>
                  );
                })
              )}
            </div>
          </>}
        </div>
      </div>
  );

  if (embedded) return review;
  return (
    <div
      style={{
        position: 'fixed',
        top: 0,
        left: 0,
        right: 0,
        bottom: 0,
        backgroundColor: 'rgba(15, 23, 42, 0.65)',
        backdropFilter: 'blur(4px)',
        zIndex: 9999,
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: '24px',
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget && !activeExecution) {
          onClose?.();
        }
      }}
    >
      {review}
    </div>
  );
};

export default ExecutionConsoleModal;
