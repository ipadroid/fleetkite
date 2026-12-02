import { useEffect, useState, type FormEvent, type KeyboardEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type Group, type SSHCredential } from '../../services/api';
import { matchesScope, type QuickCommand, type Scope } from '../../services/terminal-library';
import type { TerminalAsset, TerminalHost } from '../../services/terminal';
import { commandName } from './TerminalLibrary';
import {
  displayMacroShortcut,
  findShortcutConflict,
  newMacroStep,
  newTerminalMacro,
  shortcutFromKeyboardEvent,
  type TerminalMacro,
  type TerminalMacroState,
  type TerminalMacroStep,
} from '../../services/terminal-macros';
import { IconButton } from '../common/ActionIcon';

export function TerminalMacros({
  macros,
  commands,
  hosts,
  groups,
  activeHost,
  activeGroupIds,
  connected,
  busy,
  runningState,
  onSave,
  onRemove,
  onRun,
  onStop,
}: {
  macros: TerminalMacro[];
  commands: QuickCommand[];
  hosts: TerminalAsset[];
  groups: Group[];
  activeHost?: TerminalHost;
  activeGroupIds: number[];
  connected: boolean;
  busy: boolean;
  runningState?: TerminalMacroState;
  onSave: (macro: TerminalMacro) => Promise<boolean>;
  onRemove: (id: string) => void;
  onRun: (macro: TerminalMacro) => void;
  onStop: () => void;
}) {
  const { t, language } = useI18n();
  const [draft, setDraft] = useState<TerminalMacro>();
  const [recordingKey, setRecordingKey] = useState(false);
  const [shortcutError, setShortcutError] = useState('');
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);

  useEffect(() => {
    if (!draft?.steps.some(step => step.action_type === 'send_secret')) return;
    let alive = true;
    api.inventory.listSSHCredentials().then(items => { if (alive) setCredentials(items); }).catch(() => {});
    return () => { alive = false; };
  }, [draft?.steps]);

  function updateStep(index: number, patch: Partial<TerminalMacroStep>) {
    setDraft(prev => {
      if (!prev) return prev;
      return {
        ...prev,
        steps: prev.steps.map((step, idx) => (idx === index ? { ...step, ...patch } : step)),
      };
    });
  }

  function moveStep(index: number, delta: number) {
    setDraft(prev => {
      if (!prev) return prev;
      const target = index + delta;
      if (target < 0 || target >= prev.steps.length) return prev;
      const steps = [...prev.steps];
      [steps[index], steps[target]] = [steps[target], steps[index]];
      return { ...prev, steps };
    });
  }

  function removeStep(index: number) {
    setDraft(prev => {
      if (!prev || prev.steps.length <= 1) return prev;
      return { ...prev, steps: prev.steps.filter((_, idx) => idx !== index) };
    });
  }

  function handleShortcutKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    if (!recordingKey || !draft) return;
    event.preventDefault();
    event.stopPropagation();
    if (event.key === 'Escape') {
      setRecordingKey(false);
      return;
    }
    const captured = shortcutFromKeyboardEvent(event);
    if (!captured) return;
    const conflict = findShortcutConflict(macros, captured, draft.id);
    if (conflict) {
      setShortcutError(t('terminal.macros.shortcutConflict', { name: conflict.name }));
      return;
    }
    setShortcutError('');
    setDraft({ ...draft, shortcut: captured });
    setRecordingKey(false);
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!draft) return;
    const conflict = draft.shortcut ? findShortcutConflict(macros, draft.shortcut, draft.id) : undefined;
    if (conflict) {
      setShortcutError(t('terminal.macros.shortcutConflict', { name: conflict.name }));
      return;
    }
    const cleaned: TerminalMacro = {
      ...draft,
      name: draft.name.trim(),
      steps: draft.steps.map(step => ({
        ...step,
        expect: step.expect?.trim() || undefined,
        send_text: step.action_type === 'send_text' ? (step.send_text ?? '') : undefined,
        secret_ref: step.action_type === 'send_secret' ? (step.secret_ref || 0) : 0,
        command_id: step.action_type === 'run_command' ? (step.command_id || '') : undefined,
      })),
    };
    if (await onSave(cleaned)) {
      setDraft(undefined);
      setRecordingKey(false);
      setShortcutError('');
    }
  }

  if (draft) {
    return <form className="terminal-tools-editor" onSubmit={submit}>
      <fieldset disabled={busy}>
        <label>{t('terminal.toolsName')}
          <input autoFocus className="form-input" required maxLength={80} value={draft.name}
            placeholder={t('terminal.macros.namePlaceholder')}
            onChange={event => setDraft({ ...draft, name: event.target.value })} />
        </label>
        <label>{t('terminal.lib.scope')}
          <select className="form-input" value={draft.scope_type}
            onChange={event => setDraft({ ...draft, scope_type: event.target.value as Scope['scope_type'], scope_id: undefined })}>
            {(['global', 'group', 'host'] as const).map(value => <option key={value} value={value}>{t(`terminal.lib.${value}`)}</option>)}
          </select>
        </label>
        {draft.scope_type !== 'global' && <select className="form-input" aria-label={t('terminal.lib.scopeTarget')} required
          value={draft.scope_id || ''} onChange={event => setDraft({ ...draft, scope_id: Number(event.target.value) })}>
          <option value="">{t('terminal.lib.scopeTarget')}</option>
          {draft.scope_type === 'group'
            ? groups.map(group => <option key={group.id} value={group.id}>{group.name}</option>)
            : hosts.map(host => <option key={host.id} value={host.id}>{host.name || host.ip}</option>)}
        </select>}
        <div className="terminal-macro-shortcut-row">
          <span className="form-label">{t('terminal.macros.shortcut')}</span>
          <div className="terminal-tools-actions">
            <button type="button" className={`btn btn-sm ${recordingKey ? 'btn-primary' : 'btn-secondary'}`}
              onClick={() => { setRecordingKey(v => !v); setShortcutError(''); }}
              onKeyDown={handleShortcutKeyDown}>
              {recordingKey
                ? t('terminal.macros.pressShortcut')
                : (draft.shortcut ? displayMacroShortcut(draft.shortcut) : t('terminal.macros.recordShortcut'))}
            </button>
            {draft.shortcut && <button type="button" className="btn btn-secondary btn-sm"
              onClick={() => { setDraft({ ...draft, shortcut: '' }); setShortcutError(''); }}>
              {t('terminal.macros.clearShortcut')}
            </button>}
          </div>
          <small>{t('terminal.macros.shortcutHint')}</small>
          {shortcutError && <p className="terminal-workspace-error">{shortcutError}</p>}
        </div>
        <label className="terminal-check">
          <input type="checkbox" checked={draft.run_on_connect}
            onChange={event => setDraft({ ...draft, run_on_connect: event.target.checked })} />
          <span>{t('terminal.macros.runOnConnect')}</span>
        </label>
        <div className="terminal-macro-steps">
          <div className="terminal-tools-head">
            <strong>{t('terminal.macros.stepsTitle', { count: draft.steps.length })}</strong>
            <button type="button" className="btn btn-secondary btn-sm" disabled={draft.steps.length >= 20}
              onClick={() => setDraft({ ...draft, steps: [...draft.steps, newMacroStep()] })}>
              + {t('terminal.macros.addStep')}
            </button>
          </div>
          {draft.steps.map((step, idx) => <div key={step.id} className="terminal-step">
            <div className="terminal-tools-head">
              <strong>#{idx + 1}</strong>
              <div className="terminal-card-actions">
                <button type="button" className="btn btn-secondary btn-sm" disabled={idx === 0} onClick={() => moveStep(idx, -1)}>↑</button>
                <button type="button" className="btn btn-secondary btn-sm" disabled={idx === draft.steps.length - 1} onClick={() => moveStep(idx, 1)}>↓</button>
                <button type="button" className="btn btn-secondary btn-sm" disabled={draft.steps.length <= 1} onClick={() => removeStep(idx)}>×</button>
              </div>
            </div>
            <label>{t('terminal.macros.expect')}
              <input className="form-input" maxLength={512} value={step.expect ?? ''}
                placeholder={t('terminal.macros.expectPlaceholder')}
                onChange={event => updateStep(idx, { expect: event.target.value })} />
            </label>
            {step.expect && <label className="terminal-check">
              <input type="checkbox" checked={step.is_regex} onChange={event => updateStep(idx, { is_regex: event.target.checked })} />
              <span>{t('terminal.lib.regex')}</span>
            </label>}
            <label>{t('terminal.lib.action')}
              <select className="form-input" value={step.action_type}
                onChange={event => {
                  const action = event.target.value as TerminalMacroStep['action_type'];
                  updateStep(idx, {
                    action_type: action,
                    send_text: action === 'send_text' ? (step.send_text ?? '') : '',
                    secret_ref: action === 'send_secret' ? (step.secret_ref || 0) : 0,
                    command_id: action === 'run_command' ? (step.command_id || '') : undefined,
                    ...(action === 'run_command' ? { append_enter: true } : {}),
                  });
                }}>
                <option value="send_text">{t('terminal.lib.send_text')}</option>
                <option value="send_secret">{t('terminal.lib.send_secret')}</option>
                <option value="run_command">{t('terminal.lib.run_command')}</option>
              </select>
            </label>
            {step.action_type === 'send_text' ? <label>{t('terminal.macros.sendText')}
              <input className="form-input" maxLength={4096} value={step.send_text ?? ''}
                onChange={event => updateStep(idx, { send_text: event.target.value })} />
            </label> : step.action_type === 'send_secret' ? <label>{t('terminal.lib.credential')}
              <select className="form-input" required value={step.secret_ref || ''}
                onChange={event => updateStep(idx, { secret_ref: Number(event.target.value) })}>
                <option value="">{t('terminal.lib.credential')}</option>
                {credentials.filter(cred => cred.method !== 'key').map(cred => (
                  <option key={cred.id} value={cred.id}>{cred.name} ({cred.user})</option>
                ))}
              </select>
            </label> : (() => {
              const picked = commands.find(item => item.id === step.command_id);
              return <>
                <label>{t('terminal.lib.selectCommand')}
                  <select className="form-input" required value={step.command_id || ''}
                    onChange={event => updateStep(idx, { command_id: event.target.value })}>
                    <option value="">{t('terminal.lib.selectCommandPlaceholder')}</option>
                    {commands.map(item => (
                      <option key={item.id} value={item.id}>
                        {commandName(item, language === 'zh')} — {item.command.replace(/\s+/g, ' ').slice(0, 48)}
                      </option>
                    ))}
                  </select>
                </label>
                {picked && <code title={picked.command}>{picked.command}</code>}
                {step.command_id && !picked && <small className="terminal-workspace-error">{t('terminal.lib.missingCommand')}</small>}
              </>;
            })()}
            <div className="terminal-macro-step-timing">
              <label>{t('terminal.macros.delayMs')}
                <input className="form-input" type="number" min={0} max={10000} step={100} value={step.delay_ms ?? 0}
                  onChange={event => updateStep(idx, { delay_ms: Math.max(0, Math.min(10000, Number(event.target.value) || 0)) })} />
              </label>
              <label>{t('terminal.macros.timeoutSec')}
                <input className="form-input" type="number" min={1} max={60} value={step.timeout_sec}
                  onChange={event => updateStep(idx, { timeout_sec: Math.max(1, Math.min(60, Number(event.target.value) || 10)) })} />
              </label>
            </div>
            <label className="terminal-check">
              <input type="checkbox" checked={step.append_enter} onChange={event => updateStep(idx, { append_enter: event.target.checked })} />
              <span>{t('terminal.lib.appendEnter')}</span>
            </label>
          </div>)}
        </div>
      </fieldset>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => { setDraft(undefined); setRecordingKey(false); setShortcutError(''); }}>
          {t('common.cancel')}
        </button>
        <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{t('common.save')}</button>
      </div>
    </form>;
  }

  return <>
    <div className="terminal-tools-head">
      <small>{t('terminal.macros.hint')}</small>
      <button type="button" className="btn btn-primary btn-sm" disabled={busy}
        onClick={() => setDraft({
          ...newTerminalMacro(),
          scope_type: activeHost ? 'host' : 'global',
          scope_id: activeHost?.id,
        })}>+ {t('terminal.lib.new')}</button>
    </div>
    {runningState?.phase === 'running' && <div className="terminal-tools-status" role="status">
      <span>{t('terminal.macros.running', { name: runningState.name, step: runningState.step, total: runningState.total })}</span>
      <button type="button" className="btn btn-secondary btn-sm" onClick={onStop}>{t('terminal.macros.stop')}</button>
    </div>}
    <div className="terminal-library-list">
      {!macros.length && <p>{t('terminal.macros.empty')}</p>}
      {macros.map(item => {
        const matched = matchesScope(item, activeHost?.id, activeGroupIds);
        return <article className="terminal-library-card" key={item.id}>
          <div className="terminal-card-title">
            <strong title={item.name}>{item.name}</strong>
            {item.shortcut && <span className="badge badge-info">{displayMacroShortcut(item.shortcut)}</span>}
            {item.run_on_connect && <span className="badge badge-secondary">{t('terminal.macros.autoLoginBadge')}</span>}
          </div>
          <small>{t('terminal.macros.summary', { count: item.steps.length })} · {t(`terminal.lib.${item.scope_type}`)}</small>
          <div className="terminal-card-actions">
            <label className="terminal-check">
              <input type="checkbox" checked={item.enabled} disabled={busy}
                onChange={() => void onSave({ ...item, enabled: !item.enabled })} />
              <span>{t('terminal.macros.enabled')}</span>
            </label>
            <IconButton icon="play" label={t('terminal.macros.runNow')} disabled={!connected || !item.enabled || !matched}
              onClick={() => onRun(item)} />
            <IconButton icon="edit" label={t('terminal.toolsEdit')} disabled={busy} onClick={() => setDraft(item)} />
            <IconButton icon="trash" label={t('terminal.toolsRemove')} disabled={busy} onClick={() => onRemove(item.id)} />
          </div>
        </article>;
      })}
    </div>
  </>;
}
