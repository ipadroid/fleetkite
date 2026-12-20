import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ClipboardSetText } from '../../../wailsjs/runtime/runtime';
import { useI18n } from '../../i18n';
import {
  api,
  type Group,
  type Host,
  type NotificationChannel,
  type Project,
  type ProjectAutomation,
  type ScheduledTask,
} from '../../services/api';
import { describeCron } from '../../services/cron-utils';
import { IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';
import { ScheduledTaskModal } from '../Schedule/ScheduledTaskModal';

// 稳定空数组引用，避免父组件重渲染触发 ScheduledTaskModal 表单重置
const EMPTY_GROUPS: Group[] = [];
const EMPTY_HOSTS: Host[] = [];

export function ProjectAutomationDialog({ projectID, name, createSchedule = false, onClose, onSchedulesChanged }: {
  projectID: number;
  name: string;
  onClose: () => void;
  createSchedule?: boolean;
  onSchedulesChanged?: () => void;
}) {
  const { t, language } = useI18n();
  const toast = useToast();
  const dialog = useRef<HTMLDialogElement>(null);
  const suspendedForModalRef = useRef(false);
  const mountedRef = useRef(true);
  const channelReqIdRef = useRef(0);

  const [state, setState] = useState<ProjectAutomation>();
  const [tasks, setTasks] = useState<ScheduledTask[]>([]);
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [channelsLoading, setChannelsLoading] = useState(true);
  const [channelsError, setChannelsError] = useState('');
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [taskModalOpen, setTaskModalOpen] = useState(createSchedule);
  const [editingTask, setEditingTask] = useState<ScheduledTask | null>(null);

  const projectOptions = useMemo<Project[]>(
    () => [{ id: projectID, name, config: '', inventory_id: 0 }],
    [projectID, name],
  );

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const refreshAutomation = useCallback(async () => {
    const [nextState, nextTasks] = await Promise.all([
      api.projects.getAutomation(projectID),
      api.schedules.listProjectTasks(projectID),
    ]);
    if (!mountedRef.current) return;
    setState(nextState);
    setTasks(nextTasks);
  }, [projectID]);

  const loadChannels = useCallback(async () => {
    const reqId = ++channelReqIdRef.current;
    setChannelsLoading(true);
    setChannelsError('');
    try {
      const list = await api.schedules.listChannels();
      if (!mountedRef.current || reqId !== channelReqIdRef.current) return;
      setChannels(Array.isArray(list) ? list : []);
    } catch (err) {
      if (!mountedRef.current || reqId !== channelReqIdRef.current) return;
      setChannels([]);
      setChannelsError(String(err));
    } finally {
      if (mountedRef.current && reqId === channelReqIdRef.current) {
        setChannelsLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    // 子弹框打开时暂关原生 <dialog>，避免浏览器 top-layer 遮挡 ScheduledTaskModal；关闭后恢复
    if (taskModalOpen) {
      suspendedForModalRef.current = true;
      if (dialog.current?.open) dialog.current.close();
      return;
    }
    suspendedForModalRef.current = false;
    if (!dialog.current?.open) dialog.current?.showModal();
  }, [taskModalOpen]);

  useEffect(() => {
    void loadChannels();
    if (createSchedule) return;
    let active = true;
    Promise.all([
      api.projects.getAutomation(projectID),
      api.schedules.listProjectTasks(projectID),
    ]).then(([value, taskList]) => {
      if (!active) return;
      setState(value);
      setTasks(taskList);
    }).catch(err => { if (active) setError(String(err)); });
    return () => { active = false; };
  }, [projectID, loadChannels, createSchedule]);

  function openTaskModal(task: ScheduledTask | null) {
    suspendedForModalRef.current = true;
    setEditingTask(task);
    setTaskModalOpen(true);
    if (dialog.current?.open) dialog.current.close();
  }

  function closeTaskModal() {
    if (createSchedule) return onClose();
    suspendedForModalRef.current = false;
    setTaskModalOpen(false);
    setEditingTask(null);
  }

  async function update(work: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await work();
      await refreshAutomation();
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  }

  async function copy(value: string) {
    try {
      if (!await ClipboardSetText(value)) throw new Error();
      toast.success(t('terminal.forward.copied'));
    } catch { toast.error(t('terminal.copyFailed')); }
  }

  return <>
    <dialog ref={dialog} className="modal inventory-dialog inventory-host-dialog" aria-labelledby="project-automation-title"
      onClose={() => { if (!suspendedForModalRef.current) onClose(); }}
      onCancel={event => { if (busy || taskModalOpen) event.preventDefault(); }}>
      <header className="modal-header">
        <h2 className="modal-title" id="project-automation-title">{t('automation.title')} · {name}</h2>
        <IconButton icon="close" label={t('projects.close')} disabled={busy} onClick={onClose} />
      </header>
      {error && <p role="alert">{error}</p>}
      {!state && !error && <p role="status">{t('common.loading')}</p>}
      {state && <>
        <section>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8 }}>
            <h3 className="form-label" style={{ margin: 0 }}>{t('automation.schedulesTitle')}</h3>
            <button type="button" className="btn btn-primary btn-sm" disabled={busy} onClick={() => openTaskModal(null)}>
              + {t('automation.newSchedule')}
            </button>
          </div>
          <p className="page-subtitle">{t('schedules.runtimeNotice')}</p>
          {tasks.length === 0 ? (
            <p className="page-subtitle" style={{ marginTop: 8 }}>{t('automation.schedulesEmpty')}</p>
          ) : (
            <ul style={{ listStyle: 'none', padding: 0, margin: '10px 0 0', display: 'flex', flexDirection: 'column', gap: 8 }}>
              {tasks.map(task => (
                <li key={task.id} style={{
                  border: '1px solid #e2e8f0',
                  borderRadius: 8,
                  padding: '8px 10px',
                  background: '#f8fafc',
                  display: 'flex',
                  justifyContent: 'space-between',
                  alignItems: 'center',
                  gap: 8,
                  flexWrap: 'wrap',
                }}>
                  <div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                      <strong style={{ fontSize: 13 }}>{task.name}</strong>
                      <span className={`badge ${task.enabled ? 'badge-success' : 'badge-secondary'}`}>
                        {t(task.enabled ? 'schedules.enabled' : 'schedules.paused')}
                      </span>
                    </div>
                    <div style={{ fontSize: 12, color: '#64748b', marginTop: 2 }}>
                      <code>{task.cron_expr}</code> · {describeCron(task.cron_expr, language)}
                    </div>
                  </div>
                  <div style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 12, color: '#475569' }}>
                    <span>
                      {task.enabled && task.next_run > 0
                        ? t('automation.next', { date: new Date(task.next_run * 1000).toLocaleString() })
                        : t('schedules.paused')}
                    </span>
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm"
                      disabled={busy}
                      onClick={() => openTaskModal(task)}
                    >
                      {t('common.edit')}
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </section>

        <section style={{ marginTop: 18, paddingTop: 14, borderTop: '1px solid #f1f5f9' }}>
          <h3 className="form-label">Webhook</h3>
          <p className="page-subtitle">{t('automation.webhookHint')}</p>
          {state.webhook_error && <p role="alert">{state.webhook_error}</p>}
          {state.webhook_enabled && <div className="terminal-tools-actions">
            <code>{state.webhook_url}</code>
            <IconButton icon="copy" label={t('terminal.forward.copyMapping')} onClick={() => void copy(state.webhook_url)} />
          </div>}
          {token && <label className="form-group">
            <span className="form-label">{t('automation.tokenHint')}</span>
            <div className="terminal-tools-actions">
              <input className="form-input" value={token} readOnly autoComplete="off" />
              <IconButton icon="copy" label={t('automation.copyToken')} onClick={() => void copy(token)} />
            </div>
          </label>}
          <div className="terminal-tools-actions">
            <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => void update(async () => {
              setToken(await api.projects.rotateWebhook(projectID));
            })}>{t(state.webhook_enabled ? 'automation.rotate' : 'automation.enable')}</button>
            {state.webhook_enabled && <button type="button" className="btn btn-secondary btn-sm" disabled={busy}
              onClick={() => void update(async () => { await api.projects.disableWebhook(projectID); setToken(''); })}>
              {t('automation.disable')}</button>}
          </div>
        </section>
      </>}
    </dialog>

    <ScheduledTaskModal
      open={taskModalOpen}
      task={editingTask}
      defaultProjectId={projectID}
      defaultTargetType="playbook"
      lockTargetType={true}
      lockProject={true}
      projects={projectOptions}
      groups={EMPTY_GROUPS}
      hosts={EMPTY_HOSTS}
      channels={channels}
      channelsLoading={channelsLoading}
      channelsError={channelsError}
      onRetryChannels={() => { void loadChannels(); }}
      onClose={closeTaskModal}
      onSaved={() => {
        toast.success(t('schedules.taskSaved'));
        if (!createSchedule) void refreshAutomation().catch(err => setError(String(err)));
        onSchedulesChanged?.();
      }}
    />
  </>;
}
