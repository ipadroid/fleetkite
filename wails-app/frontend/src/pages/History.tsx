import { useState, useEffect, useRef } from 'react';
import { useI18n } from '../i18n';
import { api, type Execution, type ExecutionHistoryPage } from '../services/api';
import { useToast } from '../components/common/Toast';
import { ExecutionConsoleModal } from '../components/Execution/ExecutionConsoleModal';
import { ExecutionPagination } from '../components/Execution/ExecutionPagination';
import type { TerminalHost } from './TerminalWorkspace';
import '../App.css';

interface ParsedSummary {
  ok?: number;
  changed?: number;
  failed?: number;
  unreachable?: number;
}

export interface HistoryDestination {
  executionId: number;
  nonce: number;
}

export function History({ onOpenTerminal, destination }: {
  onOpenTerminal: (host: TerminalHost) => void;
  destination?: HistoryDestination;
}) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const [projectMap, setProjectMap] = useState<Record<number, string>>({});
  const [query, setQuery] = useState({ projectId: -1, filter: 'all', page: 0, revision: 0 });
  const [result, setResult] = useState<{ query: typeof query; data?: ExecutionHistoryPage; error?: string }>();
  const [selectedExecution, setSelectedExecution] = useState<Execution | null>(null);
  const tableToolbar = useRef<HTMLDivElement>(null);
  const { projectId, filter, revision } = query;

  useEffect(() => {
    let active = true;
    api.projects.list().then(projects => {
      if (active) setProjectMap(Object.fromEntries((projects ?? []).map(project => [project.id, project.name])));
    }).catch(() => {
      if (active) showToast(t('history.projectsLoadFailed'), 'error');
    });
    return () => { active = false; };
  }, [revision]);

  useEffect(() => {
    let active = true;
    api.executions.history(query.projectId, query.filter === 'all' ? '' : query.filter, query.page).then(data => {
      if (active) setResult({ query, data });
    }).catch(error => {
      if (active) setResult({ query, error: String(error) });
    });
    return () => { active = false; };
  }, [query]);

  useEffect(() => {
    if (!destination?.executionId) return;
    let active = true;
    api.executions.getExecution(destination.executionId).then(exec => {
      if (active && exec) setSelectedExecution(exec);
    }).catch(() => {});
    return () => { active = false; };
  }, [destination]);

  const loadData = () => setQuery(current => ({ ...current, revision: current.revision + 1 }));
  const loading = result?.query !== query;
  const data = result?.query === query ? result?.data : undefined;
  const statusCounts = result?.query.projectId === projectId ? result.data?.status_counts ?? {} : {};
  const total = Object.values(statusCounts).reduce((sum, count) => sum + count, 0);
  const success = statusCounts.success ?? 0;
  const failed = statusCounts.failed ?? 0;
  const matching = filter === 'all' ? total : statusCounts[filter] ?? 0;
  const page = data?.page ?? 0;
  const pageSize = data?.page_size ?? 50;
  const pageCount = Math.max(1, Math.ceil(matching / pageSize));
  const executions = data?.records ?? [];

  const handlePage = (next: number) => {
    if (loading) return;
    setQuery(current => ({ ...current, page: next }));
    tableToolbar.current?.scrollIntoView({ block: 'start' });
  };

  const handleStop = async (executionID: number) => {
    try {
      await api.executions.stop(executionID);
      showToast(`已请求停止执行 #${executionID}`, 'info');
      loadData();
    } catch (err: any) {
      showToast('停止执行失败: ' + (err?.message || err), 'error');
    }
  };

  const openAssetTerminal = async (assetId: number) => {
    try {
      const host = await api.inventory.getHost(assetId);
      onOpenTerminal(host);
    } catch (error) {
      showToast(t('terminal.startFailed', { error: String(error) }), 'error');
    }
  };

  const parseSummary = (summaryStr: string): ParsedSummary => {
    if (!summaryStr) return {};
    try {
      return JSON.parse(summaryStr);
    } catch {
      return {};
    }
  };

  const formatDuration = (startedAt: string, endedAt?: string): string => {
    if (!startedAt) return '--';
    const start = new Date(startedAt).getTime();
    const end = endedAt ? new Date(endedAt).getTime() : Date.now();
    const diffSec = Math.max(0, Math.floor((end - start) / 1000));
    if (diffSec < 60) return `${diffSec}s`;
    const min = Math.floor(diffSec / 60);
    const sec = diffSec % 60;
    return `${min}m ${sec}s`;
  };

  const formatTime = (timeStr: string): string => {
    if (!timeStr) return '--';
    try {
      const d = new Date(timeStr);
      return d.toLocaleString();
    } catch {
      return timeStr;
    }
  };

  const getTriggerSourceBadge = (execution: Execution) => {
    const source = execution.trigger_source || (execution.project_id === 0 ? 'adhoc' : 'manual');
    switch (source) {
      case 'schedule': {
        const label = execution.scheduled_task_name
          ? t('history.sourceSchedule', { name: execution.scheduled_task_name })
          : t('history.sourceScheduleUnnamed');
        return <span className="badge badge-info">{label}</span>;
      }
      case 'webhook':
        return <span className="badge badge-warning">{t('history.sourceWebhook')}</span>;
      case 'adhoc':
        return <span className="badge badge-secondary">{t('history.sourceAdhoc')}</span>;
      default:
        return <span className="badge badge-secondary">{t('history.sourceManual')}</span>;
    }
  };

  const getStatusBadge = (status: string) => {
    switch (status) {
      case 'success':
        return <span className="badge badge-success">✓ {t('history.success')}</span>;
      case 'failed':
        return <span className="badge badge-danger">✗ {t('history.failed')}</span>;
      case 'queued':
        return <span className="badge badge-secondary">{t('history.queued')}</span>;
      case 'running':
        return <span className="badge badge-info">◐ {t('history.running')}</span>;
      case 'interrupted':
        return <span className="badge badge-warning">{t('history.interrupted')}</span>;
      case 'stopped':
        return <span className="badge badge-warning">⊘ {t('history.stopped')}</span>;
      default:
        return <span className="badge badge-secondary">{status}</span>;
    }
  };

  return (
    <div className="main-content">
      <div className="page-container">
        <div className="page-header">
          <div>
            <h1 className="page-title">{t('history.title')}</h1>
            <p className="page-subtitle">{t('history.subtitle')}</p>
          </div>
          <button className="btn btn-secondary" onClick={loadData} disabled={loading}>
            🔄 {t('history.refresh')}
          </button>
        </div>

        {/* 顶部指标概览卡片群 (与项目看板保持高度统一的现代纯白卡片群) */}
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, 1fr)', gap: '16px', marginBottom: '24px' }}>
          {/* 指标卡 1: 总执行次数 */}
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '18px 20px',
              border: '1px solid #eef2f6',
              boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ fontSize: '13px', color: '#64748b', fontWeight: 500 }}>{t('history.metricTotal')}</div>
                <div style={{ fontSize: '28px', fontWeight: 700, color: '#0f172a', margin: '4px 0' }}>
                  {total}
                </div>
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: '4px', fontSize: '11px', color: '#475569', background: '#f1f5f9', padding: '2px 6px', borderRadius: '4px', fontWeight: 600 }}>
                  <span>{t('history.metricAuditLog')}</span>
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
                📜
              </div>
            </div>
          </div>

          {/* 指标卡 2: 成功执行 */}
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '18px 20px',
              border: '1px solid #eef2f6',
              boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ fontSize: '13px', color: '#64748b', fontWeight: 500 }}>{t('history.metricSuccess')}</div>
                <div style={{ fontSize: '28px', fontWeight: 700, color: '#059669', margin: '4px 0' }}>
                  {success}
                </div>
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: '4px', fontSize: '11px', color: '#059669', background: '#ecfdf5', padding: '2px 6px', borderRadius: '4px', fontWeight: 600 }}>
                  <span>↑ {total > 0 ? ((success / total) * 100).toFixed(0) : 0}% {t('history.metricSuccessRate')}</span>
                </div>
              </div>
              <div
                style={{
                  width: '36px',
                  height: '36px',
                  borderRadius: '50%',
                  background: '#ecfdf5',
                  color: '#059669',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '16px',
                }}
              >
                ✓
              </div>
            </div>
          </div>

          {/* 指标卡 3: 异常失败 */}
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '18px 20px',
              border: '1px solid #eef2f6',
              boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ fontSize: '13px', color: '#64748b', fontWeight: 500 }}>{t('history.metricFailed')}</div>
                <div style={{ fontSize: '28px', fontWeight: 700, color: failed > 0 ? '#dc2626' : '#64748b', margin: '4px 0' }}>
                  {failed}
                </div>
                <div
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: '4px',
                    fontSize: '11px',
                    color: failed > 0 ? '#b91c1c' : '#64748b',
                    background: failed > 0 ? '#fee2e2' : '#f1f5f9',
                    padding: '2px 6px',
                    borderRadius: '4px',
                    fontWeight: 600,
                  }}
                >
                  <span>{failed > 0 ? t('history.metricFailedDesc') : t('history.metricZeroError')}</span>
                </div>
              </div>
              <div
                style={{
                  width: '36px',
                  height: '36px',
                  borderRadius: '50%',
                  background: failed > 0 ? '#fee2e2' : '#f8fafc',
                  color: failed > 0 ? '#dc2626' : '#94a3b8',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '16px',
                }}
              >
                ✕
              </div>
            </div>
          </div>

          {/* 指标卡 4: 正在运行 / 活跃 */}
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '18px 20px',
              border: '1px solid #eef2f6',
              boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div>
                <div style={{ fontSize: '13px', color: '#64748b', fontWeight: 500 }}>{t('history.metricRunning')}</div>
                <div style={{ fontSize: '28px', fontWeight: 700, color: '#0284c7', margin: '4px 0' }}>
                  {(statusCounts.running ?? 0)}
                </div>
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: '4px', fontSize: '11px', color: '#0369a1', background: '#e0f2fe', padding: '2px 6px', borderRadius: '4px', fontWeight: 600 }}>
                  <span>{t('history.metricRunningDesc')}</span>
                </div>
              </div>
              <div
                style={{
                  width: '36px',
                  height: '36px',
                  borderRadius: '50%',
                  background: '#f0f9ff',
                  color: '#0284c7',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '16px',
                }}
              >
                ⚡
              </div>
            </div>
          </div>
        </div>

        {/* 现代卡片容器：分段药丸过滤与表格 */}
        <div className="card" style={{ padding: '0', overflow: 'hidden', border: '1px solid #eef2f6', borderRadius: '14px' }}>
          {/* 顶部分段药丸过滤器 (Segmented Filter Pills) */}
          <div className="history-table-toolbar" ref={tableToolbar}>
            <div
              className="history-status-filters"
              style={{
                padding: '3px',
                background: '#f1f5f9',
                borderRadius: '10px',
                gap: '2px',
              }}
            >
              {[
                { key: 'all', label: t('history.all'), count: total },
                { key: 'success', label: `✓ ${t('history.success')}`, count: success },
                { key: 'failed', label: `✗ ${t('history.failed')}`, count: failed },
                { key: 'queued', label: t('history.queued'), count: (statusCounts.queued ?? 0) },
                { key: 'running', label: `◐ ${t('history.running')}`, count: (statusCounts.running ?? 0) },
                { key: 'interrupted', label: t('history.interrupted'), count: (statusCounts.interrupted ?? 0) },
                { key: 'stopped', label: `⊘ ${t('history.stopped')}`, count: (statusCounts.stopped ?? 0) },
              ].map((tab) => {
                const isActive = filter === tab.key;
                return (
                  <button
                    key={tab.key}
                    aria-pressed={isActive}
                    onClick={() => setQuery(current => ({ ...current, filter: tab.key, page: 0 }))}
                    style={{
                      padding: '7px 14px',
                      borderRadius: '8px',
                      border: 'none',
                      background: isActive ? '#ffffff' : 'transparent',
                      color: isActive ? '#2563eb' : '#64748b',
                      fontWeight: isActive ? 600 : 500,
                      fontSize: '13px',
                      cursor: 'pointer',
                      boxShadow: isActive ? '0 1px 3px rgba(0,0,0,0.06)' : 'none',
                      transition: 'all 0.15s ease',
                      display: 'flex',
                      alignItems: 'center',
                      gap: '6px',
                    }}
                  >
                    <span>{tab.label}</span>
                    <span
                      style={{
                        padding: '1px 6px',
                        borderRadius: '10px',
                        background: isActive ? '#eff6ff' : '#e2e8f0',
                        color: isActive ? '#2563eb' : '#64748b',
                        fontSize: '11px',
                        fontWeight: 600,
                      }}
                    >
                      {tab.count}
                    </span>
                  </button>
                );
              })}
            </div>

            <div className="history-project-control">
              <select className="form-input history-project-filter" aria-label={t('history.projectFilter')}
                value={projectId} onChange={event => {
                  const nextProjectId = Number(event.target.value);
                  setQuery(current => ({ ...current, projectId: nextProjectId, page: 0 }));
                }}>
                <option value={-1}>{t('history.allProjects')}</option>
                {Object.entries(projectMap).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
              </select>
            </div>
          </div>

          {/* 表格内容区域 */}
          <div style={{ padding: '0' }}>
            {loading ? (
              <div className="loading" style={{ padding: '40px 0' }}>
                <div className="spinner"></div>
              </div>
            ) : result?.error ? (
              <div className="empty-state" role="alert">{t('history.loadFailed', { error: result.error })}</div>
            ) : executions.length === 0 ? (
              <div className="empty-state" style={{ padding: '60px 20px' }}>
                <div className="empty-icon">📋</div>
                <div className="empty-title">{t('history.noHistory')}</div>
                <div className="empty-description">
                  {filter === 'all' && projectId === -1 ? t('history.noHistoryDesc') : t('history.noMatches')}
                </div>
              </div>
            ) : (
              <div className="table-container" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th style={{ paddingLeft: '24px' }}>{t('history.colId')}</th>
                      <th>{t('history.project')}</th>
                      <th>{t('history.triggerSource')}</th>
                      <th>{t('history.colStatus')}</th>
                      <th>{t('history.started')}</th>
                      <th>{t('history.colDuration')}</th>
                      <th>{t('history.colSummary')}</th>
                      <th style={{ textAlign: 'right', paddingRight: '24px' }}>{t('history.colActions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {executions.map((execution) => {
                      const summary = parseSummary(execution.summary);
                      const handledFailures = execution.status === 'success' && (summary.failed ?? 0) > 0;
                      const failureBadge = handledFailures ? 'badge-warning' : summary.failed ? 'badge-danger' : 'badge-secondary';
                      const projectName = execution.project_id === 0 ? t('operations.adhoc') : projectMap[execution.project_id] || `${t('history.project')} #${execution.project_id}`;

                      return (
                        <tr key={execution.id}>
                          <td style={{ paddingLeft: '24px', fontFamily: 'monospace', color: '#64748b', fontSize: '13px' }}>
                            #{execution.id}
                          </td>
                          <td>
                            <div style={{ fontWeight: 600, color: '#1e293b', fontSize: '14px' }}>{projectName}</div>
                            {execution.project_id !== 0 && (
                              <div style={{ fontSize: '11px', color: '#94a3b8' }}>{t('projects.projectId')}: #{execution.project_id}</div>
                            )}
                          </td>
                          <td>{getTriggerSourceBadge(execution)}</td>
                          <td>{getStatusBadge(execution.status)}</td>
                          <td style={{ color: '#475569', fontSize: '13px' }}>{formatTime(execution.started_at)}</td>
                          <td style={{ fontFamily: 'monospace', fontSize: '13px', color: '#334155' }}>
                            {['interrupted', 'queued'].includes(execution.status) ? '—' : formatDuration(execution.started_at, execution.ended_at)}
                          </td>
                          <td>
                            <div style={{ display: 'flex', gap: '8px', fontSize: '12px' }}>
                              <span style={{ color: '#059669', background: '#ecfdf5', padding: '2px 7px', borderRadius: '4px', fontWeight: 600 }}>
                                ok: {summary.ok ?? 0}
                              </span>
                              <span style={{ color: '#d97706', background: '#fef3c7', padding: '2px 7px', borderRadius: '4px', fontWeight: 600 }}>
                                chg: {summary.changed ?? 0}
                              </span>
                              <span className={`badge ${failureBadge}`}
                                title={t(handledFailures ? 'operations.handledFailuresHint' : 'operations.failedEventsHint')}>
                                {t(handledFailures ? 'operations.handledFailures' : 'operations.failedEvents')}: {summary.failed ?? 0}
                              </span>
                            </div>
                          </td>
                          <td style={{ textAlign: 'right', paddingRight: '24px' }}>
                            <div style={{ display: 'inline-flex', gap: '6px' }}>
                              <button
                                className="btn btn-secondary btn-sm"
                                onClick={() => setSelectedExecution(execution)}
                                style={{ borderRadius: '6px', padding: '4px 10px', fontSize: '12px' }}
                              >
                                {['queued', 'running'].includes(execution.status) ? `💻 ${t('history.liveConsole')}` : t('history.review')}
                              </button>
                              {['queued', 'running'].includes(execution.status) && (
                                <button
                                  className="btn btn-danger btn-sm"
                                  onClick={() => handleStop(execution.id)}
                                  style={{ borderRadius: '6px', padding: '4px 10px', fontSize: '12px' }}
                                >
                                  {t('history.btnStop')}
                                </button>
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
          {data && <div className="history-table-footer">
            <span>{t('history.pageRange', {
              start: matching ? page * pageSize + 1 : 0,
              end: page * pageSize + executions.length,
              total: matching,
              size: pageSize,
            })}</span>
            <ExecutionPagination page={page} pageCount={pageCount} onPage={handlePage} alwaysShow />
          </div>}
        </div>

        {/* 实时执行控制台与复盘模态框 */}
        {selectedExecution && (
          <ExecutionConsoleModal
            isOpen={!!selectedExecution}
            onOpenTerminal={openAssetTerminal}
            onClose={() => {
              setSelectedExecution(null);
              loadData();
            }}
            executionId={selectedExecution.id}
            projectId={selectedExecution.project_id}
            projectName={selectedExecution.project_id === 0 ? t('operations.adhoc') : projectMap[selectedExecution.project_id] || `项目 #${selectedExecution.project_id}`}
            initialStatus={selectedExecution.status}
            initialLogText={`[Execution #${selectedExecution.id}]`}
          />
        )}
      </div>
    </div>
  );
}
