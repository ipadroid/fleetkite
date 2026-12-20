import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type AuditPlanDocument, type Host, type ManagedPlugin, type SecurityAuditReport } from '../../services/api';
import { AuditPlanEditor } from './AuditPlanEditor';
import { AuditPlanDependencies } from './AuditPlanDependencies';
import { auditPlanChoices } from './auditPlanPins';
import './AuditPlanDialog.css';

type Props = {
  hosts: Host[];
  onClose: () => void;
  onReport: (report: SecurityAuditReport) => void;
};
type PlanItem = Pick<AuditPlanDocument, 'id' | 'name'>;
const empty: AuditPlanDocument = { id: 0, source: '', name: '', pins: {} };

export function AuditPlanDialog({ hosts, onClose, onReport }: Props) {
  const { language, t } = useI18n();
  const en = language === 'en';
  const dialog = useRef<HTMLDialogElement>(null);
  const [items, setItems] = useState<PlanItem[]>([]);
  const [plugins, setPlugins] = useState<ManagedPlugin[]>([]);
  const [base, setBase] = useState(empty);
  const [source, setSource] = useState('');
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [hostId, setHostId] = useState(0);
  const [busy, setBusy] = useState(true);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [confirm, setConfirm] = useState<'delete' | 'discard' | 'revert' | null>(null);
  const [initial, setInitial] = useState('');
  const [invalidEdit, setInvalidEdit] = useState(false);
  const [revision, setRevision] = useState(0);
  const dirty = invalidEdit || source !== initial || Object.keys(choices).length > 0;
  const locked = busy || !!confirm;

  function load(doc: AuditPlanDocument, text = doc.source) {
    setRevision(n => n + 1);
    setInvalidEdit(false);
    setBase(doc);
    setSource(text);
    setInitial(text);
    setChoices({});
    setNotice('');
    setHostId(0);
    setError('');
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
    // A broken plugin catalogue must not prevent recovery of built-in plans.
    void api.plugins.list().then(installed => {
      if (active) setPlugins(installed.plugins ?? []);
    }).catch(() => { if (active) setPlugins([]); });
    return () => { active = false; el.close(); };
  }, []);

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

  function select(id: number) {
    return perform(async () => {
      const bridge = api.security.auditPlans();
      if (id) load(await bridge.GetAuditPlan(id));
      else load(empty, await bridge.NewAuditPlanTemplate(en));
    });
  }

  function startBaseline(kind: 'quick' | 'standard') {
    return perform(async () => {
      load(empty, await api.security.auditPlans().NewAuditBaseline(en, kind));
      setInitial('');
    });
  }

  function save() {
    return perform(async () => {
      const saved = await api.security.auditPlans().SaveAuditPlan(base, source, auditPlanChoices(source, base.pins, choices));
      setItems(old => [{id: saved.id, name: saved.name}, ...old.filter(d => d.id !== saved.id)]);
      load(saved);
      setNotice(en ? 'Saved and checked offline' : '已通过离线检查并保存');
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
        {!!base.id && <button className="btn btn-secondary" disabled={locked || dirty}
          onClick={() => { load(empty, source); setChoices({ ...base.pins }); setInitial(''); }}>
          {en ? 'Make a copy' : '创建副本'}
        </button>}
        {dirty && <button className="btn btn-secondary" disabled={locked} onClick={() => setConfirm('revert')}>
          {en ? 'Revert changes' : '撤销修改'}
        </button>}
        {!!base.id && <button className="btn btn-secondary" disabled={locked || dirty} onClick={() => setConfirm('delete')}>{t('common.delete')}</button>}
      </div>
      <p className="form-hint">{en ? 'Saving checks the plan offline. Only a trial connects to the single asset you select. Verify its SSH key first.' : '保存时仅离线检查。试跑只连接你选择的一台资产，请先确认该资产的 SSH 主机密钥。'}</p>
      {initial || source || !busy ? <AuditPlanEditor key={revision} onInvalidEdit={setInvalidEdit} source={source} onChange={value => {
        setSource(value);
        setError('');
        setNotice('');
        setHostId(0);
      }} disabled={locked} /> : null}
      <AuditPlanDependencies source={source} pins={base.pins} plugins={plugins} choices={choices} onChange={setChoices} disabled={locked || invalidEdit} />
    </div>
    {notice && !dirty && <p role="status" className="audit-workbench-notice">{notice}</p>}
    {error && <p role="alert" className="audit-workbench-error">{error}</p>}
    <footer className="audit-workbench-line">
      {confirm ? <>
        <strong>{confirm === 'delete' ? (en ? 'Delete this plan? Past reports will be kept.' : '删除此方案？历史报告会保留。') : (en ? 'Discard unsaved changes?' : '放弃未保存的修改？')}</strong>
        <button className="btn btn-secondary" onClick={() => setConfirm(null)}>{t('common.cancel')}</button>
        <button className="btn btn-danger" onClick={() => confirm === 'delete' ? void remove() : confirm === 'revert' ? void select(base.id) : onClose()}>
          {confirm === 'delete' ? t('common.delete') : (en ? 'Discard' : '放弃修改')}
        </button>
      </> : <>
        <button className="btn btn-secondary" disabled={busy || invalidEdit || !source || (!!base.id && !dirty)} onClick={() => void save()}>
          {busy ? t('common.loading') : (en ? 'Validate and save' : '检查并保存')}
        </button>
        <select className="form-input" aria-label={en ? 'Trial asset' : '试跑资产'} value={hostId} disabled={busy || !base.id || dirty}
          onChange={e => setHostId(Number(e.target.value))}>
          <option value={0}>{!base.id || dirty ? (en ? 'Save before trial' : '请先保存方案') : (en ? 'Select one asset' : '选择一台试跑资产')}</option>
          {hosts.map(h => <option key={h.id} value={h.id}>#{h.id} {h.name} · {h.ip}:{h.port}</option>)}
        </select>
        <button className="btn btn-primary" disabled={busy || !base.id || dirty || !hostId}
          onClick={() => void perform(async () => onReport(await api.security.auditPlans().RunAuditPlanTrial(base, hostId)))}>
          {en ? 'Run trial' : '只读试跑'}
        </button>
      </>}
    </footer>
  </dialog>;
}
