/**
 * Wails 执行事件与状态聚合层
 * 提供对执行进度事件 execution:progress 的订阅与响应式状态流
 */
import { EventsOn } from '../../wailsjs/runtime/runtime.js';
import type { Progress, TaskCounts } from './api';

export type TaskStatus = 'pending' | 'running' | 'ok' | 'changed' | 'failed' | 'skipped' | 'stopped';

export interface TaskExecutionItem {
  id: string;
  taskKey: string;
  hostKey: string;
  play: string;
  task: string;
  host: string;
  status: TaskStatus;
  phase?: string;
  line?: string;
  err?: string;
  diff?: string;
  timestamp: string;
}

export interface HostExecutionState {
  key: string;
  host: string;
  address: string;
  assetId?: number;
  hasFailed?: boolean;
  status: 'pending' | 'running' | 'ok' | 'changed' | 'failed' | 'stopped';
  okCount: number;
  changedCount: number;
  failedCount: number;
  currentTask?: string;
  error?: string;
  note?: string;
}

export interface DiffEntry {
  id: string;
  host: string;
  task: string;
  play: string;
  diff: string;
  timestamp: string;
}

export interface LogLine {
  id: string;
  raw: string;
  type: 'info' | 'success' | 'warning' | 'error' | 'diff' | 'system';
  timestamp: string;
}

export interface ExecutionAggregateState {
  status: 'idle' | 'running' | 'success' | 'failed' | 'stopped';
  currentPlay?: string;
  currentTask?: string;
  hosts: Record<string, HostExecutionState>;
  tasks: TaskExecutionItem[];
  diffs: DiffEntry[];
  logs: LogLine[];
  stats: TaskCounts;
}

const emptyTaskCounts: TaskCounts = {
  ok: 0,
  changed: 0,
  failed: 0,
  skipped: 0,
  stopped: 0,
  compensation_ok: 0,
  compensation_failed: 0,
  compensation_skipped: 0,
  compensation_stopped: 0,
};

// A saved report covers the entire run, even when the retained events were truncated.
// Older records may supply only three counters, so use the replay for missing fields.
export function resolveTaskCounts(
  observed: TaskCounts,
  report?: Partial<TaskCounts>,
  legacy?: Partial<Pick<TaskCounts, 'ok' | 'changed' | 'failed'>>,
): TaskCounts {
  const counts = { ...observed };
  for (const key of Object.keys(counts) as (keyof TaskCounts)[]) {
    const value = report?.[key] ?? (key === 'ok' || key === 'changed' || key === 'failed' ? legacy?.[key] : undefined);
    if (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0) counts[key] = value;
  }
  return counts;
}

export function createInitialExecutionState(): ExecutionAggregateState {
  return {
    status: 'idle',
    hosts: {},
    tasks: [],
    diffs: [],
    logs: [],
    stats: { ...emptyTaskCounts },
  };
}

function getTimeStr(timestamp?: string): string {
  const now = timestamp ? new Date(timestamp) : new Date();
  return now.toTimeString().split(' ')[0];
}

/**
 * 进度事件纯函数 Reducer，便于在组件中状态管理
 */
export function reduceProgressEvent(
  state: ExecutionAggregateState,
  p: Progress
): ExecutionAggregateState {
  return applyProgressEvent(state, p, false, false);
}

export function reduceProgressBatch(previous: ExecutionAggregateState, events: Progress[]): ExecutionAggregateState {
  let state = { ...previous, hosts: { ...previous.hosts }, tasks: [...previous.tasks],
    diffs: [...previous.diffs], logs: [...previous.logs] };
  const pendingTasks = new Map<string, number[]>();
  previous.tasks.forEach((task, index) => {
    if (task.status === 'running') indexPendingTask(pendingTasks, task.taskKey, index);
  });
  for (const event of events) state = applyProgressEvent(state, event, false, true, pendingTasks);
  return state;
}

function indexPendingTask(pendingTasks: Map<string, number[]>, key: string, index: number) {
  const pending = pendingTasks.get(key) ?? [];
  pending.push(index);
  pendingTasks.set(key, pending);
}

export function replayExecutionDetails(events: Progress[]): ExecutionAggregateState {
  let state = createInitialExecutionState();
  const pendingTasks = new Map<string, number[]>();
  for (const event of events) state = applyProgressEvent(state, event, true, true, pendingTasks);
  return state;
}

function progressHostKey(event: Progress) {
  if (!event.host) return '';
  if (event.asset_id) return `asset:${event.asset_id}`;
  if (event.host_port || event.host_user) return JSON.stringify([event.host, event.host_port, event.host_user]);
  return event.host;
}

