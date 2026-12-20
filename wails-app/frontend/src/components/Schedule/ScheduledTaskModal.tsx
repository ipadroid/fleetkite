import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import {
  api,
  type AuditPlanRelease,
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
  findAuditPlanRelease,
  formatSecurityAuditTargetRef,
  invalidAuditTarget,
  MAX_SECURITY_AUDIT_HOSTS,
  parseSecurityAuditTargetRef,
  securityAuditInlineMessage,
  type SecurityAuditReleaseState,
  validateAuditPlanReleaseSelection,
  validateSecurityAuditTarget,
} from '../../services/security-audit-utils';
import { AuditReleasePanel } from '../SecurityAudit/AuditReleasePanel';
import { CronBuilder } from './CronBuilder';

function modeSafeTargetRef(ref: SecurityAuditTargetRef): string {
  try {
    return formatSecurityAuditTargetRef(ref);
  } catch {
    return '';
  }
}

interface ScheduledTaskModalProps {
  open: boolean;
  task: ScheduledTask | null;
  defaultProjectId?: number;
  defaultTargetType?: ScheduledTargetType;
  defaultSecurityTarget?: SecurityAuditTargetRef;
  lockTargetType?: boolean;
  lockProject?: boolean;
  projects: Project[];
  groups: Group[];
  hosts: Host[];
  channels: NotificationChannel[];
  channelsLoading?: boolean;
  channelsError?: string;
  onRetryChannels?: () => void;
  onClose: () => void;
  onSaved: () => void;
}

