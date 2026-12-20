import { useEffect, useMemo, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import {
  api,
  type AuditPlanDocument,
  type AuditPlanRelease,
  type Host,
  type ManagedPlugin,
  type SecurityAuditReport,
} from '../../services/api';
import { AuditPlanEditor } from './AuditPlanEditor';
import { AuditPlanDependencies } from './AuditPlanDependencies';
import {
  buildAuditPlanSaveChoices,
  extractAuditPlanPlayName,
  formatAuditPlanError,
  makeUniqueAuditPlanName,
  resolveAuditPlanDialogInitMode,
  rewriteAuditPlanPlayName,
  sanitizeAuditPins,
  saveAndPublishAuditPlan,
  type AuditPlanTemplateKind,
} from './auditPlanReleases';
import './AuditPlanDialog.css';
import './AuditPlanReleases.css';

export type AuditPlanDialogProps = {
  hosts: Host[];
  planId?: number;
  template?: AuditPlanTemplateKind;
  releaseId?: number;
  onClose: () => void;
  onReport: (report: SecurityAuditReport) => void;
  onReleasesChanged?: () => void;
  onUse?: (release: AuditPlanRelease) => void;
};

const emptyPlan: AuditPlanDocument = { id: 0, source: '', name: '', pins: {} };

const TEMPLATE_LABELS: Record<AuditPlanTemplateKind, { zh: string; en: string }> = {
  quick: { zh: '快速模板 · 8 项', en: 'Quick · 8 checks' },
  standard: { zh: '标准模板 · 16 项', en: 'Standard · 16 checks' },
  production: { zh: '生产模板 · 24 项', en: 'Production · 24 checks' },
};

export function AuditPlanDialog({
  hosts,
  planId,
  template,
  releaseId,
  onClose,
  onReport,
  onReleasesChanged,
  onUse,
}: AuditPlanDialogProps) {
  const { language, t } = useI18n();
  const en = language === 'en';
  const dialog = useRef<HTMLDialogElement>(null);
  const initMode = resolveAuditPlanDialogInitMode({ planId, releaseId, template });

  const [existingNames, setExistingNames] = useState<string[]>([]);
  const [plugins, setPlugins] = useState<ManagedPlugin[]>([]);
  const [base, setBase] = useState<AuditPlanDocument>(emptyPlan);
  const [pins, setPins] = useState<Record<string, string>>({});
  const [source, setSource] = useState('');
  const [initial, setInitial] = useState('');
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [hostId, setHostId] = useState(0);
  const [busy, setBusy] = useState(true);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [confirm, setConfirm] = useState<'delete' | 'discard' | 'revert' | null>(null);
  const [releases, setReleases] = useState<AuditPlanRelease[]>([]);
  const [releasesBusy, setReleasesBusy] = useState(true);
  const [releasesError, setReleasesError] = useState('');
  const [showAllReleases, setShowAllReleases] = useState(false);
  const [invalidEdit, setInvalidEdit] = useState(false);
  const [revision, setRevision] = useState(0);

  const dirty = invalidEdit || source !== initial || Object.keys(choices).length > 0;
  const locked = busy || confirm !== null;

  const visibleReleases = useMemo(() => {
    if (base.id > 0 && !showAllReleases) {
      return releases.filter(item => item.plan_id === base.id);
    }
    return releases.filter(item => item.plan_id > 0);
  }, [base.id, releases, showAllReleases]);

  function load(
    doc: AuditPlanDocument,
    text = doc.source,
    nextPins?: Record<string, string>,
    baseline = text,
  ) {
    setRevision(n => n + 1);
    setInvalidEdit(false);
    setBase(doc);
    setPins(sanitizeAuditPins(nextPins ?? doc.pins));
    setSource(text);
    setInitial(baseline);
    setChoices({});
    setNotice('');
    setHostId(0);
    setError('');
  }

  function rememberName(name: string) {
    const trimmed = name.trim();
    if (!trimmed) return;
    setExistingNames(old => (old.includes(trimmed) ? old : [...old, trimmed]));
  }

  useEffect(() => {
    const el = dialog.current!;
    if (!el.open) el.showModal();
    let active = true;
    const currentInit = resolveAuditPlanDialogInitMode({ planId, releaseId, template });

    async function init() {
      setBusy(true);
      setError('');
      setNotice('');
      setConfirm(null);
      try {
        const bridge = api.security.auditPlans();
        // 仅用于生成副本名称时避开重名，不在弹框内提供切换列表。
        const plansPromise = bridge.ListAuditPlans().catch(() => []);
        if (currentInit.mode === 'plan') {
          const [doc, list] = await Promise.all([
            bridge.GetAuditPlan(currentInit.id),
            plansPromise,
          ]);
          if (!active) return;
          setExistingNames(list.map(item => item.name));
          load(doc, doc.source);
        } else if (currentInit.mode === 'release') {
          const [doc, list] = await Promise.all([
            bridge.GetAuditPlanRelease(currentInit.id),
            plansPromise,
          ]);
          if (!active) return;
          if (!doc || typeof doc.source !== 'string') {
            throw new Error(en ? 'Released plan source is unavailable' : '无法读取已发布方案内容');
          }
          const names = list.map(item => item.name);
          setExistingNames(names);
          const originalName = extractAuditPlanPlayName(doc.source) || doc.name;
          const copyName = makeUniqueAuditPlanName(originalName, names, en, `v${currentInit.id}`);
          const renamedSource = rewriteAuditPlanPlayName(doc.source, copyName);
          load(emptyPlan, renamedSource, sanitizeAuditPins(doc.pins), renamedSource);
          setNotice(en
            ? `Prepared a new copy from published version #${currentInit.id}. Its plugin pins are kept; saving creates a new draft without changing the original plan.`
            : `已从发布版本 #${currentInit.id} 准备独立副本并保留插件版本锁。保存将创建新草稿，不会覆盖原方案或已发布版本。`);
        } else {
          const [rawSource, list] = await Promise.all([
            bridge.NewAuditBaseline(en, currentInit.template),
            plansPromise,
          ]);
          if (!active) return;
          const names = list.map(item => item.name);
          setExistingNames(names);
          const originalName = extractAuditPlanPlayName(rawSource);
          const copyName = makeUniqueAuditPlanName(originalName, names, en);
          const renamedSource = rewriteAuditPlanPlayName(rawSource, copyName);
          load(emptyPlan, renamedSource, {}, renamedSource);
          if (currentInit.template === 'production') {
            setNotice(en
              ? 'Eight optional checks start disabled. Review the target and permissions before enabling each one.'
              : '新增八项默认关闭。启用前请逐项确认检查目标和读取权限。');
          }
        }
      } catch (err) {
        if (active) setError(formatAuditPlanError(err, en));
      } finally {
        if (active) setBusy(false);
      }
    }

    void init();
    void (async () => {
      setReleasesBusy(true);
      try {
        const list = await api.security.auditPlans().ListAuditPlanReleases();
        if (!active) return;
        setReleases(Array.isArray(list) ? list : []);
        setReleasesError('');
      } catch (err) {
        if (active) setReleasesError(String(err));
      } finally {
        if (active) setReleasesBusy(false);
      }
    })();
    // 插件目录异常不应阻塞内置方案的编辑与保存。
    void api.plugins.list().then(installed => {
      if (active) setPlugins(installed.plugins ?? []);
    }).catch(() => { if (active) setPlugins([]); });

    return () => {
      active = false;
      if (el.open) el.close();
    };
  }, [planId, releaseId, template]);

  function close() {
    if (busy) return;
    if (confirm) setConfirm(null);
    else if (dirty) setConfirm('discard');
    else onClose();
  }

  async function perform(action: () => Promise<void>) {
    if (busy) return;
    setNotice('');
    setBusy(true);
    setError('');
    setConfirm(null);
    try {
      await action();
    } catch (err) {
      setError(formatAuditPlanError(err, en));
    } finally {
      setBusy(false);
    }
  }

  async function refreshReleases() {
    if (releasesBusy) return;
    setReleasesBusy(true);
    try {
      const list = await api.security.auditPlans().ListAuditPlanReleases();
      setReleases(Array.isArray(list) ? list : []);
      setReleasesError('');
    } catch (err) {
      setReleasesError(String(err));
    } finally {
      setReleasesBusy(false);
    }
  }

  function applySavedDraft(saved: AuditPlanDocument) {
    rememberName(saved.name);
    load(saved, saved.source);
  }

  function saveDraftOnly() {
    return perform(async () => {
      const payloadChoices = buildAuditPlanSaveChoices(source, base.id, base.pins, pins, choices);
      const saved = await api.security.auditPlans().SaveAuditPlan(base, source, payloadChoices);
      applySavedDraft(saved);
      setNotice(en
        ? `Draft #${saved.id} (${saved.name}) saved and checked offline.`
        : `草稿 #${saved.id}（${saved.name}）已通过离线检查并保存。`);
    });
  }

  function saveAndUse() {
    if (busy || invalidEdit || !source) return;
    return perform(async () => {
      const bridge = api.security.auditPlans();
      const result = await saveAndPublishAuditPlan({
        bridge,
        base,
        source,
        workingPins: pins,
        choices,
        dirty,
        onSaved: saved => applySavedDraft(saved),
        onPublished: release => {
          setReleases(old => [release, ...old.filter(item => item.id !== release.id)]);
        },
      });
      if (!result.ok) {
        if (result.stage === 'publish') {
          const detail = formatAuditPlanError(result.error, en);
          setError(en
            ? `Draft #${result.saved.id} (${result.saved.name}) is saved, but publishing the fixed version failed: ${detail}. Click "Save and use" to retry.`
            : `草稿 #${result.saved.id}（${result.saved.name}）已保存，但发布固定版本失败：${detail}。可再次点击「保存并使用」重试。`);
          return;
        }
        setError(formatAuditPlanError(result.error, en));
        return;
      }
      setNotice(en
        ? `Published fixed version #${result.release.id} · ${result.release.name}.`
        : `已发布固定版本 #${result.release.id} · ${result.release.name}。`);
      onReleasesChanged?.();
      onUse?.(result.release);
    });
  }

  function revertChanges() {
    return perform(async () => {
      if (base.id > 0) {
        const fresh = await api.security.auditPlans().GetAuditPlan(base.id);
        load(fresh, fresh.source);
      } else {
        load(emptyPlan, initial, pins, initial);
      }
    });
  }

  function copyCurrentPlan() {
    const currentName = extractAuditPlanPlayName(source) || base.name;
    const copyName = makeUniqueAuditPlanName(currentName, existingNames, en);
    const renamedSource = rewriteAuditPlanPlayName(source, copyName);
    const copiedPins = { ...pins };
    load(emptyPlan, renamedSource, copiedPins);
    setNotice(en
      ? `Created a new draft copy "${copyName}" with its plugin pins preserved. Save to store it as a separate plan.`
      : `已创建独立副本「${copyName}」并保留插件版本锁。保存后将作为新方案草稿。`);
  }

  function openReleaseCopy(release: AuditPlanRelease) {
    return perform(async () => {
      const doc = await api.security.auditPlans().GetAuditPlanRelease(release.id);
      if (!doc || typeof doc.source !== 'string') {
        throw new Error(en ? 'Released plan source is unavailable' : '无法读取已发布方案内容');
      }
      const originalName = extractAuditPlanPlayName(doc.source) || release.name;
      const copyName = makeUniqueAuditPlanName(originalName, existingNames, en, `v${release.id}`);
      const renamedSource = rewriteAuditPlanPlayName(doc.source, copyName);
      load(emptyPlan, renamedSource, sanitizeAuditPins(doc.pins));
      setNotice(en
        ? `Opened published version #${release.id} (${release.name}) as a new copy "${copyName}". Plugin pins are preserved; the original plan and published version are unchanged.`
        : `已打开版本 #${release.id}（${release.name}）的独立副本「${copyName}」并保留插件版本锁。原方案与已发布版本不会被覆盖。`);
    });
  }

  function removeDraft() {
    return perform(async () => {
      const target = base;
      await api.security.auditPlans().DeleteAuditPlan(target);
      setExistingNames(old => old.filter(name => name !== target.name));
      onClose();
    });
  }

  const dialogTitle = base.id > 0
    ? (en ? 'Edit Audit Plan' : '编辑体检方案')
    : initMode.mode === 'release'
      ? (en ? 'Copy from Published Version' : '从版本新建方案')
      : (en ? 'New Audit Plan' : '新建体检方案');

  return (
    <dialog
      ref={dialog}
      className="modal audit-workbench"
      aria-labelledby="audit-plan-title"
      onCancel={e => {
        e.preventDefault();
        close();
      }}
    >
      <header className="modal-header audit-workbench-header">
        <div className="audit-workbench-title-group">
          <h2 id="audit-plan-title" className="modal-title">{dialogTitle}</h2>
          {base.id > 0 && <span className="audit-release-id">#{base.id}</span>}
          {base.id === 0 && initMode.mode === 'template' && (
            <span className="audit-release-id">
              {en ? TEMPLATE_LABELS[initMode.template].en : TEMPLATE_LABELS[initMode.template].zh}
            </span>
          )}
          {base.id === 0 && initMode.mode === 'release' && (
            <span className="audit-release-id">
              {en ? `From #${initMode.id}` : `源自 #${initMode.id}`}
            </span>
          )}
          {dirty && (
            <span className="audit-workbench-dirty-badge">
              {en ? 'Unsaved' : '未保存'}
            </span>
          )}
        </div>
        <button
          type="button"
          className="modal-close"
          aria-label={en ? 'Close' : '关闭'}
          disabled={busy}
          onClick={close}
        >
          ×
        </button>
      </header>

      <div className="audit-workbench-body">
        <p className="form-hint audit-workbench-hint">
          {en
            ? 'Saving validates offline only. "Save and use" saves the draft and publishes an immutable fixed version without running commands.'
            : '保存仅做离线检查。「保存并使用」会先保存草稿再发布为固定版本，不会运行任何命令。'}
        </p>

        {initial || source || !busy ? (
          <AuditPlanEditor
            key={revision}
            onInvalidEdit={setInvalidEdit}
            source={source}
            onChange={value => {
              setSource(value);
              setError('');
              setNotice('');
              setHostId(0);
            }}
            disabled={locked}
          />
        ) : null}

        <AuditPlanDependencies
          source={source}
          pins={pins}
          plugins={plugins}
          choices={choices}
          onChange={value => {
            setChoices(value);
            setNotice('');
          }}
          disabled={locked || invalidEdit}
        />

        <details className="audit-workbench-details">
          <summary className="audit-workbench-details-summary">
            <span>{en ? 'Single-host read-only trial' : '单机只读试跑'}</span>
            <span className="audit-workbench-details-meta">
              {!base.id || dirty
                ? (en ? 'Save draft first' : '需先保存草稿')
                : (en ? 'Optional verification' : '可选验证')}
            </span>
          </summary>
          <div className="audit-workbench-details-body">
            <p className="audit-workbench-details-hint">
              {en
                ? 'A trial connects only to the single asset you select. Verify its SSH host key first.'
                : '试跑仅连接你选择的一台资产，请先确认该资产的 SSH 主机密钥。'}
            </p>
            <div className="audit-workbench-line">
              <select
                className="form-input"
                aria-label={en ? 'Trial asset' : '试跑资产'}
                value={hostId}
                disabled={locked || !base.id || dirty}
                onChange={e => setHostId(Number(e.target.value))}
              >
                <option value={0}>
                  {!base.id || dirty
                    ? (en ? 'Save before trial' : '请先保存方案')
                    : (en ? 'Select one asset' : '选择一台试跑资产')}
                </option>
                {hosts.map(h => (
                  <option key={h.id} value={h.id}>
                    #{h.id} {h.name} · {h.ip}:{h.port}
                  </option>
                ))}
              </select>
              <button
                type="button"
                className="btn btn-secondary"
                disabled={locked || !base.id || dirty || !hostId}
                onClick={() => void perform(async () => onReport(await api.security.auditPlans().RunAuditPlanTrial(base, hostId)))}
              >
                {en ? 'Run trial' : '只读试跑'}
              </button>
            </div>
          </div>
        </details>

        <details className="audit-workbench-details">
          <summary className="audit-workbench-details-summary">
            <span>{en ? 'Version history' : '版本历史'}</span>
            <span className="audit-workbench-details-meta">
              {en
                ? `${visibleReleases.length} version${visibleReleases.length === 1 ? '' : 's'}`
                : `${visibleReleases.length} 个版本`}
            </span>
          </summary>
          <div className="audit-workbench-details-body">
            <div className="audit-workbench-section-head">
              <p className="audit-workbench-details-hint">
                {en
                  ? 'Each published version keeps its own YAML and plugin pins. Open any version as an independent copy without overwriting existing plans.'
                  : '每个已发布版本保留自己的 YAML 与插件版本锁。可打开任意版本作为独立副本，不会覆盖原方案或已发布版本。'}
              </p>
              <div className="audit-workbench-inline-actions">
                {base.id > 0 && (
                  <>
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm"
                      disabled={locked || dirty}
                      onClick={() => setShowAllReleases(old => !old)}
                    >
                      {showAllReleases
                        ? (en ? 'This plan only' : '仅看当前方案')
                        : (en ? 'All versions' : '全部版本')}
                    </button>
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm"
                      disabled={locked || dirty}
                      onClick={copyCurrentPlan}
                    >
                      {en ? 'Make a copy' : '复制为新方案'}
                    </button>
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm audit-workbench-danger-text"
                      disabled={locked || dirty}
                      onClick={() => setConfirm('delete')}
                    >
                      {en ? 'Delete draft' : '删除草稿'}
                    </button>
                  </>
                )}
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  disabled={locked || releasesBusy}
                  onClick={() => void refreshReleases()}
                >
                  {releasesBusy ? t('common.loading') : (en ? 'Refresh' : '刷新')}
                </button>
              </div>
            </div>

            {releasesError && <p className="audit-workbench-error-inline" role="alert">{releasesError}</p>}
            {releasesBusy && visibleReleases.length === 0 ? (
              <p className="audit-workbench-empty">{en ? 'Loading published versions…' : '正在加载已发布版本…'}</p>
            ) : visibleReleases.length === 0 ? (
              <p className="audit-workbench-empty">
                {en
                  ? 'No published versions yet. Click "Save and use" to publish the first fixed version.'
                  : '暂无已发布版本。点击「保存并使用」即可发布首个固定版本。'}
              </p>
            ) : (
              <ul className="audit-workbench-release-list">
                {visibleReleases.map(release => (
                  <li key={release.id} className="audit-workbench-release-row" data-release-id={release.id}>
                    <div className="audit-workbench-release-info">
                      <div className="audit-release-head">
                        <strong className="audit-release-name">{release.name}</strong>
                        <span className="audit-release-id">#{release.id}</span>
                        {(showAllReleases || base.id === 0) && (
                          <span className="audit-release-id">
                            {en ? `plan #${release.plan_id}` : `方案 #${release.plan_id}`}
                          </span>
                        )}
                      </div>
                      <code className="audit-release-digest">{release.digest}</code>
                    </div>
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm"
                      disabled={locked || dirty || invalidEdit || releasesBusy}
                      title={dirty || invalidEdit
                        ? (en ? 'Save or discard current edits before opening a published version.' : '请先保存或放弃当前修改，再打开已发布版本。')
                        : (en ? 'Open this published version as a new copy.' : '将此已发布版本打开为独立副本。')}
                      onClick={() => void openReleaseCopy(release)}
                    >
                      {en ? 'Open as copy' : '打开为副本'}
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </details>
      </div>

      {notice && <p role="status" className="audit-workbench-notice">{notice}</p>}
      {error && <p role="alert" className="audit-workbench-error">{error}</p>}

      <footer className="audit-workbench-footer">
        {confirm ? (
          <div className="audit-workbench-confirm-bar" role="alertdialog">
            <strong>
              {confirm === 'delete'
                ? (en ? 'Delete this draft? Past reports and published versions are kept.' : '删除此草稿？历史报告与已发布版本会保留。')
                : confirm === 'revert'
                  ? (en ? 'Revert all unsaved changes?' : '撤销所有未保存的修改？')
                  : (en ? 'Discard unsaved changes and close?' : '放弃未保存的修改并关闭？')}
            </strong>
            <div className="audit-workbench-footer-actions">
              <button type="button" className="btn btn-secondary" onClick={() => setConfirm(null)}>
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className="btn btn-danger"
                onClick={() => {
                  if (confirm === 'delete') void removeDraft();
                  else if (confirm === 'revert') void revertChanges();
                  else onClose();
                }}
              >
                {confirm === 'delete'
                  ? t('common.delete')
                  : confirm === 'revert'
                    ? (en ? 'Revert' : '撤销修改')
                    : (en ? 'Discard' : '放弃修改')}
              </button>
            </div>
          </div>
        ) : (
          <>
            <div className="audit-workbench-footer-actions">
              <button type="button" className="btn btn-secondary" disabled={busy} onClick={close}>
                {t('common.cancel')}
              </button>
              {dirty && (
                <button type="button" className="btn btn-secondary" disabled={locked} onClick={() => setConfirm('revert')}>
                  {en ? 'Revert' : '撤销修改'}
                </button>
              )}
            </div>
            <div className="audit-workbench-footer-actions">
              <button
                type="button"
                className="btn btn-secondary"
                disabled={locked || invalidEdit || !source || (!!base.id && !dirty)}
                onClick={() => void saveDraftOnly()}
              >
                {busy ? t('common.loading') : (en ? 'Save draft only' : '仅保存草稿')}
              </button>
              <button
                type="button"
                className="btn btn-primary"
                disabled={locked || invalidEdit || !source}
                onClick={() => void saveAndUse()}
              >
                {busy ? t('common.loading') : (en ? 'Save and use' : '保存并使用')}
              </button>
            </div>
          </>
        )}
      </footer>
    </dialog>
  );
}
