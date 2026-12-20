import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EventsOn } from '../../wailsjs/runtime/runtime.js';
import { ConfirmDialog } from '../components/common/ConfirmDialog';
import { useToast } from '../components/common/Toast';
import { CrontabExportModal } from '../components/Schedule/CrontabExportModal';
import { NotificationChannelModal } from '../components/Schedule/NotificationChannelModal';
import { ScheduledTaskModal } from '../components/Schedule/ScheduledTaskModal';
import { useI18n } from '../i18n';
import {
  api,
  type Group,
  type Host,
  type NotificationChannel,
  type Project,
  type ScheduledTask,
} from '../services/api';
import { describeCron } from '../services/cron-utils';
import '../App.css';
import './ScheduledTasks.css';

export interface ScheduleDestination {
  projectId?: number;
  createNonce?: number;
}

interface ScheduledTasksProps {
  destination?: ScheduleDestination;
  onConsumeDestination?: () => void;
  onOpenHistory: (executionId: number) => void;
  onOpenSecurityReport?: (reportId: number) => void;
}

function isProjectTask(task: ScheduledTask, projectId: number): boolean {
  const targetType = task.target_type || 'playbook';
  if (targetType !== 'playbook') return false;
  return task.target_ref.trim() === String(projectId);
}

export function ScheduledTasks({ destination, onConsumeDestination, onOpenHistory, onOpenSecurityReport }: ScheduledTasksProps) {
  const { t, language } = useI18n();
  const en = language === 'en';
  const toast = useToast();
  const rowRefs = useRef<Map<number, HTMLTableRowElement>>(new Map());

  const [activeTab, setActiveTab] = useState<'tasks' | 'channels'>('tasks');
  const [tasks, setTasks] = useState<ScheduledTask[]>([]);
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [groups, setGroups] = useState<Group[]>([]);
  const [hosts, setHosts] = useState<Host[]>([]);
  const [loading, setLoading] = useState(true);

  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'enabled' | 'paused'>('all');
  const [highlightedProjectId, setHighlightedProjectId] = useState<number | null>(null);
  const [pendingScrollProjectId, setPendingScrollProjectId] = useState<number | null>(null);

  const [taskModalOpen, setTaskModalOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<ScheduledTask | null>(null);
  const [defaultProjectId, setDefaultProjectId] = useState<number | undefined>();
  const [crontabTask, setCrontabTask] = useState<ScheduledTask | null>(null);
  const [taskToDelete, setTaskToDelete] = useState<ScheduledTask | null>(null);
  const [deletingTask, setDeletingTask] = useState(false);
  const [deleteTaskError, setDeleteTaskError] = useState('');

  const [channelModalOpen, setChannelModalOpen] = useState(false);
  const [editingChannel, setEditingChannel] = useState<NotificationChannel | null>(null);
  const [channelToDelete, setChannelToDelete] = useState<NotificationChannel | null>(null);
  const [deletingChannel, setDeletingChannel] = useState(false);
  const [deleteChannelError, setDeleteChannelError] = useState('');
  const [testingChannelId, setTestingChannelId] = useState<number | null>(null);

  const loadAll = useCallback(async () => {
    try {
      const [taskList, channelList, projectList, groupList, hostList] = await Promise.all([
        api.schedules.listTasks(),
        api.schedules.listChannels(),
        api.projects.list(),
        api.inventory.listGroups(),
        api.inventory.listHosts(),
      ]);
      setTasks(taskList);
      setChannels(channelList);
      setProjects(projectList);
      setGroups(groupList);
      setHosts(hostList);
    } catch (err) {
      toast.error(String(err));
    } finally {
      setLoading(false);
    }
  }, [toast]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  useEffect(() => {
    const cancel = EventsOn('scheduled:updated', () => {
      void loadAll();
    });
    return () => {
      if (typeof cancel === 'function') cancel();
    };
  }, [loadAll]);

  useEffect(() => {
    if (!destination) return;
    if (destination.createNonce) {
      setActiveTab('tasks');
      setHighlightedProjectId(null);
      setPendingScrollProjectId(null);
      setEditingTask(null);
      setDefaultProjectId(destination.projectId);
      setTaskModalOpen(true);
      // 一次性消费跳转意图，避免切页后再次进入时重复弹出新建窗口
      onConsumeDestination?.();
      return;
    }
    if (typeof destination.projectId === 'number' && Number.isFinite(destination.projectId) && destination.projectId > 0) {
      setActiveTab('tasks');
      // 清除筛选条件，确保目标剧本关联的全部任务均可见并可高亮定位
      setSearchQuery('');
      setStatusFilter('all');
      setHighlightedProjectId(destination.projectId);
      setPendingScrollProjectId(destination.projectId);
      onConsumeDestination?.();
    }
  }, [destination, onConsumeDestination]);

  const filteredTasks = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return tasks.filter((item) => {
      if (statusFilter === 'enabled' && !item.enabled) return false;
      if (statusFilter === 'paused' && item.enabled) return false;
      if (!q) return true;
      return (
        item.name.toLowerCase().includes(q) ||
        item.target_name.toLowerCase().includes(q) ||
        item.cron_expr.toLowerCase().includes(q)
      );
    });
  }, [tasks, searchQuery, statusFilter]);

  const highlightedTaskCount = useMemo(() => {
    if (highlightedProjectId === null) return 0;
    return tasks.filter((item) => isProjectTask(item, highlightedProjectId)).length;
  }, [tasks, highlightedProjectId]);

  const highlightedProjectLabel = useMemo(() => {
    if (highlightedProjectId === null) return '';
    const match = projects.find((item) => item.id === highlightedProjectId);
    return match ? `${match.name} (#${highlightedProjectId})` : `#${highlightedProjectId}`;
  }, [projects, highlightedProjectId]);

  useEffect(() => {
    if (pendingScrollProjectId === null || loading || activeTab !== 'tasks') return;
    const firstMatch = filteredTasks.find((item) => isProjectTask(item, pendingScrollProjectId));
    if (firstMatch) {
      const row = rowRefs.current.get(firstMatch.id);
      row?.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
    }
    // 无论是否找到匹配任务，均只执行一次自动滚动，避免后续刷新拉回滚动位置
    setPendingScrollProjectId(null);
  }, [pendingScrollProjectId, loading, activeTab, filteredTasks]);

  const handleToggleTask = async (task: ScheduledTask) => {
    try {
      await api.schedules.toggleTask(task.id, !task.enabled);
      toast.success(!task.enabled ? t('schedules.taskEnabledToast') : t('schedules.taskPausedToast'));
      await loadAll();
    } catch (err) {
      toast.error(String(err));
    }
  };

  const handleRunNow = async (task: ScheduledTask) => {
    try {
      const execId = await api.schedules.runTaskNow(task.id);
      toast.success(t('schedules.taskTriggered', { id: execId }));
      await loadAll();
    } catch (err) {
      toast.error(String(err));
    }
  };

  const confirmDeleteTask = async () => {
    if (!taskToDelete || deletingTask) return;
    setDeletingTask(true);
    setDeleteTaskError('');
    try {
      await api.schedules.deleteTask(taskToDelete.id);
      toast.success(t('schedules.taskDeleted'));
      setTaskToDelete(null);
      await loadAll();
    } catch (err) {
      setDeleteTaskError(String(err));
    } finally {
      setDeletingTask(false);
    }
  };

  const handleTestChannel = async (channel: NotificationChannel) => {
    if (testingChannelId !== null) return;
    setTestingChannelId(channel.id);
    try {
      await api.schedules.testChannel(channel.id);
      toast.success(t('schedules.channelTestSuccess'));
    } catch (err) {
      toast.error(t('schedules.channelTestFailed', { error: String(err) }));
    } finally {
      setTestingChannelId(null);
    }
  };

  const confirmDeleteChannel = async () => {
    if (!channelToDelete || deletingChannel) return;
    setDeletingChannel(true);
    setDeleteChannelError('');
    try {
      await api.schedules.deleteChannel(channelToDelete.id);
      toast.success(t('schedules.channelDeleted'));
      setChannelToDelete(null);
      await loadAll();
    } catch (err) {
      setDeleteChannelError(String(err));
    } finally {
      setDeletingChannel(false);
    }
  };

  const formatUnix = (unixSec: number): string => {
    if (!unixSec) return '--';
    return new Date(unixSec * 1000).toLocaleString();
  };

  const renderLastStatusBadge = (status: string) => {
    switch (status) {
      case 'success':
        return <span className="badge badge-success">✓ {t('schedules.status.success')}</span>;
      case 'failed':
        return <span className="badge badge-danger">✗ {t('schedules.status.failed')}</span>;
      case 'risk':
        return <span className="badge badge-warning">⚠ {t('schedules.status.risk')}</span>;
      case 'running':
        return <span className="badge badge-info">◐ {t('schedules.status.running')}</span>;
      case 'queued':
        return <span className="badge badge-secondary">{t('schedules.status.queued')}</span>;
      case 'stopped':
        return <span className="badge badge-warning">⊘ {t('schedules.status.stopped')}</span>;
      case 'skipped':
        return <span className="badge badge-warning">{t('schedules.status.skipped')}</span>;
      default:
        return <span className="badge badge-secondary">{t('schedules.neverRun')}</span>;
    }
  };

  return (
    <div className="main-content">
      <div className="page-container">
        <div className="page-header">
          <div>
            <h1 className="page-title">{t('schedules.title')}</h1>
            <p className="page-subtitle">{t('schedules.subtitle')}</p>
          </div>
          {activeTab === 'tasks' ? (
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => {
                setEditingTask(null);
                setDefaultProjectId(undefined);
                setTaskModalOpen(true);
              }}
            >
              + {t('schedules.newTask')}
            </button>
          ) : (
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => {
                setEditingChannel(null);
                setChannelModalOpen(true);
              }}
            >
              + {t('schedules.newChannel')}
            </button>
          )}
        </div>

        <div className="schedule-notice-banner" role="note">
          {t('schedules.runtimeNotice')}
        </div>

        <div className="schedule-tabs-bar">
          <div className="schedule-segmented" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'tasks'}
              className={`schedule-segmented-btn ${activeTab === 'tasks' ? 'active' : ''}`}
              onClick={() => setActiveTab('tasks')}
            >
              <span>{t('schedules.tabTasks')}</span>
              <span className="schedule-segmented-count">{tasks.length}</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'channels'}
              className={`schedule-segmented-btn ${activeTab === 'channels' ? 'active' : ''}`}
              onClick={() => setActiveTab('channels')}
            >
              <span>{t('schedules.tabChannels')}</span>
              <span className="schedule-segmented-count">{channels.length}</span>
            </button>
          </div>
        </div>

        {activeTab === 'tasks' ? (
          <div className="card" style={{ padding: 0, overflow: 'hidden' }}>
            <div className="schedule-toolbar">
              <input
                type="search"
                className="form-input schedule-search-input"
                placeholder={t('schedules.searchPlaceholder')}
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
              />
              <div className="schedule-segmented">
                {(
                  [
                    { key: 'all', label: t('schedules.filterAll') },
                    { key: 'enabled', label: t('schedules.filterEnabled') },
                    { key: 'paused', label: t('schedules.filterPaused') },
                  ] as const
                ).map((tab) => (
                  <button
                    key={tab.key}
                    type="button"
                    aria-pressed={statusFilter === tab.key}
                    className={`schedule-segmented-btn ${statusFilter === tab.key ? 'active' : ''}`}
                    onClick={() => setStatusFilter(tab.key)}
                  >
                    {tab.label}
                  </button>
                ))}
              </div>
            </div>

            {highlightedProjectId !== null && !loading && (
              <div className="schedule-highlight-banner" role="status">
                <span>
                  {highlightedTaskCount > 0
                    ? (en
                      ? `Highlighted ${highlightedTaskCount} scheduled task${highlightedTaskCount > 1 ? 's' : ''} for project ${highlightedProjectLabel}.`
                      : `已高亮项目 ${highlightedProjectLabel} 的 ${highlightedTaskCount} 条定时任务。`)
                    : (en
                      ? `No scheduled tasks found for project ${highlightedProjectLabel}.`
                      : `未找到项目 ${highlightedProjectLabel} 关联的定时任务。`)}
                </span>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => {
                    setHighlightedProjectId(null);
                    setPendingScrollProjectId(null);
                  }}
                >
                  {en ? 'Clear highlight' : '清除高亮'}
                </button>
              </div>
            )}

            {loading ? (
              <div className="loading" style={{ padding: '48px 0' }}>
                <div className="spinner" />
              </div>
            ) : filteredTasks.length === 0 ? (
              <div className="empty-state" style={{ padding: '56px 20px' }}>
                <div className="empty-icon">⏰</div>
                <div className="empty-title">{t('schedules.emptyTasks')}</div>
                <div className="empty-description">{t('schedules.emptyTasksDesc')}</div>
              </div>
            ) : (
              <div className="table-container" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th style={{ paddingLeft: '20px' }}>{t('schedules.colTask')}</th>
                      <th>{t('schedules.colSchedule')}</th>
                      <th>{t('schedules.colEnabled')}</th>
                      <th>{t('schedules.colNextRun')}</th>
                      <th>{t('schedules.colLastRun')}</th>
                      <th>{t('schedules.colNotify')}</th>
                      <th style={{ textAlign: 'right', paddingRight: '20px' }}>{t('schedules.colActions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {filteredTasks.map((task) => {
                      const isHighlighted =
                        highlightedProjectId !== null && isProjectTask(task, highlightedProjectId);
                      return (
                      <tr
                        key={task.id}
                        ref={(el) => {
                          if (el) {
                            rowRefs.current.set(task.id, el);
                          } else {
                            rowRefs.current.delete(task.id);
                          }
                        }}
                        className={isHighlighted ? 'schedule-row-highlighted' : undefined}
                        data-highlighted={isHighlighted ? 'true' : undefined}
                      >
                        <td style={{ paddingLeft: '20px' }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                            <strong style={{ color: '#0f172a', fontSize: '13.5px' }}>{task.name}</strong>
                            {task.target_type === 'security_audit' && (
                              <span className="badge badge-info">{t('schedules.targetTypeSecurityAudit')}</span>
                            )}
                            {task.check_mode && <span className="badge badge-info">{t('schedules.checkBadge')}</span>}
                          </div>
                          <div style={{ fontSize: '12px', color: '#64748b', marginTop: '2px' }}>
                            {task.target_name}
                          </div>
                        </td>
                        <td>
                          <div style={{ fontSize: '12.5px', color: '#334155', fontWeight: 500 }}>
                            {describeCron(task.cron_expr, language)}
                          </div>
                          <code className="schedule-cron-code">{task.cron_expr}</code>
                        </td>
                        <td>
                          <label className="schedule-switch">
                            <button
                              type="button"
                              role="switch"
                              aria-checked={task.enabled}
                              aria-label={task.name}
                              className={`schedule-switch-track ${task.enabled ? 'on' : ''}`}
                              onClick={() => void handleToggleTask(task)}
                            >
                              <span className="schedule-switch-thumb" />
                            </button>
                            <span>{task.enabled ? t('schedules.enabled') : t('schedules.paused')}</span>
                          </label>
                        </td>
                        <td style={{ fontSize: '12.5px', color: '#475569' }}>
                          {task.enabled ? formatUnix(task.next_run) : t('schedules.notScheduled')}
                        </td>
                        <td>
                          {task.last_execution_id > 0 ? (
                            <button
                              type="button"
                              className="schedule-status-link"
                              title={
                                task.target_type === 'security_audit'
                                  ? t('schedules.viewSecurityReport')
                                  : t('schedules.viewAudit')
                              }
                              onClick={() => {
                                if (task.target_type === 'security_audit') {
                                  onOpenSecurityReport?.(task.last_execution_id);
                                } else {
                                  onOpenHistory(task.last_execution_id);
                                }
                              }}
                            >
                              {renderLastStatusBadge(task.last_status)}
                            </button>
                          ) : (
                            renderLastStatusBadge(task.last_status)
                          )}
                          {task.last_run_at > 0 && (
                            <div style={{ fontSize: '11.5px', color: '#64748b', marginTop: '4px' }}>
                              {formatUnix(task.last_run_at)}
                            </div>
                          )}
                          {task.last_error && (
                            <div className="schedule-last-error" title={task.last_error}>
                              {task.last_error}
                            </div>
                          )}
                        </td>
                        <td>
                          <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap' }}>
                            {task.notify_desktop && (
                              <span className="badge badge-secondary">{t('schedules.desktopTag')}</span>
                            )}
                            {task.channel_ids.length > 0 && (
                              <span className="badge badge-info">
                                {t('schedules.channelsCount', { count: task.channel_ids.length })}
                              </span>
                            )}
                            {!task.notify_desktop && task.channel_ids.length === 0 && (
                              <span style={{ fontSize: '12px', color: '#94a3b8' }}>--</span>
                            )}
                          </div>
                        </td>
                        <td style={{ textAlign: 'right', paddingRight: '20px' }}>
                          <div style={{ display: 'inline-flex', gap: '6px', flexWrap: 'wrap', justifyContent: 'flex-end' }}>
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              onClick={() => void handleRunNow(task)}
                            >
                              {t('schedules.runNow')}
                            </button>
                            {task.target_type !== 'security_audit' && (
                              <button
                                type="button"
                                className="btn btn-secondary btn-sm"
                                onClick={() => setCrontabTask(task)}
                              >
                                {t('schedules.exportCrontab')}
                              </button>
                            )}
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              onClick={() => {
                                setEditingTask(task);
                                setTaskModalOpen(true);
                              }}
                            >
                              {t('common.edit')}
                            </button>
                            <button
                              type="button"
                              className="btn btn-danger btn-sm"
                              onClick={() => {
                                setDeleteTaskError('');
                                setTaskToDelete(task);
                              }}
                            >
                              {t('common.delete')}
                            </button>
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
        ) : (
          <div className="card" style={{ padding: 0, overflow: 'hidden' }}>
            {loading ? (
              <div className="loading" style={{ padding: '48px 0' }}>
                <div className="spinner" />
              </div>
            ) : channels.length === 0 ? (
              <div className="empty-state" style={{ padding: '56px 20px' }}>
                <div className="empty-icon">🔔</div>
                <div className="empty-title">{t('schedules.emptyChannels')}</div>
                <div className="empty-description">{t('schedules.emptyChannelsDesc')}</div>
              </div>
            ) : (
              <div className="table-container" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th style={{ paddingLeft: '20px' }}>{t('schedules.channelColName')}</th>
                      <th>{t('schedules.channelColKind')}</th>
                      <th>{t('schedules.channelColTarget')}</th>
                      <th>{t('schedules.channelColStatus')}</th>
                      <th style={{ textAlign: 'right', paddingRight: '20px' }}>{t('schedules.colActions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {channels.map((ch) => (
                      <tr key={ch.id}>
                        <td style={{ paddingLeft: '20px', fontWeight: 600, color: '#0f172a' }}>{ch.name}</td>
                        <td>
                          <span className="badge badge-info">{t(`schedules.kind.${ch.kind}`)}</span>
                        </td>
                        <td>
                          <code className="schedule-cron-code">
                            {ch.kind === 'telegram' ? `chat_id: ${ch.chat_id || '***'}` : ch.url_preview || '***'}
                          </code>
                        </td>
                        <td>
                          <span className={`badge ${ch.enabled ? 'badge-success' : 'badge-secondary'}`}>
                            {ch.enabled ? t('schedules.enabled') : t('schedules.paused')}
                          </span>
                        </td>
                        <td style={{ textAlign: 'right', paddingRight: '20px' }}>
                          <div style={{ display: 'inline-flex', gap: '6px' }}>
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              disabled={testingChannelId === ch.id}
                              onClick={() => void handleTestChannel(ch)}
                            >
                              {testingChannelId === ch.id ? t('schedules.channelTesting') : t('schedules.channelTest')}
                            </button>
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              onClick={() => {
                                setEditingChannel(ch);
                                setChannelModalOpen(true);
                              }}
                            >
                              {t('common.edit')}
                            </button>
                            <button
                              type="button"
                              className="btn btn-danger btn-sm"
                              onClick={() => {
                                setDeleteChannelError('');
                                setChannelToDelete(ch);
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
        )}

        <ScheduledTaskModal
          open={taskModalOpen}
          task={editingTask}
          defaultProjectId={defaultProjectId}
          projects={projects}
          groups={groups}
          hosts={hosts}
          channels={channels}
          onClose={() => setTaskModalOpen(false)}
          onSaved={() => {
            toast.success(t('schedules.taskSaved'));
            void loadAll();
          }}
        />

        <NotificationChannelModal
          open={channelModalOpen}
          channel={editingChannel}
          onClose={() => setChannelModalOpen(false)}
          onSaved={() => {
            toast.success(t('schedules.channelSaved'));
            void loadAll();
          }}
        />

        <CrontabExportModal task={crontabTask} onClose={() => setCrontabTask(null)} />

        <ConfirmDialog
          open={Boolean(taskToDelete)}
          title={t('schedules.deleteTaskTitle')}
          message={t('schedules.deleteTaskConfirm', { name: taskToDelete?.name ?? '' })}
          confirmLabel={t('common.delete')}
          danger
          busy={deletingTask}
          error={deleteTaskError}
          onConfirm={confirmDeleteTask}
          onCancel={() => setTaskToDelete(null)}
        />

        <ConfirmDialog
          open={Boolean(channelToDelete)}
          title={t('schedules.channelDeleteTitle')}
          message={t('schedules.channelDeleteConfirm', { name: channelToDelete?.name ?? '' })}
          confirmLabel={t('common.delete')}
          danger
          busy={deletingChannel}
          error={deleteChannelError}
          onConfirm={confirmDeleteChannel}
          onCancel={() => setChannelToDelete(null)}
        />
      </div>
    </div>
  );
}
