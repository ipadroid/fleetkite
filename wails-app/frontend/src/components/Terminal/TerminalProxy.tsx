import { useEffect, useState, type FormEvent } from 'react';
import { ClipboardSetText } from '../../../wailsjs/runtime/runtime';
import { useI18n } from '../../i18n';
import { api } from '../../services/api';
import { forwardEndpoint, type ActiveForward, type AgentMode, type ForwardMode, type ForwardRule,
  type TerminalAgent, type TerminalProxyState } from '../../services/terminal-proxy';
import { terminalEndpoint, type TerminalHost, type TerminalPhase } from '../../services/terminal';
import { Icon, IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';
import { TerminalModal } from './TerminalLibrary';
import './TerminalProxy.css';

const presets = [
  { name: 'SOCKS5', mode: 'dynamic', bindPort: 1080, targetPort: 0 },
  { name: 'MySQL', mode: 'local', bindPort: 13306, targetPort: 3306 },
  { name: 'PostgreSQL', mode: 'local', bindPort: 15432, targetPort: 5432 },
  { name: 'Redis', mode: 'local', bindPort: 16379, targetPort: 6379 },
] as const;

const initialRule: ForwardRule = { id: '', name: '', mode: 'local', bindHost: '127.0.0.1', bindPort: 0,
  targetHost: '127.0.0.1', targetPort: 0, autoStart: false, closeWithSession: true };

function traffic(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  const unit = Math.min(3, Math.floor(Math.log(bytes) / Math.log(1024)));
  return `${(bytes / 1024 ** unit).toFixed(1)} ${['B', 'KiB', 'MiB', 'GiB'][unit]}`;
}

function ForwardEditor({ rule, busy, error, close, save }: {
  rule: ForwardRule; busy: boolean; error?: string; close: () => void; save: (rule: ForwardRule) => void;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = useState(rule);
  const [exposedConfirm, setExposedConfirm] = useState<string>();
  function submit(event: FormEvent) {
    event.preventDefault();
    const bind = draft.bindHost.trim() || '127.0.0.1';
    if (draft.mode !== 'dynamic' && !/^(127(?:\.\d{1,3}){3}|\[?::1\]?)$/.test(bind) && exposedConfirm !== bind) {
      setExposedConfirm(bind);
      return;
    }
    save({ ...draft, bindHost: bind });
  }

  return <TerminalModal title={t(draft.id ? 'terminal.forward.edit' : 'terminal.forward.new')} close={() => { if (!busy) close(); }}>
    <form className="terminal-forward-form" onSubmit={submit}>
      <fieldset disabled={busy}>
        <div className="terminal-forward-presets" role="group" aria-label={t('terminal.forward.presets')}>
          {presets.map(preset => <button type="button" key={preset.name} className="btn btn-secondary btn-sm"
            onClick={() => setDraft({ ...draft, ...preset, bindHost: '127.0.0.1', targetHost: '127.0.0.1' })}>
            {preset.name} :{preset.bindPort}
          </button>)}
        </div>
        <label>{t('terminal.forward.name')}<input autoFocus required maxLength={100} className="form-input" value={draft.name}
          onChange={event => setDraft({ ...draft, name: event.target.value })} /></label>
        <label>{t('terminal.forward.mode')}<select className="form-input" value={draft.mode}
          onChange={event => setDraft({ ...draft, mode: event.target.value as ForwardMode })}>
          {(['local', 'dynamic', 'remote'] as const).map(mode => <option key={mode} value={mode}>{t(`terminal.forward.${mode}`)}</option>)}
        </select></label>
        <div className="terminal-forward-fields">
          <label>{t('terminal.forward.bindHost')}<input className="form-input" placeholder="127.0.0.1" spellCheck={false} value={draft.bindHost}
            onChange={event => setDraft({ ...draft, bindHost: event.target.value })} /></label>
          <label>{t('terminal.forward.bindPort')}<input required type="number" min={1} max={65535} className="form-input" value={draft.bindPort || ''}
            onChange={event => setDraft({ ...draft, bindPort: Number(event.target.value) })} /></label>
        </div>
        {draft.mode !== 'dynamic' && <div className="terminal-forward-fields">
          <label>{t('terminal.forward.targetHost')}<input required className="form-input" spellCheck={false} value={draft.targetHost}
            onChange={event => setDraft({ ...draft, targetHost: event.target.value })} /></label>
          <label>{t('terminal.forward.targetPort')}<input required type="number" min={1} max={65535} className="form-input" value={draft.targetPort || ''}
            onChange={event => setDraft({ ...draft, targetPort: Number(event.target.value) })} /></label>
        </div>}
        <small>{t(`terminal.forward.hint.${draft.mode}`)}</small>
        <label className="terminal-forward-check"><input type="checkbox" checked={draft.autoStart}
          onChange={event => setDraft({ ...draft, autoStart: event.target.checked })} />{t('terminal.forward.autoStart')}</label>
        {draft.mode !== 'remote' && <label className="terminal-forward-check"><input type="checkbox" checked={draft.closeWithSession}
          onChange={event => setDraft({ ...draft, closeWithSession: event.target.checked })} />{t('terminal.forward.closeWithSession')}</label>}
      </fieldset>
      {exposedConfirm && <p className="terminal-command-warning" role="alert">{t('terminal.forward.exposedBind', { bind: exposedConfirm })}</p>}
      {error && <p className="terminal-workspace-error" role="alert">{error}</p>}
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={close}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{t('common.save')}</button>
      </div>
    </form>
  </TerminalModal>;
}

export function TerminalProxy({ host, token, phase, onAgentMode, onEditConnection, onClose }: {
  host?: TerminalHost; token?: string; phase?: TerminalPhase;
  onAgentMode: (mode: AgentMode) => void; onEditConnection: () => void; onClose: () => void;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const [section, setSection] = useState<'forwards' | 'route'>('forwards');
  const [state, setState] = useState<TerminalProxyState>();
  const [agent, setAgent] = useState<TerminalAgent>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [readError, setReadError] = useState('');
  const [revision, setRevision] = useState(0);
  const [agentRevision, setAgentRevision] = useState(0);
  const [draft, setDraft] = useState<ForwardRule>();
  const [menu, setMenu] = useState<string>();
  const [confirmAction, setConfirmAction] = useState<{ title: string; message: string; danger?: boolean; run: () => void }>();
  const connected = phase === 'connected';
  const rules = state?.rules ?? [];
  const active = rules.filter(rule => rule.status === 'running');
  const hasStarted = rules.some(rule => rule.status === 'running' || rule.status === 'starting');

  useEffect(() => {
    let current = true;
    api.terminal.agentStatus().then(value => { if (current) setAgent(value); }).catch(failure => {
      if (current) setAgent({ available: false, keys: [], error: String(failure) });
    });
    return () => { current = false; };
  }, [agentRevision, phase]);

  useEffect(() => {
    if (!token) return;
    let current = true;
    let timer: number | undefined;
    const refresh = async () => {
      try {
        const value = await api.terminal.proxyState(token);
        if (current) { setState(value); setReadError(''); }
      } catch (failure) {
        if (current) setReadError(String(failure));
      } finally {
        if (current) timer = window.setTimeout(() => void refresh(), 900);
      }
    };
    void refresh();
    return () => { current = false; window.clearTimeout(timer); };
  }, [token, phase, revision]);

  async function mutate(work: (token: string) => Promise<void>) {
    if (!token || busy) return false;
    setBusy(true);
    setError('');
    try {
      await work(token);
      setRevision(value => value + 1);
      return true;
    } catch (failure) {
      setError(String(failure));
      setRevision(value => value + 1);
      return false;
    } finally { setBusy(false); }
  }

  async function copy(value: string) {
    try {
      if (!await ClipboardSetText(value)) throw new Error();
      toast.success(t('terminal.forward.copied'));
    } catch {
      toast.error(t('terminal.copyFailed'));
    }
  }

  function changeAgent() {
    if (!host || !token || !state || phase === 'connecting') return;
    const enabled = state.agentRequested;
    const target = terminalEndpoint(host);
    setConfirmAction({
      title: t('terminal.forward.agentToggle'),
      message: t(enabled ? 'terminal.forward.agentDisableConfirm' : 'terminal.forward.agentEnableConfirm', { target }),
      run: () => onAgentMode(enabled ? 'off' : 'on'),
    });
  }

  function mapping(rule: ActiveForward) {
    const address = forwardEndpoint(rule.bindHost, rule.bindPort);
    if (rule.mode === 'dynamic') return `${address} ← SOCKS5`;
    return `${address} → ${forwardEndpoint(rule.targetHost, rule.targetPort)}`;
  }

  const agentLabel = agent?.available ? t('terminal.forward.agentAvailable', { count: agent.keys.length })
    : t(agent ? 'terminal.forward.agentUnavailable' : 'common.loading');
  const agentBar = <div className="terminal-proxy-agent">
    <span className="terminal-proxy-dot" data-available={agent?.available === true} />
    <span className="terminal-proxy-ellipsis" title={agent?.error || agentLabel}>{agentLabel}</span>
    <button type="button" className="terminal-proxy-switch" role="switch" aria-label={t('terminal.forward.agentToggle')}
      title={t('terminal.forward.agentToggle')} aria-checked={connected && state?.agentForwarded === true}
      disabled={!token || busy || !state || phase === 'connecting' || !agent?.available && !state.agentRequested}
      onClick={changeAgent} />
  </div>;

  return <aside className="terminal-tools terminal-proxy-pane" aria-label={t('terminal.proxy')}
    onKeyDown={event => { if (event.key === 'Escape' && menu) { event.stopPropagation(); setMenu(undefined); } }}>
    <div className="terminal-tools-head terminal-proxy-head">
      <h2>{t('terminal.proxy')}</h2>
      <button type="button" className="btn btn-primary btn-sm terminal-proxy-create" disabled={!token || busy}
        onClick={() => { setError(''); setDraft(initialRule); }}>+ {t('terminal.forward.new')}</button>
      <IconButton icon="close" label={t('terminal.toolsClose')} onClick={onClose} />
    </div>
    <div className="terminal-library-segments" role="group" aria-label={t('terminal.proxy')}>
      <button type="button" aria-pressed={section === 'forwards'} onClick={() => { setSection('forwards'); setMenu(undefined); }}>
        {t('terminal.forward.tab')}</button>
      <button type="button" aria-pressed={section === 'route'} onClick={() => { setSection('route'); setMenu(undefined); }}>
        {t('terminal.forward.routeTab')}</button>
    </div>
    {agentBar}
    {state?.agentError && <p className="terminal-workspace-error terminal-proxy-message" role="status">{state.agentError}</p>}
    {(readError || error && !draft) && <p className="terminal-workspace-error terminal-proxy-message" role="alert">{readError || error}</p>}
    {section === 'forwards' ? <>
      <div className="terminal-proxy-list">
        {!rules.length && <p className="terminal-proxy-muted">{t(token ? 'terminal.forward.empty' : 'terminal.lib.connectFirst')}</p>}
        {rules.map(rule => {
          const stoppable = rule.status === 'running' || rule.status === 'starting';
          return <article className="terminal-proxy-card" key={rule.id}>
            <div className="terminal-proxy-card-content">
              <Icon name={rule.mode === 'dynamic' ? 'proxy' : rule.mode === 'remote' ? 'external' : 'terminal'} />
              <div className="terminal-proxy-details">
                <div className="terminal-proxy-name">
                  <strong className="terminal-proxy-ellipsis" title={rule.name}>{rule.name}</strong>
                  <span className={`terminal-proxy-badge is-${rule.status}`}>{t(`terminal.forward.${rule.status}`)}</span>
                </div>
                <code className="terminal-proxy-ellipsis" title={mapping(rule)}>{mapping(rule)}</code>
                <small title={t('terminal.forward.traffic')}>↓ {traffic(rule.rxBytes)}　↑ {traffic(rule.txBytes)}</small>
              </div>
              <div className="terminal-proxy-card-actions">
                <IconButton icon={stoppable ? 'stop' : 'play'} label={t(stoppable ? 'terminal.forward.stop' : 'terminal.forward.start')}
                  disabled={!token || busy || !stoppable && !connected} onClick={() => void mutate(id =>
                    api.terminal.changeForward(id, rule.id, stoppable ? 'stop' : 'start'))} />
                <IconButton icon="more" label={t('inventory.actions')} aria-expanded={menu === rule.id}
                  onClick={() => setMenu(menu === rule.id ? undefined : rule.id)} />
              </div>
            </div>
            {rule.lastError && <p className="terminal-proxy-rule-error" role="status">{rule.lastError}</p>}
            {menu === rule.id && <div className="terminal-proxy-card-menu">
              <button type="button" className="btn btn-secondary btn-sm" disabled={stoppable || busy}
                title={stoppable ? t('terminal.forward.stopToEdit') : undefined}
                onClick={() => { setError(''); setDraft(rule); setMenu(undefined); }}>{t('inventory.edit')}</button>
              <button type="button" className="btn btn-secondary btn-sm" onClick={() => { setMenu(undefined); void copy(mapping(rule)); }}>
                {t('terminal.forward.copyMapping')}</button>
              <button type="button" className="btn btn-secondary btn-sm terminal-proxy-delete" disabled={busy}
                onClick={() => {
                  setMenu(undefined);
                  setConfirmAction({
                    title: t('inventory.delete'),
                    message: t('terminal.forward.deleteConfirm', { name: rule.name }),
                    danger: true,
                    run: () => { void mutate(id => api.terminal.changeForward(id, rule.id, 'delete')); },
                  });
                }}>{t('inventory.delete')}</button>
            </div>}
          </article>;
        })}
      </div>
      <footer className="terminal-proxy-footer">
        <span>{t('terminal.forward.activeCount', { count: active.length })}</span>
        <button type="button" className="btn btn-secondary btn-sm" disabled={!token || !hasStarted || busy}
          onClick={() => void mutate(api.terminal.stopForwards)}>{t('terminal.forward.stopAll')}</button>
      </footer>
      {host && <button type="button" className="btn btn-secondary btn-sm terminal-proxy-edit-connection" onClick={onEditConnection}>
        {t('terminal.forward.editAsset')}</button>}
    </> : <div className="terminal-proxy-list terminal-proxy-route">
      <section>
        <div className="terminal-tools-head"><h3>{t('terminal.forward.agentKeys')}</h3>
          <IconButton icon="refresh" label={t('inventory.refresh')} onClick={() => setAgentRevision(value => value + 1)} /></div>
        {!agent?.keys.length && <p className="terminal-proxy-muted">{t('terminal.forward.noKeys')}</p>}
        {agent?.keys.map((key, index) => <div className="terminal-proxy-route-item" key={`${key.fingerprint}-${index}`}>
          <Icon name="key" />
          <div className="terminal-proxy-details">
            {key.comment && <strong className="terminal-proxy-ellipsis" title={key.comment}>{key.comment}</strong>}
            <code className="terminal-proxy-ellipsis" title={key.fingerprint}>{key.fingerprint}</code>
          </div>
          <IconButton icon="copy" label={t('terminal.forward.copyFingerprint')} onClick={() => void copy(key.fingerprint)} />
        </div>)}
      </section>
      <section>
        <h3>{t('terminal.forward.route')}</h3>
        {connected && state?.route?.length ? <ol className="terminal-proxy-route-list">
          <li><Icon name="terminal" />{t('terminal.forward.localDevice')}</li>
          {state.route.map((hop, index) => {
            const endpoint = `${hop.user ? `${hop.user}@` : ''}${forwardEndpoint(hop.host, hop.port)}`;
            return <li key={`${endpoint}-${index}`}><Icon name="proxy" />
              <div className="terminal-proxy-details">
                <span>{t(index === state.route!.length - 1 ? 'terminal.forward.destination' : 'terminal.forward.jump', { number: index + 1 })}</span>
                <code className="terminal-proxy-ellipsis" title={endpoint}>{endpoint}</code>
              </div>
            </li>;
          })}
        </ol> : <p className="terminal-proxy-muted">{t('terminal.lib.connectFirst')}</p>}
        <button type="button" className="btn btn-secondary btn-sm" disabled={!host} onClick={onEditConnection}>
          {t('terminal.forward.editAsset')}</button>
      </section>
    </div>}
    {draft && <ForwardEditor rule={draft} busy={busy} error={error} close={() => { setDraft(undefined); setError(''); }}
      save={rule => void mutate(id => api.terminal.saveForward(id, rule)).then(ok => { if (ok) setDraft(undefined); })} />}
    {confirmAction && <TerminalModal title={confirmAction.title} close={() => setConfirmAction(undefined)}>
      <p>{confirmAction.message}</p>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => setConfirmAction(undefined)}>{t('common.cancel')}</button>
        <button type="button" className={`btn btn-sm ${confirmAction.danger ? 'btn-danger' : 'btn-primary'}`}
          onClick={() => { const act = confirmAction.run; setConfirmAction(undefined); act(); }}>
          {t(confirmAction.danger ? 'inventory.delete' : 'common.save')}
        </button>
      </div>
    </TerminalModal>}
  </aside>;
}