export function ScheduledTaskModal({
  open,
  task,
  defaultProjectId,
  defaultTargetType,
  defaultSecurityTarget,
  lockTargetType = false,
  lockProject = false,
  projects,
  groups,
  hosts,
  channels,
  channelsLoading = false,
  channelsError = '',
  onRetryChannels,
  onClose,
  onSaved,
}: ScheduledTaskModalProps) {
  const { t, language } = useI18n();
  const en = language === 'en';
  const [name, setName] = useState('');
  const [targetType, setTargetType] = useState<ScheduledTargetType>('playbook');
  const [targetRef, setTargetRef] = useState('');
  const [auditScope, setAuditScope] = useState<SecurityAuditScope>('all');
  const [auditGroupIds, setAuditGroupIds] = useState<number[]>([]);
  const [auditHostIds, setAuditHostIds] = useState<number[]>([]);
  const [auditReleaseId, setAuditReleaseId] = useState<number>(0);
  const [targetInvalid, setTargetInvalid] = useState(false);
  const [releases, setReleases] = useState<AuditPlanRelease[]>([]);
  const [releasesState, setReleasesState] = useState<SecurityAuditReleaseState>('loading');
  const [releasesError, setReleasesError] = useState('');
  const [releasesReloadTick, setReleasesReloadTick] = useState(0);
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

  // 使用稳定字符串键避免父组件重渲染时因新对象引用重置用户已编辑的表单状态
  const defaultSecurityTargetKey = useMemo(
    () => (defaultSecurityTarget ? JSON.stringify(defaultSecurityTarget) : ''),
    [defaultSecurityTarget],
  );

  useEffect(() => {
    if (!open) return;
    setError('');
    if (task) {
      setName(task.name);
      const tt = task.target_type || 'playbook';
      setTargetType(tt);
      setTargetRef(task.target_ref);
      if (tt === 'security_audit') {
        if (invalidAuditTarget(task.target_ref)) {
          setTargetInvalid(true);
          setAuditScope('all');
          setAuditGroupIds([]);
          setAuditHostIds([]);
          setAuditReleaseId(0);
        } else {
          setTargetInvalid(false);
          const parsed = parseSecurityAuditTargetRef(task.target_ref);
          setAuditScope(parsed.scope);
          setAuditGroupIds(parsed.group_ids ?? []);
          setAuditHostIds(parsed.host_ids ?? []);
          setAuditReleaseId(parsed.release_id ?? 0);
        }
      } else {
        setTargetInvalid(false);
        setAuditScope('all');
        setAuditGroupIds([]);
        setAuditHostIds([]);
        setAuditReleaseId(0);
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
      const incoming = defaultSecurityTarget ?? { scope: 'all' };
      const invalidTarget = invalidAuditTarget(incoming);
      setTargetInvalid(invalidTarget);
      setName(t('schedules.targetTypeSecurityAudit'));
      setTargetType('security_audit');
      if (invalidTarget) {
        setTargetRef('');
        setAuditScope('all');
        setAuditGroupIds([]);
        setAuditHostIds([]);
        setAuditReleaseId(0);
      } else {
        setTargetRef(modeSafeTargetRef(incoming));
        setAuditScope(incoming.scope);
        setAuditGroupIds(incoming.group_ids ?? []);
        setAuditHostIds(incoming.host_ids ?? []);
        setAuditReleaseId(incoming.release_id ?? 0);
      }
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
      setTargetInvalid(false);
      setName(projName ? `${projName}` : '');
      setTargetType('playbook');
      setTargetRef(initialProject ? String(initialProject) : '');
      setAuditScope('all');
      setAuditGroupIds([]);
      setAuditHostIds([]);
      setAuditReleaseId(0);
      setCheckMode(false);
      setExtraVars('');
      setCronExpr('0 2 * * *');
      setEnabled(true);
      setMisfirePolicy('skip');
      setNotifyPolicy('on_failure');
      setNotifyDesktop(true);
      setChannelIds([]);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, task, defaultProjectId, defaultTargetType, defaultSecurityTargetKey, projects, t]);

  const retryReleases = useCallback(() => {
    setReleasesReloadTick((tick) => tick + 1);
  }, []);

  useEffect(() => {
    if (!open) return;
    let active = true;
    setReleasesState('loading');
    setReleasesError('');
    void (async () => {
      try {
        const list = await api.security.auditPlans().ListAuditPlanReleases();
        if (!active) return;
        setReleases(Array.isArray(list) ? list : []);
        setReleasesState('loaded');
      } catch (err) {
        if (!active) return;
        setReleases([]);
        setReleasesError(String(err));
        setReleasesState('error');
      }
    })();
    return () => { active = false; };
  }, [open, releasesReloadTick]);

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
    ...(auditReleaseId > 0 ? { release_id: auditReleaseId } : {}),
  };

  const selectedRelease = findAuditPlanRelease(releases, auditReleaseId);
  const releaseValidationKey = auditReleaseId > 0
    ? validateAuditPlanReleaseSelection(auditReleaseId, releases, releasesState, false)
    : '';
  const auditTargetValidationKey = targetType === 'security_audit'
    ? (targetInvalid
      ? 'security.errorInvalidTarget'
      : (validateSecurityAuditTarget(currentAuditTarget) || releaseValidationKey))
    : '';
  const auditTargetErrorMessage = auditTargetValidationKey
    ? (securityAuditInlineMessage(auditTargetValidationKey, en) || t(auditTargetValidationKey, { max: MAX_SECURITY_AUDIT_HOSTS }))
    : '';
  const missingRelease = auditReleaseId > 0 && !selectedRelease;
  const auditModeValue = auditReleaseId > 0 ? `release:${auditReleaseId}` : '0';

  const lockedProjectRef =
    targetType === 'playbook' && lockProject && defaultProjectId
      ? String(defaultProjectId)
      : targetRef;

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (targetType === 'security_audit' && auditTargetValidationKey) {
      setError(auditTargetErrorMessage);
      return;
    }
    setBusy(true);
    setError('');
    const resolvedRef =
      targetType === 'security_audit'
        ? formatSecurityAuditTargetRef(currentAuditTarget)
        : lockedProjectRef;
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
                disabled={busy || lockTargetType}
                value={targetType}
                onChange={(e) => {
                  if (lockTargetType) return;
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
                    disabled={busy || lockProject}
                    value={lockedProjectRef}
                    onChange={(e) => {
                      if (lockProject) return;
                      setTargetRef(e.target.value);
                    }}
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
                    disabled={busy || targetInvalid}
                    value={auditScope}
                    onChange={(e) => { setAuditScope(e.target.value as SecurityAuditScope); setError(''); }}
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
                    disabled={busy || targetInvalid}
                    value={auditModeValue}
                    onChange={(e) => {
                      const value = e.target.value;
                      setError('');
                      if (value.startsWith('release:')) {
                        setAuditReleaseId(Number(value.slice('release:'.length)) || 0);
                      } else {
                        setAuditReleaseId(0);
                      }
                    }}
                  >
                    <option value="0">{t('schedules.securityModeBuiltin')}</option>
                    {(releases.length > 0 || missingRelease) && (
                      <optgroup label={en ? 'Published audit plans' : '已发布体检方案'}>
                        {releases.map((release) => (
                          <option key={`release-${release.id}`} value={`release:${release.id}`}>
                            {release.name} (#{release.id})
                          </option>
                        ))}
                        {missingRelease && (
                          <option value={`release:${auditReleaseId}`}>
                            {releasesState === 'loading'
                              ? (en ? `Version #${auditReleaseId} (loading…)` : `版本 #${auditReleaseId}（加载中…）`)
                              : (en ? `Version #${auditReleaseId} (missing)` : `版本 #${auditReleaseId}（缺失）`)}
                          </option>
                        )}
                      </optgroup>
                    )}
                  </select>
                </label>
              </>
            )}
          </div>

          {targetType === 'security_audit' && !targetInvalid && auditReleaseId > 0 && (
            <div className="security-release-detail">
              {selectedRelease && releasesState === 'loaded' && !releaseValidationKey ? (
                <AuditReleasePanel
                  en={en}
                  release={selectedRelease}
                  hint={en
                    ? 'This task is bound to the fixed published version. Draft edits will not affect scheduled runs, and a missing version blocks submission instead of falling back.'
                    : '此任务绑定固定的已发布版本；草稿修改不会影响定时运行，版本缺失时会阻止提交，不会自动回退。'}
                />
              ) : releasesState === 'loading' ? (
                <AuditReleasePanel
                  en={en}
                  missingId={auditReleaseId}
                  loadingMessage={en ? 'Loading published plan versions…' : '正在加载已发布体检方案版本…'}
                />
              ) : (
                <>
                  <AuditReleasePanel
                    en={en}
                    missingId={auditReleaseId}
                    errorMessage={securityAuditInlineMessage(releaseValidationKey, en) || auditTargetErrorMessage || (en ? 'The selected published plan version is unavailable.' : '所选已发布体检方案版本不可用。')}
                  />
                  {releasesError && (
                    <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap', marginTop: '6px' }}>
                      <p className="audit-release-hint" style={{ margin: 0 }}>
                        {en ? `Could not load published versions: ${releasesError}` : `无法加载已发布版本：${releasesError}`}
                      </p>
                      <button
                        type="button"
                        className="btn btn-secondary btn-sm"
                        disabled={busy}
                        onClick={retryReleases}
                      >
                        {en ? 'Retry' : '重试'}
                      </button>
                    </div>
                  )}
                </>
              )}
            </div>
          )}

          {targetType === 'security_audit' && !targetInvalid && auditScope === 'groups' && (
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

          {targetType === 'security_audit' && !targetInvalid && auditScope === 'hosts' && (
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
            {channelsError ? (
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                <p className="schedule-form-error" role="alert" style={{ margin: 0 }}>
                  {en ? `Could not load notification channels: ${channelsError}` : `无法加载通知渠道：${channelsError}`}
                </p>
                {onRetryChannels && (
                  <button
                    type="button"
                    className="btn btn-secondary btn-sm"
                    disabled={busy || channelsLoading}
                    onClick={onRetryChannels}
                  >
                    {channelsLoading ? t('common.loading') : (en ? 'Retry' : '重试')}
                  </button>
                )}
              </div>
            ) : channelsLoading ? (
              <p className="form-hint" style={{ margin: 0 }}>{t('common.loading')}</p>
            ) : channels.length === 0 ? (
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

          {(error || (targetType === 'security_audit' ? auditTargetErrorMessage : '')) && (
            <p className="schedule-form-error" role="alert">
              {error || auditTargetErrorMessage}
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
                (targetType === 'playbook' ? !lockedProjectRef : Boolean(auditTargetValidationKey))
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
