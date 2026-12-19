import { useConfirmation } from '../common/useConfirmation';
import { useEffect, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api } from '../../services/api';
import { validWorkflow, type TerminalAction, type TerminalActionState, type TerminalPreset, type TerminalStep } from '../../services/terminal-presets';

const newStep = (): TerminalStep => ({ prompt: '', reply: '', secret: false, timeout: 15 });
const newPreset = (): TerminalPreset => ({
  id: Array.from(crypto.getRandomValues(new Uint32Array(3)), value => value.toString(16)).join('-'),
  name: '', command: '', steps: [],
});

export function TerminalTools({ connected, state, dispatch, onClose, embedded = false }: {
  connected: boolean;
  embedded?: boolean;
  state?: TerminalActionState;
  dispatch: (action: TerminalAction) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const { requestConfirm, confirmation } = useConfirmation();
  const [presets, setPresets] = useState<TerminalPreset[]>();
  const [draft, setDraft] = useState<TerminalPreset>();
  const [run, setRun] = useState<TerminalPreset>();
  const [replies, setReplies] = useState<Record<number, string>>({});
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const waiting = state?.phase === 'waiting';

  useEffect(() => {
    let current = true;
    api.terminal.listPresets().then(items => {
      if (current) setPresets(items.map(item => ({ ...item, steps: item.steps ?? [] })));
    }).catch(failure => { if (current) setError(String(failure)); });
    return () => { current = false; };
  }, []);

  async function save(items: TerminalPreset[]) {
    setBusy(true);
    setError('');
    try {
      await api.terminal.savePresets(items);
      setPresets(items);
      setDraft(undefined);
    } catch (failure) {
      setError(String(failure));
    } finally {
      setBusy(false);
    }
  }

  function saveDraft(event: FormEvent) {
    event.preventDefault();
    if (!draft || !presets || busy) return;
    if (!draft.name.trim() || !validWorkflow(draft.command, draft.steps)) {
      setError(t('terminal.toolsInvalid'));
      return;
    }
    const items = presets.some(item => item.id === draft.id)
      ? presets.map(item => item.id === draft.id ? draft : item) : [...presets, draft];
    void save(items);
  }

  function updateStep(index: number, value: TerminalStep) {
    if (draft) setDraft({ ...draft, steps: draft.steps.map((step, i) => i === index ? value : step) });
  }

  function startWorkflow(event: FormEvent) {
    event.preventDefault();
    if (!run || waiting || !connected) return;
    const steps = run.steps.map((step, index) => ({ ...step, reply: step.secret ? (replies[index] ?? '') : step.reply }));
    if (!validWorkflow(run.command, steps)) {
      setError(t('terminal.toolsInvalid'));
      return;
    }
    dispatch({ kind: 'workflow', command: run.command, steps });
    setReplies({});
    setRun(undefined);
    setError('');
  }

  return <aside className={embedded ? "terminal-legacy-tools" : "terminal-tools"} aria-label={t('terminal.tools')}>
    {confirmation}
    {!embedded && <div className="terminal-tools-head">
      <h2>{t('terminal.tools')}</h2>
      <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={onClose}>{t('terminal.toolsClose')}</button>
    </div>}
    {state && <div className="terminal-tools-status" role="status">
      {t(`terminal.action.${state.phase}`, { step: state.step })}
      {waiting && <button type="button" className="btn btn-secondary btn-sm" onClick={() => dispatch({ kind: 'stop' })}>{t('terminal.toolsStop')}</button>}
    </div>}
    {error && <p className="terminal-workspace-error" role="alert">{error}</p>}
    {!presets && !error && <p role="status">{t('common.loading')}</p>}
    {run ? <form className="terminal-tools-editor" onSubmit={startWorkflow}>
      <h3>{run.name}</h3><code>{run.command}</code>
      {run.steps.map((step, index) => <div className="terminal-run-step" key={index}>
        <small>{index + 1}. {step.prompt}</small>
        {step.secret ? <label>{t('terminal.toolsSecretInput')}
          <input type="password" required autoComplete="off" maxLength={4096} className="form-input" value={replies[index] ?? ''}
            onChange={event => setReplies({ ...replies, [index]: event.target.value })} />
        </label> : <code>{step.reply || t('terminal.toolsEnter')}</code>}
      </div>)}
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => { setRun(undefined); setReplies({}); setError(''); }}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary btn-sm" disabled={!connected || waiting}>{t('terminal.toolsStart')}</button>
      </div>
    </form> : draft ? <form className="terminal-tools-editor" onSubmit={saveDraft}>
      <fieldset disabled={busy}>
        <label>{t('terminal.toolsName')}<input className="form-input" value={draft.name} required maxLength={80}
          onChange={event => setDraft({ ...draft, name: event.target.value })} /></label>
        <label>{t('terminal.toolsCommand')}<input className="form-input" value={draft.command} required maxLength={4096}
          onChange={event => setDraft({ ...draft, command: event.target.value })} /></label>
        {draft.steps.map((step, index) => <div className="terminal-step" key={index}>
          <div className="terminal-tools-actions">
            <strong>{t('terminal.toolsStep', { step: index + 1 })}</strong>
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => setDraft({ ...draft, steps: draft.steps.filter((_, i) => i !== index) })}>{t('terminal.toolsRemove')}</button>
          </div>
          <label>{t('terminal.toolsPrompt')}<input className="form-input" required maxLength={512} value={step.prompt}
            onChange={event => updateStep(index, { ...step, prompt: event.target.value })} /></label>
          <label className="terminal-check"><input type="checkbox" checked={step.secret}
            onChange={event => updateStep(index, { ...step, secret: event.target.checked, reply: '' })} />{t('terminal.toolsSecret')}</label>
          {!step.secret && <label>{t('terminal.toolsReply')}<input className="form-input" maxLength={4096} value={step.reply}
            onChange={event => updateStep(index, { ...step, reply: event.target.value })} /></label>}
          <label>{t('terminal.toolsTimeout')}<input className="form-input" type="number" min={1} max={120} required value={step.timeout || ''}
            onChange={event => updateStep(index, { ...step, timeout: Number(event.target.value) })} /></label>
        </div>)}
        <button type="button" className="btn btn-secondary btn-sm" disabled={draft.steps.length >= 20}
          onClick={() => setDraft({ ...draft, steps: [...draft.steps, newStep()] })}>{t('terminal.toolsAddStep')}</button>
      </fieldset>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => { setDraft(undefined); setError(''); }}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{t('common.save')}</button>
      </div>
    </form> : presets && <>
      <button type="button" className="btn btn-primary btn-sm terminal-tools-new" disabled={busy || presets.length >= 100}
        onClick={() => { setDraft(newPreset()); setError(''); }}>{t('terminal.toolsNew')}</button>
      {!presets.length && <p>{t('terminal.toolsEmpty')}</p>}
      {presets.map(item => <div className="terminal-preset" key={item.id}>
        <strong>{item.name}</strong><code title={item.command}>{item.command}</code>
        <div className="terminal-tools-actions">
          {item.steps.length ? <button type="button" className="btn btn-primary btn-sm" disabled={!connected || waiting || busy}
            onClick={() => { setRun(item); setError(''); }}>{t('terminal.toolsReview')}</button> : <>
            <button type="button" className="btn btn-primary btn-sm" disabled={!connected || waiting || busy}
              onClick={() => dispatch({ kind: 'command', command: item.command, execute: true })}>{t('terminal.toolsSend')}</button>
            <button type="button" className="btn btn-secondary btn-sm" disabled={!connected || waiting || busy}
              onClick={() => dispatch({ kind: 'command', command: item.command, execute: false })}>{t('terminal.toolsInsert')}</button>
          </>}
          <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => { setDraft(item); setError(''); }}>{t('terminal.toolsEdit')}</button>
          <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={async () => {
            if (await requestConfirm({
              title: t('terminal.toolsRemove'),
              message: t('terminal.toolsConfirmDelete', { name: item.name }),
              confirmLabel: t('common.delete'),
              danger: true,
            })) await save(presets.filter(preset => preset.id !== item.id));
          }}>{t('terminal.toolsRemove')}</button>
        </div>
      </div>)}
    </>}
  </aside>;
}
