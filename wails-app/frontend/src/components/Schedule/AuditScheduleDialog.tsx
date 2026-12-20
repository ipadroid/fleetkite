import { useCallback, useEffect, useRef, useState } from 'react';
import {
  api,
  type Group,
  type Host,
  type NotificationChannel,
  type Project,
  type SecurityAuditTargetRef,
} from '../../services/api';
import { ScheduledTaskModal } from './ScheduledTaskModal';

// 稳定空数组引用，避免通知渠道加载完成时触发 ScheduledTaskModal 的表单重置 effect
const EMPTY_PROJECTS: Project[] = [];

export interface AuditScheduleDialogProps {
  target: SecurityAuditTargetRef;
  hosts: Host[];
  groups: Group[];
  onClose: () => void;
  onSaved: () => void;
}

/**
 * 安全体检页原位定时任务对话框。
 * 挂载即打开原 ScheduledTaskModal，预填安全体检目标与已发布版本，
 * 加载通知渠道（失败可重试），并禁止切换为普通剧本任务。
 */
export function AuditScheduleDialog({
  target,
  hosts,
  groups,
  onClose,
  onSaved,
}: AuditScheduleDialogProps) {
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [channelsLoading, setChannelsLoading] = useState(true);
  const [channelsError, setChannelsError] = useState('');
  const mountedRef = useRef(true);
  const reqIdRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const loadChannels = useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setChannelsLoading(true);
    setChannelsError('');
    try {
      const list = await api.schedules.listChannels();
      if (!mountedRef.current || reqId !== reqIdRef.current) return;
      setChannels(Array.isArray(list) ? list : []);
    } catch (err) {
      if (!mountedRef.current || reqId !== reqIdRef.current) return;
      setChannels([]);
      setChannelsError(String(err));
    } finally {
      if (mountedRef.current && reqId === reqIdRef.current) {
        setChannelsLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void loadChannels();
  }, [loadChannels]);

  return (
    <ScheduledTaskModal
      open={true}
      task={null}
      defaultTargetType="security_audit"
      defaultSecurityTarget={target}
      lockTargetType={true}
      projects={EMPTY_PROJECTS}
      groups={groups}
      hosts={hosts}
      channels={channels}
      channelsLoading={channelsLoading}
      channelsError={channelsError}
      onRetryChannels={() => { void loadChannels(); }}
      onClose={onClose}
      onSaved={onSaved}
    />
  );
}
