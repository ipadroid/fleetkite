import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type AuditPlanDocument, type AuditPlanRelease, type Host, type ManagedPlugin, type Project, type SecurityAuditReport } from '../../services/api';
import { AuditPlanEditor } from './AuditPlanEditor';
import { AuditPlanDependencies } from './AuditPlanDependencies';
import { buildAuditPlanSaveChoices, sanitizeAuditPins } from './auditPlanReleases';
import './AuditPlanDialog.css';
import './AuditPlanReleases.css';

type Props = {
  hosts: Host[];
  onClose: () => void;
  onReport: (report: SecurityAuditReport) => void;
  onReleasesChanged?: () => void;
};
type PlanItem = Pick<AuditPlanDocument, 'id' | 'name'>;
type LegacyProjectItem = Pick<Project, 'id' | 'name'>;
type MigrationPreview = { source: string; mapped: number; pending: number };
const empty: AuditPlanDocument = { id: 0, source: '', name: '', pins: {} };

export function AuditPlanDialog({ hosts, onClose, onReport, onReleasesChanged }: Props) {
  const { language, t } = useI18n();
  const en = language === 'en';
  const dialog = useRef<HTMLDialogElement>(null);
  const [items, setItems] = useState<PlanItem[]>([]);
  const [plugins, setPlugins] = useState<ManagedPlugin[]>([]);
  const [base, setBase] = useState(empty);
  const [pins, setPins] = useState<Record<string, string>>({});
  const [source, setSource] = useState('');
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [hostId, setHostId] = useState(0);
  const [busy, setBusy] = useState(true);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [confirm, setConfirm] = useState<'delete' | 'discard' | 'revert' | null>(null);
  const [publishConfirm, setPublishConfirm] = useState(false);
  const [releases, setReleases] = useState<AuditPlanRelease[]>([]);
  const [releasesBusy, setReleasesBusy] = useState(true);
  const [releasesError, setReleasesError] = useState('');
  const [legacyProjects, setLegacyProjects] = useState<LegacyProjectItem[]>([]);
  const [legacyProjectId, setLegacyProjectId] = useState(0);
  const [migrationPreview, setMigrationPreview] = useState<MigrationPreview | null>(null);
  const [migrationBusy, setMigrationBusy] = useState(false);
  const [migrationError, setMigrationError] = useState('');
  const [migrationConfirm, setMigrationConfirm] = useState(false);
  const [initial, setInitial] = useState('');
  const [invalidEdit, setInvalidEdit] = useState(false);
  const [revision, setRevision] = useState(0);
  const dirty = invalidEdit || source !== initial || Object.keys(choices).length > 0;
  const locked = busy || !!confirm || publishConfirm || migrationConfirm;

  function load(doc: AuditPlanDocument, text = doc.source, nextPins?: Record<string, string>) {
    setRevision(n => n + 1);
    setInvalidEdit(false);
    setBase(doc);
    setPins(sanitizeAuditPins(nextPins ?? doc.pins));
    setSource(text);
    setInitial(text);
    setChoices({});
    setNotice('');
    setHostId(0);
    setError('');
    setPublishConfirm(false);
    setMigrationConfirm(false);
  }

  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    let active = true;
    async function init() {
      try {
        const bridge = api.security.auditPlans();
        const list = await bridge.ListAuditPlans();
        if (!active) return;
        setItems(list);
        const doc = list.length ? await bridge.GetAuditPlan(list[0].id) : empty;
        const text = doc.id ? doc.source : await bridge.NewAuditPlanTemplate(en);
        if (!active) return;

        load(doc, text);
      } catch (err) {
        if (active) setError(String(err));
      } finally {
        if (active) setBusy(false);
      }
    }
    void init();
    void (async () => {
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
    // A broken plugin catalogue must not prevent recovery of built-in plans.
    void api.plugins.list().then(installed => {
      if (active) setPlugins(installed.plugins ?? []);
    }).catch(() => { if (active) setPlugins([]); });
    // Legacy project listing is read-only and must not block built-in plan recovery.
    void api.projects.list().then(list => {
      if (active) setLegacyProjects((list ?? []).map(project => ({ id: project.id, name: project.name })));
    }).catch(err => {
      if (active) setLegacyProjects([]);
      if (active) setMigrationError(String(err));
    });
    return () => { active = false; el.close(); };
  }, []);

  function close() {
    if (busy) return;
    if (confirm) setConfirm(null);
    else if (publishConfirm) setPublishConfirm(false);
    else if (migrationConfirm) setMigrationConfirm(false);
    else if (dirty) setConfirm('discard');
    else onClose();
  }

  async function perform(action: () => Promise<void>) {
    if (busy) return;
    setNotice('');
    setBusy(true);
    setError('');
    setConfirm(null);
    try { await action(); }
    catch (err) {
      const msg = String(err);
      setError(msg.includes('PROJECT_EDIT_CONFLICT')
        ? (en ? 'The saved plan changed. Copy your YAML before reopening it.' : '已保存的方案有变化。请先复制当前 YAML，再重新打开。')
        : msg.includes('UNIQUE constraint failed: projects.name')
          ? (en ? 'This name is already in use. Change the play name.' : '方案与项目名称不能重复，请修改剧本名称。')
          : msg);
    } finally { setBusy(false); }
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

  function select(id: number) {
    return perform(async () => {
      const bridge = api.security.auditPlans();
      if (id) load(await bridge.GetAuditPlan(id));
      else load(empty, await bridge.NewAuditPlanTemplate(en));
    });
  }

  function startBaseline(kind: 'quick' | 'standard' | 'production') {
    return perform(async () => {
      load(empty, await api.security.auditPlans().NewAuditBaseline(en, kind));
      if (kind === 'production') setNotice(en
        ? 'Eight optional checks start disabled. Review the target and permissions before enabling each one.'
        : '新增八项默认关闭。启用前请逐项确认检查目标和读取权限。');
      setInitial('');
    });
  }

  function save() {
    return perform(async () => {
      const payloadChoices = buildAuditPlanSaveChoices(source, base.id, base.pins, pins, choices);
      const saved = await api.security.auditPlans().SaveAuditPlan(base, source, payloadChoices);
      setItems(old => [{id: saved.id, name: saved.name}, ...old.filter(d => d.id !== saved.id)]);
      load(saved);
      setNotice(en ? 'Saved and checked offline' : '已通过离线检查并保存');
    });
  }

  function publishFixedVersion() {
    if (busy) return;
    setPublishConfirm(false);
    return perform(async () => {
      const bridge = api.security.auditPlans();
      const release = await bridge.PublishAuditPlan(base);
      setReleases(old => [release, ...old.filter(item => item.id !== release.id)]);
      setNotice(en
        ? `Published fixed version #${release.id} · ${release.name} · digest ${release.digest}. Subsequent runs and scheduled tasks must select this exact version ID; editing this draft will not change the published version.`
        : `已发布固定版本 #${release.id} · ${release.name} · 摘要 ${release.digest}。后续运行与定时任务需选择此版本 ID，修改当前草稿不会改变已发布版本。`);
      onReleasesChanged?.();
      try {
        const list = await bridge.ListAuditPlanReleases();
        setReleases(Array.isArray(list) ? list : []);
        setReleasesError('');
      } catch (err) {
        setReleasesError(String(err));
      }
    });
  }

  function openReleaseCopy(release: AuditPlanRelease) {
    return perform(async () => {
      const doc = await api.security.auditPlans().GetAuditPlanRelease(release.id);
      if (!doc || typeof doc.source !== 'string') {
        throw new Error(en ? 'Released plan source is unavailable' : '无法读取已发布方案内容');
      }
      load(empty, doc.source, sanitizeAuditPins(doc.pins));
      setInitial('');
      setNotice(en
        ? `Opened published version #${release.id} (${release.name}, digest ${release.digest}) as a new copy. Saving creates a new draft and keeps its plugin pins; rename the play before saving. The original plan and published version are unchanged.`
        : `已打开已发布版本 #${release.id}（${release.name}，摘要 ${release.digest}）的副本。保存将创建新草稿并保持原插件版本锁；原方案与已发布版本不会被覆盖，请先修改剧本名称再保存。`);
    });
  }

  function remove() {
    return perform(async () => {
      const bridge = api.security.auditPlans();
      const text = await bridge.NewAuditPlanTemplate(en);
      await bridge.DeleteAuditPlan(base);
      setItems(old => old.filter(d => d.id !== base.id));
      load(empty, text);
    });
  }

  function previewMigration() {
    if (!legacyProjectId) {
      setMigrationError(en ? 'Select a legacy project first.' : '请先选择一个传统普通项目。');
      return;
    }
    setMigrationBusy(true);
    setMigrationError('');
    setMigrationPreview(null);
    setMigrationConfirm(false);
    void (async () => {
      try {
        const preview = await api.security.auditPlans().PreviewAuditMigration(legacyProjectId, en);
        if (!preview || typeof preview.source !== 'string') {
          throw new Error(en ? 'Migration preview is unavailable' : '无法获取迁移预览');
        }
        setMigrationPreview({
          source: preview.source,
          mapped: Number.isFinite(preview.mapped) ? preview.mapped : 0,
          pending: Number.isFinite(preview.pending) ? preview.pending : 0,
        });
      } catch (err) {
        setMigrationError(String(err));
      } finally {
        setMigrationBusy(false);
      }
    })();
  }

  function saveMigrationDraft() {
    if (busy || dirty || !migrationPreview?.source.trim()) return;
    const preview = migrationPreview;
    const project = legacyProjects.find(item => item.id === legacyProjectId);
    setMigrationConfirm(false);
    return perform(async () => {
      const saved = await api.security.auditPlans().SaveAuditPlan(empty, preview.source, {});
      setItems(old => [{ id: saved.id, name: saved.name }, ...old.filter(item => item.id !== saved.id)]);
      load(saved);
      setMigrationPreview(null);
      setLegacyProjectId(0);
      setNotice(en
        ? `Saved only as new audit plan draft #${saved.id} (${saved.name}). No commands were run and ${project ? `legacy project ${project.name}` : 'the legacy project'} was not modified or overwritten. Mapped ${preview.mapped}, pending ${preview.pending}.`
        : `仅另存为新体检方案草稿 #${saved.id}（${saved.name}）。未运行任何命令，也未修改或覆盖${project ? `原传统项目「${project.name}」` : '原传统项目'}。已映射 ${preview.mapped} 项，待处理 ${preview.pending} 项。`);
    });
  }

  return <dialog ref={dialog} className="modal audit-workbench" aria-labelledby="audit-plan-title"
    onCancel={e => { e.preventDefault(); close(); }}>
    <header className="modal-header">
      <h2 id="audit-plan-title" className="modal-title">{t('security.sourceAuditPlan')}</h2>
      <button className="modal-close" aria-label={en ? 'Close' : '关闭'} disabled={busy} onClick={close}>×</button>
    </header>
    <div className="audit-workbench-body">
      <div className="audit-workbench-line">
        <select className="form-input" aria-label={en ? 'Saved plan' : '已保存方案'} value={base.id}
          disabled={locked || dirty} onChange={e => void select(Number(e.target.value))}>
          <option value={0}>{!base.id && dirty
            ? (en ? 'New plan · unsaved' : '新方案 · 尚未保存')
            : (en ? 'New plan · current resource policy' : '新方案 · 当前资源策略')}</option>
          {items.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select>
        <button className="btn btn-secondary" disabled={locked || dirty} onClick={() => void startBaseline('quick')}>
          {en ? 'New quick plan · 8' : '新建快速方案 · 8 项'}
        </button>
        <button className="btn btn-secondary" disabled={locked || dirty} onClick={() => void startBaseline('standard')}>
          {en ? 'New standard plan · 16' : '新建标准方案 · 16 项'}
        </button>
        <button className="btn btn-secondary" disabled={locked || dirty} onClick={() => void startBaseline('production')}>
          {en ? 'New production plan · 24' : '新建生产方案 · 24 项'}
        </button>
        {!!base.id && <button className="btn btn-secondary" disabled={locked || dirty}
          onClick={() => {
            const copiedPins = { ...pins };
            load(empty, source);
            setChoices(copiedPins);
            setInitial('');
          }}>
          {en ? 'Make a copy' : '创建副本'}
        </button>}
        {dirty && <button className="btn btn-secondary" disabled={locked} onClick={() => setConfirm('revert')}>
          {en ? 'Revert changes' : '撤销修改'}
        </button>}
        {!!base.id && <button className="btn btn-primary" disabled={locked || dirty || invalidEdit}
          title={dirty || invalidEdit
            ? (en ? 'Save the plan before publishing a fixed version.' : '请先保存方案，再发布固定版本。')
            : (en ? 'Publish the saved plan as an immutable fixed version.' : '将已保存方案发布为不可变的固定版本。')}
          onClick={() => setPublishConfirm(true)}>
          {en ? 'Publish fixed version' : '发布固定版本'}
        </button>}
        {!!base.id && <button className="btn btn-secondary" disabled={locked || dirty} onClick={() => setConfirm('delete')}>{t('common.delete')}</button>}
      </div>
      <p className="form-hint">{en
        ? 'Saving checks the plan offline. Only a trial connects to the single asset you select. Verify its SSH key first. Publishing is available only after saving and requires explicit confirmation; it fixes this exact version and runs nothing.'
        : '保存时仅离线检查。试跑只连接你选择的一台资产，请先确认该资产的 SSH 主机密钥。仅在保存后可发布，并需显式确认；发布会固定当前版本，不运行任何命令。'}</p>

      {publishConfirm && <>
        <section className="audit-workbench-confirm" role="alertdialog" aria-labelledby="audit-publish-confirm-title">
          <strong id="audit-publish-confirm-title">{en ? 'Confirm publishing a fixed version' : '确认发布固定版本'}</strong>
          <p>{en
            ? `Publishing saves "${base.name}" (#${base.id}) as an immutable fixed version with the current YAML and exact plugin pins. Future runs and scheduled tasks bind this version ID; later draft edits do not change it. No commands are run now, and existing scheduled tasks are not changed.`
            : `发布将把「${base.name}」（#${base.id}）当前的 YAML 与精确插件版本锁固定为不可变版本。后续运行与定时任务绑定此版本 ID；之后修改草稿不会影响它。发布不会运行任何命令，也不会修改已有定时任务。`}</p>
          <div className="audit-workbench-confirm-actions">
            <button className="btn btn-secondary" disabled={busy} onClick={() => setPublishConfirm(false)}>{t('common.cancel')}</button>
            <button className="btn btn-primary" disabled={busy} onClick={() => void publishFixedVersion()}>
              {en ? 'Confirm publish' : '确认发布固定版本'}
            </button>
          </div>
        </section>
      </>}

      <section className="audit-workbench-section" aria-label={en ? 'Published versions' : '已发布版本'}>
        <div className="audit-workbench-section-head">
          <div>
            <h3>{en ? 'Published fixed versions' : '已发布固定版本'}</h3>
            <p>{en
              ? 'Each published version keeps its own YAML and plugin pins. Open a published version as a rollback copy; saving it creates a new draft and keeps its pins.'
              : '每个已发布版本保留自己的 YAML 与插件版本锁。可打开已发布版本作为回退副本，保存时创建新草稿并保留原插件版本锁。'}</p>
          </div>
          <button type="button" className="btn btn-secondary btn-sm" disabled={locked || releasesBusy}
            onClick={() => void refreshReleases()}>
            {releasesBusy ? t('common.loading') : (en ? 'Refresh' : '刷新')}
          </button>
        </div>
        {releasesError && <p className="audit-workbench-error" role="alert">{releasesError}</p>}
        {releasesBusy && releases.length === 0 ? (
          <p className="audit-workbench-empty">{en ? 'Loading published versions…' : '正在加载已发布版本…'}</p>
        ) : releases.length === 0 ? (
          <p className="audit-workbench-empty">{en
            ? 'No published versions yet. Save a plan, then publish a fixed version.'
            : '暂无已发布版本。请先保存方案，再发布固定版本。'}</p>
        ) : (
          <ul className="audit-workbench-release-list">
            {releases.map(release => (
              <li key={release.id} className="audit-workbench-release-row" data-release-id={release.id}>
                <div className="audit-workbench-release-info">
                  <div className="audit-release-head">
                    <strong className="audit-release-name">{release.name}</strong>
                    <span className="audit-release-id">#{release.id}</span>
                    <span className="audit-release-id">{en ? `plan #${release.plan_id}` : `方案 #${release.plan_id}`}</span>
                  </div>
                  <code className="audit-release-digest">{release.digest}</code>
                </div>
                <button type="button" className="btn btn-secondary btn-sm"
                  disabled={locked || dirty || invalidEdit || releasesBusy}
                  title={dirty || invalidEdit
                    ? (en ? 'Save or discard current edits before opening a published version.' : '请先保存或放弃当前修改，再打开已发布版本。')
                    : (en ? 'Open this published version as a new rollback copy.' : '将此已发布版本打开为新的回退副本。')}
                  onClick={() => void openReleaseCopy(release)}>
                  {en ? 'Open as rollback copy' : '打开为回退副本'}
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      {initial || source || !busy ? <AuditPlanEditor key={revision} onInvalidEdit={setInvalidEdit} source={source} onChange={value => {
        setSource(value);
        setError('');
        setNotice('');
        setHostId(0);
      }} disabled={locked} /> : null}
      <AuditPlanDependencies source={source} pins={pins} plugins={plugins} choices={choices}
        onChange={value => { setChoices(value); setNotice(''); }} disabled={locked || invalidEdit} />

      <section className="audit-workbench-section audit-workbench-migration" aria-label={en ? 'Migration preview' : '迁移预览'}>
        <div className="audit-workbench-section-head">
          <div>
            <h3>{en ? 'Legacy project migration (read-only preview)' : '传统普通项目迁移（只读预览）'}</h3>
            <p>{en
              ? 'Select an ordinary project to preview mapped and pending checks. Previewing is read-only and does not run commands or modify the legacy project.'
              : '选择传统普通项目以只读预览已映射与待处理的检查项。预览本身不会运行命令，也不会修改原传统项目。'}</p>
          </div>
        </div>
        <div className="audit-workbench-line">
          <select className="form-input" aria-label={en ? 'Legacy project' : '传统普通项目'} value={legacyProjectId}
            disabled={locked || migrationBusy || legacyProjects.length === 0}
            onChange={e => {
              setLegacyProjectId(Number(e.target.value) || 0);
              setMigrationPreview(null);
              setMigrationError('');
              setMigrationConfirm(false);
            }}>
            <option value={0}>{legacyProjects.length === 0
              ? (en ? 'No legacy projects available' : '暂无传统普通项目')
              : (en ? 'Select a legacy project' : '选择传统普通项目')}</option>
            {legacyProjects.map(project => <option key={project.id} value={project.id}>{project.name} (#{project.id})</option>)}
          </select>
          <button type="button" className="btn btn-secondary" disabled={locked || migrationBusy || !legacyProjectId}
            onClick={previewMigration}>
            {migrationBusy ? t('common.loading') : (en ? 'Preview migration' : '只读预览迁移')}
          </button>
        </div>
        {migrationError && <p className="audit-workbench-error" role="alert">{migrationError}</p>}
        {migrationPreview && (
          <div className="audit-workbench-migration-preview">
            <div className="audit-workbench-migration-meta">
              <span>{en ? 'Mapped' : '已映射'}: <strong>{migrationPreview.mapped}</strong></span>
              <span>{en ? 'Pending' : '待处理'}: <strong>{migrationPreview.pending}</strong></span>
            </div>
            <pre className="audit-workbench-migration-source" tabIndex={0} aria-label={en ? 'Migration preview source (read-only)' : '迁移预览内容（只读）'}>
              {migrationPreview.source}
            </pre>
            {dirty && <p className="form-hint">{en ? 'Save or discard your edits before importing this preview.' : '请先保存或放弃当前修改，再另存迁移草稿。'}</p>}
            <div className="audit-workbench-line">
              <button type="button" className="btn btn-secondary" disabled={locked || dirty || !migrationPreview.source.trim()}
                onClick={() => setMigrationConfirm(true)}>
                {en ? 'Save as new draft only…' : '仅另存为新草稿…'}
              </button>
              <span className="form-hint">{en
                ? 'This only prepares a new draft; it runs no commands and does not overwrite the legacy project.'
                : '此操作仅准备新草稿，不运行命令，也不覆盖原传统项目。'}</span>
            </div>
          </div>
        )}
        {migrationConfirm && migrationPreview && (
          <section className="audit-workbench-confirm" role="alertdialog" aria-labelledby="audit-migration-confirm-title">
            <strong id="audit-migration-confirm-title">{en ? 'Confirm saving only as a new draft' : '确认仅另存新草稿'}</strong>
            <p>{en
              ? `This action only saves the migration preview as a new audit plan draft (mapped ${migrationPreview.mapped}, pending ${migrationPreview.pending}). It does not run any commands, does not switch or run the plan, and does not modify or overwrite the legacy project${legacyProjects.find(item => item.id === legacyProjectId) ? ` "${legacyProjects.find(item => item.id === legacyProjectId)!.name}"` : ''} or any old object.`
              : `此操作仅将迁移预览另存为新的体检方案草稿（已映射 ${migrationPreview.mapped} 项，待处理 ${migrationPreview.pending} 项）。不会运行任何命令，不会切换或运行方案，也不会修改或覆盖原传统项目${legacyProjects.find(item => item.id === legacyProjectId) ? `「${legacyProjects.find(item => item.id === legacyProjectId)!.name}」` : ''}。`}</p>
            <div className="audit-workbench-confirm-actions">
              <button className="btn btn-secondary" disabled={busy} onClick={() => setMigrationConfirm(false)}>{t('common.cancel')}</button>
              <button className="btn btn-primary" disabled={busy} onClick={() => void saveMigrationDraft()}>
                {en ? 'Confirm save as new draft' : '确认仅另存新草稿'}
              </button>
            </div>
          </section>
        )}
      </section>
    </div>
    {notice && <p role="status" className="audit-workbench-notice">{notice}</p>}
    {error && <p role="alert" className="audit-workbench-error">{error}</p>}
    <footer className="audit-workbench-line">
      {confirm ? <>
        <strong>{confirm === 'delete' ? (en ? 'Delete this plan? Past reports will be kept.' : '删除此方案？历史报告会保留。') : (en ? 'Discard unsaved changes?' : '放弃未保存的修改？')}</strong>
        <button className="btn btn-secondary" onClick={() => setConfirm(null)}>{t('common.cancel')}</button>
        <button className="btn btn-danger" onClick={() => confirm === 'delete' ? void remove() : confirm === 'revert' ? void select(base.id) : onClose()}>
          {confirm === 'delete' ? t('common.delete') : (en ? 'Discard' : '放弃修改')}
        </button>
      </> : <>
        <button className="btn btn-secondary" disabled={locked || invalidEdit || !source || (!!base.id && !dirty)} onClick={() => void save()}>
          {busy ? t('common.loading') : (en ? 'Validate and save' : '检查并保存')}
        </button>
        <select className="form-input" aria-label={en ? 'Trial asset' : '试跑资产'} value={hostId} disabled={locked || !base.id || dirty}
          onChange={e => setHostId(Number(e.target.value))}>
          <option value={0}>{!base.id || dirty ? (en ? 'Save before trial' : '请先保存方案') : (en ? 'Select one asset' : '选择一台试跑资产')}</option>
          {hosts.map(h => <option key={h.id} value={h.id}>#{h.id} {h.name} · {h.ip}:{h.port}</option>)}
        </select>
        <button className="btn btn-primary" disabled={locked || !base.id || dirty || !hostId}
          onClick={() => void perform(async () => onReport(await api.security.auditPlans().RunAuditPlanTrial(base, hostId)))}>
          {en ? 'Run trial' : '只读试跑'}
        </button>
      </>}
    </footer>
  </dialog>;
}