function applyProgressEvent(
  state: ExecutionAggregateState,
  p: Progress,
  replay: boolean,
  reuseCollections: boolean,
  pendingTasks?: Map<string, number[]>,
): ExecutionAggregateState {
  const timeStr = getTimeStr(p.timestamp);
  const hostKey = progressHostKey(p);
  const endpoint = p.host && p.host_port ? `${p.host_user ? p.host_user + '@' : ''}${p.host.includes(':') ? '[' + p.host + ']' : p.host}:${p.host_port}` : p.host || '';
  const hostLabel = p.host_name && endpoint ? `${p.host_name} · ${endpoint}` : endpoint;
  // The batch and replay each own their collections.
  const nextHosts = reuseCollections ? state.hosts : { ...state.hosts };
  const nextTasks = reuseCollections ? state.tasks : [...state.tasks];
  const nextDiffs = reuseCollections ? state.diffs : [...state.diffs];
  const nextLogs = reuseCollections ? state.logs : [...state.logs];
  const nextStats = { ...state.stats };

  let nextStatus = state.status;
  if (state.status === 'idle') {
    nextStatus = 'running';
  }

  // 保证 host 记录存在
  if (hostKey && !nextHosts[hostKey]) {
    nextHosts[hostKey] = {
      key: hostKey,
      host: p.host_name || p.host || '',
      address: endpoint,
      assetId: p.asset_id,
      status: 'pending',
      okCount: 0,
      changedCount: 0,
      failedCount: 0,
    };
  }

  switch (p.type) {
    case 'host_start': {
      if (hostKey) nextHosts[hostKey] = { ...nextHosts[hostKey], status: 'running' };
      return { ...state, status: nextStatus, hosts: nextHosts };
    }
    case 'play_start': {
      if (!replay) nextLogs.push({
        id: `log-${Date.now()}-${Math.random()}`,
        raw: `PLAY [${p.play || 'Unnamed Play'}]`,
        type: 'system',
        timestamp: timeStr,
      });
      return {
        ...state,
        status: nextStatus,
        currentPlay: p.play,
        logs: nextLogs,
      };
    }

    case 'play_end': {
      if (!replay) nextLogs.push({
        id: `log-${Date.now()}-${Math.random()}`,
        raw: `PLAY RECAP [${p.play || ''}] Finished`,
        type: 'system',
        timestamp: timeStr,
      });
      return {
        ...state,
        logs: nextLogs,
      };
    }

    case 'task_start': {
      const taskName = p.task || 'Unnamed Task';
      if (hostKey && nextHosts[hostKey]) {
        nextHosts[hostKey] = {
          ...nextHosts[hostKey],
          status: 'running',
          currentTask: taskName,
        };
      }

      const taskKey = JSON.stringify([hostKey || undefined, p.task_id || p.play, p.task_id || taskName, p.phase]);
      const taskItem: TaskExecutionItem = {
        id: `${taskKey}:${nextTasks.length}`,
        taskKey,
        hostKey,
        play: p.play || '',
        task: taskName,
        host: hostLabel,
        status: 'running',
        phase: p.phase,
        timestamp: timeStr,
      };

      if (pendingTasks) indexPendingTask(pendingTasks, taskKey, nextTasks.length);
      nextTasks.push(taskItem);

      if (!replay) nextLogs.push({
        id: `log-${Date.now()}-${Math.random()}`,
        raw: `TASK [${taskName}] >>> ${hostLabel || 'all'}`,
        type: 'info',
        timestamp: timeStr,
      });

      return {
        ...state,
        status: nextStatus,
        currentTask: taskName,
        hosts: nextHosts,
        tasks: nextTasks,
        logs: nextLogs,
      };
    }

    case 'task_end': {
      const taskName = p.task || 'Unnamed Task';
      const outcome = p.status?.toLowerCase();
      const statusStr = (outcome || 'ok') as TaskStatus;
      const taskKey = JSON.stringify([hostKey || undefined, p.task_id || p.play, p.task_id || taskName, p.phase]);
      const compensation = p.phase === 'compensation';
      if (outcome === 'ok' || outcome === 'changed' || outcome === 'failed' || outcome === 'skipped' || outcome === 'stopped') {
        const metric = compensation ? `compensation_${outcome === 'changed' ? 'ok' : outcome}` as const : outcome;
        nextStats[metric] += 1;
      }

      // 主机状态与计数更新
      if (hostKey && nextHosts[hostKey]) {
        const hostObj = { ...nextHosts[hostKey] };
        if (!compensation && outcome === 'ok') hostObj.okCount += 1;
        if (!compensation && statusStr === 'changed') hostObj.changedCount += 1;
        if (statusStr === 'failed') {
          if (!compensation) hostObj.failedCount += 1;
          hostObj.status = 'failed';
        } else if (statusStr === 'stopped') {
          hostObj.status = 'stopped';
        } else if (hostObj.status !== 'failed') {
          hostObj.status = statusStr === 'changed' ? 'changed' : 'ok';
        }
        nextHosts[hostKey] = hostObj;
      }

      // 更新或增加任务
      const pending = pendingTasks?.get(taskKey);
      const existingIdx = pendingTasks
        ? pending?.shift() ?? -1
        : nextTasks.findIndex((task) => task.taskKey === taskKey && task.status === 'running');
      if (pending && !pending.length) pendingTasks?.delete(taskKey);
      const taskItem: TaskExecutionItem = {
        id: existingIdx >= 0 ? nextTasks[existingIdx].id : `${taskKey}:${nextTasks.length}`,
        taskKey,
        hostKey,
        play: p.play || '',
        task: taskName,
        host: hostLabel,
        status: statusStr,
        phase: p.phase,
        line: p.line,
        err: p.err,
        diff: p.diff,
        timestamp: timeStr,
      };

      if (existingIdx >= 0) {
        nextTasks[existingIdx] = taskItem;
      } else {
        nextTasks.push(taskItem);
      }

      // Diff 收集
      if (p.diff && p.diff.trim().length > 0) {
        nextDiffs.push({
          id: `diff-${nextDiffs.length}`,
          host: hostLabel || 'unknown',
          task: taskName,
          play: p.play || '',
          diff: p.diff,
          timestamp: timeStr,
        });
      }

      // 日志行构建
      let logType: LogLine['type'] = 'info';
      if (statusStr === 'ok') logType = 'success';
      if (statusStr === 'changed') logType = 'warning';
      if (statusStr === 'failed') logType = 'error';
      if (statusStr === 'stopped') logType = 'warning';

      let msg = `[${statusStr.toUpperCase()}] ${hostLabel ? `${hostLabel} | ` : ''}${taskName}`;
      if (p.line) msg += ` => ${p.line}`;
      if (p.err) msg += ` (Error: ${p.err})`;

      if (!replay) nextLogs.push({
        id: `log-${Date.now()}-${Math.random()}`,
        raw: msg,
        type: logType,
        timestamp: timeStr,
      });

      return {
        ...state,
        hosts: nextHosts,
        tasks: nextTasks,
        diffs: nextDiffs,
        logs: nextLogs,
        stats: nextStats,
      };
    }

    case 'host_end': {
      if (hostKey && nextHosts[hostKey]) {
        const isFailed = (p.status || '').toLowerCase() === 'failed';
        const isStopped = (p.status || '').toLowerCase() === 'stopped';
        const host = nextHosts[hostKey];
        const hasFailed = host.hasFailed || isFailed;
        nextHosts[hostKey] = {
          ...host,
          hasFailed,
          status: hasFailed ? 'failed' : isStopped ? 'stopped' : (host.changedCount > 0 ? 'changed' : 'ok'),
          currentTask: undefined,
          error: isFailed ? p.err : host.error,
          note: isStopped ? p.line || p.err : undefined,
        };
        if (isFailed && p.err && !replay) {
          nextLogs.push({
            id: `log-${Date.now()}-${Math.random()}`,
            raw: `[FAILED] ${hostLabel || host.host} => ${p.err}`,
            type: 'error',
            timestamp: timeStr,
          });
        }
        if (isStopped && !replay) {
          nextLogs.push({
            id: `log-${Date.now()}-${Math.random()}`,
            raw: `[STOPPED] ${hostLabel || host.host}${p.line ? ` => ${p.line}` : ''}`,
            type: 'warning',
            timestamp: timeStr,
          });
        }
      }
      return {
        ...state,
        hosts: nextHosts,
        logs: nextLogs,
      };
    }

    case 'output':
    default: {
      if (!replay && (p.line || p.err)) {
        nextLogs.push({
          id: `log-${Date.now()}-${Math.random()}`,
          raw: p.line || p.err || '',
          type: p.err ? 'error' : p.status === 'warn' ? 'warning' : 'info',
          timestamp: timeStr,
        });
      }
      return {
        ...state,
        logs: nextLogs,
      };
    }
  }
}

/**
 * 订阅 Wails 后端推送的 execution:progress 事件
 */
export function subscribeExecutionProgress(executionId: number, callback: (p: Progress) => void): () => void {
  try {
    if (typeof window !== 'undefined' && typeof EventsOn === 'function') {
      const cancel = EventsOn('execution:progress', (data: any) => {
        if (data?.execution_id === executionId) {
          callback(data as Progress);
        }
      });
      return cancel || (() => {});
    }
  } catch (err) {
    console.warn('[events] EventsOn execution:progress unavailable:', err);
  }
  return () => {};
}
