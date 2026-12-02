import { useEffect, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import {
  api,
  type Group,
  type Host,
  type MisfirePolicy,
  type NotificationChannel,
  type NotifyPolicy,
  type Project,
  type ScheduledTask,
  type ScheduledTaskInput,
  type ScheduledTargetType,
  type SecurityAuditScope,
  type SecurityAuditTargetRef,
} from '../../services/api';
import {
  formatSecurityAuditTargetRef,
  MAX_SECURITY_AUDIT_HOSTS,
  parseSecurityAuditTargetRef,
  validateSecurityAuditTarget,
} from '../../services/security-audit-utils';
import { CronBuilder } from './CronBuilder';

interface ScheduledTaskModalProps {
  open: boolean;
  task: ScheduledTask | null;
  defaultProjectId?: number;
  defaultTargetType?: ScheduledTargetType;
  defaultSecurityTarget?: SecurityAuditTargetRef;
  projects: Project[];
  groups: Group[];
  hosts: Host[];
  channels: NotificationChannel[];
  onClose: () => void;
  onSaved: () => void;
}

export function ScheduledTaskModal({
  open,
  task,
  defaultProjectId,
  defaultTargetType,
  defaultSecurityTarget,
  projects,
  groups,
  hosts,
  channels,
  onClose,
  onSaved,
}: ScheduledTaskModalProps) {
  const { t } = useI18n();
  const [name, setName] = useState('');
  const [targetType, setTargetType] = useState<ScheduledTargetType>('playbook');
  const [targetRef, setTargetRef] = useState('');
  const [auditScope, setAuditScope] = useState<SecurityAuditScope>('all');
  const [auditGroupIds, setAuditGroupIds] = useState<number[]>([]);
  const [auditHostIds, setAuditHostIds] = useState<number[]>([]);
  const [auditPlaybookId, setAuditPlaybookId] = useState<number>(0);
  const [checkMode, setCheckMode] = useState(false);
  const [extraVars, setExtraVars] = useState('');
  const [cronExpr, setCronExpr] = useState('0 2 * * *');
  const [cronValid, setCronValid] = useState(true);
  const [enabled, setEnabled] = useState(true);
  const [misfirePolicy, setMisfirePolicy] = useState<MisfirePolicy>('skip');
  const [notifyPolicy, setNotifyPolicy] = useState<NotifyPolicy>('on_failure');
  const [notifyDesktop, setNotifyDesktop] = useState(true);
  const [channelIds, setChannelIds] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
    if (task) {
      setName(task.name);
      const tt = task.target_type || 'playbook';
      setTargetType(tt);
      setTargetRef(task.target_ref);
      if (tt === 'security_audit') {
        const parsed = parseSecurityAuditTargetRef(task.target_ref);
        setAuditScope(parsed.scope);
        setAuditGroupIds(parsed.group_ids ?? []);
        setAuditHostIds(parsed.host_ids ?? []);
        setAuditPlaybookId(parsed.playbook_id ?? 0);
      } else {
        setAuditScope('all');
        setAuditGroupIds([]);
        setAuditHostIds([]);
        setAuditPlaybookId(0);
      }
      setCheckMode(task.check_mode);
      setExtraVars(task.extra_vars || '');
      setCronExpr(task.cron_expr || '0 2 * * *');
      setEnabled(task.enabled);
      setMisfirePolicy(task.misfire_policy || 'skip');
      setNotifyPolicy(task.notify_policy || 'on_failure');
      setNotifyDesktop(task.notify_desktop);
      setChannelIds(task.channel_ids ?? []);
    } else if (defaultTargetType === 'security_audit') {
      const parsed = defaultSecurityTarget ?? { scope: 'all' };
      setName(t('schedules.targetTypeSecurityAudit'));
      setTargetType('security_audit');
      setTargetRef(formatSecurityAuditTargetRef(parsed));
      setAuditScope(parsed.scope);
      setAuditGroupIds(parsed.group_ids ?? []);
      setAuditHostIds(parsed.host_ids ?? []);
      setAuditPlaybookId(parsed.playbook_id ?? 0);
      setCheckMode(false);
      setExtraVars('');
      setCronExpr('0 2 * * *');
      setEnabled(true);
      setMisfirePolicy('skip');
      setNotifyPolicy('on_failure');
      setNotifyDesktop(true);
      setChannelIds([]);
    } else {
      const initialProject = defaultProjectId ?? projects[0]?.id;
      const projName = projects.find((p) => p.id === initialProject)?.name;
      setName(projName ? `${projName}` : '');
      setTargetType('playbook');
      setTargetRef(initialProject ? String(initialProject) : '');
      setAuditScope('all');
      setAuditGroupIds([]);
      setAuditHostIds([]);
      setAuditPlaybookId(0);
      setCheckMode(false);
      setExtraVars('');
      setCronExpr('0 2 * * *');
      setEnabled(true);
      setMisfirePolicy('skip');
      setNotifyPolicy('on_failure');
      setNotifyDesktop(true);
      setChannelIds([]);
    }
  }, [open, task, defaultProjectId, defaultTargetType, defaultSecurityTarget, projects, t]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [open, busy, onClose]);

  if (!open) return null;

  const toggleChannel = (id: number) => {
    setChannelIds((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]));
  };

  const currentAuditTarget: SecurityAuditTargetRef = {
    ...(auditScope === 'groups'
      ? { scope: 'groups', group_ids: auditGroupIds }
      : auditScope === 'hosts'
        ? { scope: 'hosts', host_ids: auditHostIds }
        : { scope: 'all' }),
    ...(auditPlaybookId > 0 ? { playbook_id: auditPlaybookId } : {}),
  };

  const auditTargetValidationKey =
    targetType === 'security_audit' ? validateSecurityAuditTarget(currentAuditTarget) : '';

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (targetType === 'security_audit' && auditTargetValidationKey) {
      setError(t(auditTargetValidationKey, { max: MAX_SECURITY_AUDIT_HOSTS }));
      return;
    }
    setBusy(true);
    setError('');
    const resolvedRef =
      targetType === 'security_audit'
        ? formatSecurityAuditTargetRef(currentAuditTarget)
        : targetRef;
    const input: ScheduledTaskInput = {
      name: name.trim(),
      enabled,
      cron_expr: cronExpr.trim(),
      target_type: targetType,
      target_ref: resolvedRef,
      check_mode: targetType === 'security_audit' ? false : checkMode,
      extra_vars: targetType === 'security_audit' ? '' : extraVars,
      misfire_policy: misfirePolicy,
      notify_policy: notifyPolicy,
      notify_desktop: notifyDesktop,
      channel_ids: channelIds,
    };
    try {
      if (task) {
        await api.schedules.updateTask(task.id, input);
      } else {
        await api.schedules.createTask(input);
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-overlay" onClick={() => { if (!busy) onClose(); }}>
      <section
        className="modal schedule-modal-wide"
        role="dialog"
        aria-modal="true"
        aria-labelledby="schedule-task-modal-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="schedule-task-modal-title">
            {task ? t('schedules.editTask') : t('schedules.createTask')}
          </h2>
          <button type="button" className="modal-close" disabled={busy} aria-label={t('common.close')} onClick={onClose}>
            ✕
          </button>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="schedule-modal-form">
          <div className="schedule-form-grid">
            <label className="form-group">
              <span className="form-label">{t('schedules.fieldName')}</span>
              <input
                type="text"
                required
                className="form-input"
                disabled={busy}
                placeholder={t('schedules.fieldNamePlaceholder')}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>

            <label className="form-group">
              <span className="form-label">{t('schedules.fieldTargetType')}</span>
              <select
                className="form-input"
                disabled={busy}
                value={targetType}
                onChange={(e) => {
                  const next = e.target.value as ScheduledTargetType;
                  setTargetType(next);
                  if (next === 'playbook' && !targetRef && projects[0]?.id) {
                    setTargetRef(String(projects[0].id));
                  }
                }}
              >
                <option value="playbook">{t('schedules.targetTypePlaybook')}</option>
                <option value="security_audit">{t('schedules.targetTypeSecurityAudit')}</option>
              </select>
            </label>

            {targetType === 'playbook' ? (
              <>
                <label className="form-group">
                  <span className="form-label">{t('schedules.fieldProject')}</span>
                  <select
                    className="form-input"
                    required
                    disabled={busy}
                    value={targetRef}
                    onChange={(e) => setTargetRef(e.target.value)}
                  >
                    <option value="">{t('schedules.selectProject')}</option>
                    {projects.map((p) => (
                      <option key={p.id} value={String(p.id)}>
                        {p.name} (#{p.id})
                      </option>
                    ))}
                  </select>
                </label>

                <label className="form-group">
                  <span className="form-label">{t('schedules.fieldExecMode')}</span>
                  <select
                    className="form-input"
                    disabled={busy}
                    value={checkMode ? 'check' : 'run'}
                    onChange={(e) => setCheckMode(e.target.value === 'check')}
                  >
                    <option value="run">{t('schedules.modeRun')}</option>
                    <option value="check">{t('schedules.modeCheck')}</option>
                  </select>
                </label>
              </>
            ) : (
              <>
                <label className="form-group">
                  <span className="form-label">{t('schedules.securityScopeLabel')}</span>
                  <select
                    className="form-input"
                    disabled={busy}
                    value={auditScope}
                    onChange={(e) => setAuditScope(e.target.value as SecurityAuditScope)}
                  >
                    <option value="all">{t('security.scopeAll')}</option>
                    <option value="groups">{t('security.scopeGroups')}</option>
                    <option value="hosts">{t('security.scopeHosts')}</option>
                  </select>
                </label>

                <label className="form-group">
                  <span className="form-label">{t('schedules.securityModeLabel')}</span>
                  <select
                    className="form-input"
                    disabled={busy}
                    value={auditPlaybookId > 0 ? String(auditPlaybookId) : '0'}
                    onChange={(e) => setAuditPlaybookId(Number(e.target.value) || 0)}
                  >
                    <option value="0">{t('schedules.securityModeBuiltin')}</option>
                    {projects.map((p) => (
                      <option key={p.id} value={String(p.id)}>
                        {p.name} (#{p.id})
                      </option>
                    ))}
                  </select>
                </label>
              </>
            )}
          </div>

          {targetType === 'security_audit' && auditScope === 'groups' && (
            <div className="form-group">
              <span className="form-label">{t('security.scopeGroups')}</span>
              {groups.length === 0 ? (
                <p className="form-hint" style={{ margin: 0 }}>{t('security.noGroupsHint')}</p>
              ) : (
                <div className="schedule-channel-checklist">
                  {groups.map((g) => (
                    <label key={g.id} className={`schedule-channel-chip ${auditGroupIds.includes(g.id) ? 'selected' : ''}`}>
                      <input
                        type="checkbox"
                        disabled={busy}
                        checked={auditGroupIds.includes(g.id)}
                        onChange={() =>
                          setAuditGroupIds((prev) =>
                            prev.includes(g.id) ? prev.filter((id) => id !== g.id) : [...prev, g.id],
                          )
                        }
                      />
                      <span>{g.name}</span>
                    </label>
                  ))}
                </div>
              )}
            </div>
          )}

          {targetType === 'security_audit' && auditScope === 'hosts' && (
            <div className="form-group">
              <span className="form-label">{t('security.scopeHosts')}</span>
              {hosts.length === 0 ? (
                <p className="form-hint" style={{ margin: 0 }}>{t('security.noHostsHint')}</p>
              ) : (
                <div className="schedule-channel-checklist" style={{ maxHeight: '140px', overflowY: 'auto' }}>
                  {hosts.map((h) => (
                    <label key={h.id} className={`schedule-channel-chip ${auditHostIds.includes(h.id) ? 'selected' : ''}`}>
                      <input
                        type="checkbox"
                        disabled={busy}
                        checked={auditHostIds.includes(h.id)}
                        onChange={() =>
                          setAuditHostIds((prev) =>
                            prev.includes(h.id) ? prev.filter((id) => id !== h.id) : [...prev, h.id],
                          )
                        }
                      />
                      <span>{h.name ? `${h.name} (${h.ip})` : h.ip}</span>
                    </label>
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="form-group">
            <span className="form-label">{t('schedules.cronBuilderLabel')}</span>
            <CronBuilder value={cronExpr} onChange={setCronExpr} disabled={busy} onValidityChange={setCronValid} />
          </div>

          {targetType === 'playbook' && (
            <label className="form-group">
              <span className="form-label">{t('schedules.fieldExtraVars')}</span>
              <textarea
                className="form-input schedule-mono-textarea"
                rows={3}
                disabled={busy}
                spellCheck={false}
                autoComplete="off"
                placeholder={t('schedules.fieldExtraVarsPlaceholder')}
                value={extraVars}
                onChange={(e) => setExtraVars(e.target.value)}
              />
            </label>
          )}

          <div className="schedule-form-grid">
            <label className="form-group">
              <span className="form-label">{t('schedules.fieldMisfire')}</span>
              <select
                className="form-input"
                disabled={busy}
                value={misfirePolicy}
                onChange={(e) => setMisfirePolicy(e.target.value as MisfirePolicy)}
              >
                <option value="skip">{t('schedules.misfireSkip')}</option>
                <option value="run_once">{t('schedules.misfireRunOnce')}</option>
              </select>
            </label>

            <label className="form-group">
              <span className="form-label">{t('schedules.fieldNotifyPolicy')}</span>
              <select
                className="form-input"
                disabled={busy}
                value={notifyPolicy}
                onChange={(e) => setNotifyPolicy(e.target.value as NotifyPolicy)}
              >
                <option value="none">{t('schedules.notifyNone')}</option>
                <option value="on_failure">{t('schedules.notifyOnFailure')}</option>
                <option value="on_change_or_failure">{t('schedules.notifyOnChangeOrFailure')}</option>
                <option value="always">{t('schedules.notifyAlways')}</option>
              </select>
              {targetType === 'security_audit' && (
                <span className="form-hint" style={{ marginTop: '4px' }}>{t('schedules.securityNotifyHint')}</span>
              )}
            </label>
          </div>

          <div className="schedule-switches-row">
            <label className="terminal-check">
              <input type="checkbox" disabled={busy} checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
              <span>{t('schedules.fieldEnableNow')}</span>
            </label>
            <label className="terminal-check">
              <input
                type="checkbox"
                disabled={busy}
                checked={notifyDesktop}
                onChange={(e) => setNotifyDesktop(e.target.checked)}
              />
              <span>{t('schedules.fieldNotifyDesktop')}</span>
            </label>
          </div>

          <div className="form-group" style={{ marginTop: '12px' }}>
            <span className="form-label">{t('schedules.fieldChannels')}</span>
            {channels.length === 0 ? (
              <p className="form-hint" style={{ margin: 0 }}>{t('schedules.noChannelsHint')}</p>
            ) : (
              <div className="schedule-channel-checklist">
                {channels.map((ch) => (
                  <label key={ch.id} className={`schedule-channel-chip ${channelIds.includes(ch.id) ? 'selected' : ''}`}>
                    <input
                      type="checkbox"
                      disabled={busy}
                      checked={channelIds.includes(ch.id)}
                      onChange={() => toggleChannel(ch.id)}
                    />
                    <span>{ch.name}</span>
                    <span className="badge badge-secondary">{t(`schedules.kind.${ch.kind}`)}</span>
                    {!ch.enabled && <span className="badge badge-warning">{t('schedules.paused')}</span>}
                  </label>
                ))}
              </div>
            )}
          </div>

          {error && (
            <p className="schedule-form-error" role="alert">
              {error}
            </p>
          )}

          <div className="form-actions">
            <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
              {t('common.cancel')}
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              disabled={
                busy ||
                !cronValid ||
                (targetType === 'playbook' ? !targetRef : Boolean(auditTargetValidationKey))
              }
            >
              {busy ? t('common.loading') : t('common.save')}
            </button>
          </div>
        </form>
      </section>
    </div>
  );
}
