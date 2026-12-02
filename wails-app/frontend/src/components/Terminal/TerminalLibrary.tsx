import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useI18n } from '../../i18n';
import { api, type Group, type SSHCredential } from '../../services/api';
import { commandParameters, matchesCommand, matchesScope, renderCommand, terminalEntryID,
  type AutoRespondRule, type QuickCommand, type Scope } from '../../services/terminal-library';
import { buildPlaybookFromCommands } from '../../services/terminal-playbooks';
import type { TerminalAsset, TerminalHost } from '../../services/terminal';
import { IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';

export type RunCommand = (item: QuickCommand, execute?: boolean) => void;
export type TerminalLibraryView = 'commands' | 'responses' | 'macros' | 'workflows';

const categories = ['system', 'docker', 'network', 'custom'] as const;
const builtinEnglish = ['Disk usage', 'Memory usage', 'Uptime', 'Kernel information', 'Running processes', 'Block devices',
  'Failed services', 'Service status', 'Recent journal entries', 'Docker containers', 'Docker images', 'Container logs',
  'Docker disk usage', 'Network interfaces', 'Routing table', 'Listening ports', 'DNS configuration'];
const builtinChinese = ['磁盘用量', '内存用量', '系统运行时间', '内核信息', '运行中的进程', '块设备', '失败的服务',
  '查看服务状态', '最近的系统日志', '容器列表', '容器镜像', '容器日志', 'Docker 磁盘用量', '网络接口', '路由表', '监听端口', 'DNS 配置'];

export function commandName(item: QuickCommand, zh: boolean) {
  const index = Number(item.id.match(/^builtin-(\d+)$/)?.[1]) - 1;
  return zh && builtinEnglish[index] === item.name ? builtinChinese[index] ?? item.name : item.name;
}

function newCommand(): QuickCommand {
  return { id: terminalEntryID(), name: '', command: '', category: 'custom', tags: [], scope_type: 'global',
    exec_mode: 'insert', risk_level: 'normal', pinned: false, pin_order: 0, use_count: 0 };
}

function newResponse(): AutoRespondRule {
  return { id: terminalEntryID(), name: '', pattern: '', is_regex: false, action_type: 'notify', scope_type: 'global',
    append_enter: true, one_shot: false, cooldown_ms: 3000, enabled: true };
}

type Assets = { hosts: TerminalAsset[]; groups: Group[] };

function ScopeFields({ scope, update, hosts, groups, hostOnly }: Assets & {
  scope: Scope; update: (scope: Scope) => void; hostOnly?: boolean;
}) {
  const { t } = useI18n();
  return <>
    <label>{t('terminal.lib.scope')}
      <select className="form-input" value={scope.scope_type} disabled={hostOnly}
        onChange={event => update({ scope_type: event.target.value as Scope['scope_type'], scope_id: undefined })}>
        {(['global', 'group', 'host'] as const).map(value => <option key={value} value={value}>{t(`terminal.lib.${value}`)}</option>)}
      </select>
    </label>
    {scope.scope_type !== 'global' && <select className="form-input" aria-label={t('terminal.lib.scopeTarget')} required
      value={scope.scope_id || ''} onChange={event => update({ ...scope, scope_id: Number(event.target.value) })}>
      <option value="">{t('terminal.lib.scopeTarget')}</option>
      {scope.scope_type === 'group'
        ? groups.map(group => <option key={group.id} value={group.id}>{group.name}</option>)
        : hosts.map(host => <option key={host.id} value={host.id}>{host.name || host.ip}</option>)}
    </select>}
  </>;
}

export function TerminalLibrary({ view, setView, commands, allCommands, rules, hosts, groups, activeHost, activeGroupIds, connected, enabled, hits, pinnedBar, busy, error, isLocal = false,
  onToggle, onBar, onClose, onRun, onSaveCommand, onSaveRule, onRemoveCommand, onRemoveRule, onPin, onImport, onExport, onPlaybookCreated, macrosPanel, children }: Assets & {
  view: TerminalLibraryView; setView: (view: TerminalLibraryView) => void;
  commands: QuickCommand[]; allCommands?: QuickCommand[]; rules: AutoRespondRule[]; activeHost?: TerminalHost; activeGroupIds: number[];
  connected: boolean; enabled: boolean; hits: number; pinnedBar: boolean;
  busy: boolean; error: string; isLocal?: boolean;
  onToggle: () => void; onBar: () => void; onClose: () => void; onRun: RunCommand;
  onSaveCommand: (command: QuickCommand) => Promise<boolean>; onSaveRule: (rule: AutoRespondRule) => Promise<boolean>;
  onRemoveCommand: (id: string) => void; onRemoveRule: (id: string) => void;
  onPin: (item: QuickCommand) => void; onImport: () => void; onExport: () => void;
  onPlaybookCreated: (projectId: number, openNow: boolean) => void;
  macrosPanel?: ReactNode;
  children: ReactNode;
}) {
  const { t, language } = useI18n();
  const toast = useToast();
  const libraryCommands = allCommands ?? commands;
  const [query, setQuery] = useState('');
  const [category, setCategory] = useState('all');
  const [draft, setDraft] = useState<QuickCommand>();
  const [tags, setTags] = useState('');
  const [rule, setRule] = useState<AutoRespondRule>();
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);
  const [selectMode, setSelectMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [draftCommands, setDraftCommands] = useState<QuickCommand[]>();
  const [pbName, setPbName] = useState('');
  const [pbHosts, setPbHosts] = useState('all');
  const [creatingPb, setCreatingPb] = useState(false);
  const [pbError, setPbError] = useState('');

  useEffect(() => {
    if (rule?.action_type !== 'send_secret') return;
    let current = true;
    api.inventory.listSSHCredentials().then(items => { if (current) setCredentials(items); }).catch(() => {});
    return () => { current = false; };
  }, [rule?.action_type]);

  function changeView(next: TerminalLibraryView) {
    setDraft(undefined);
    setRule(undefined);
    setSelectMode(false);
    setSelectedIds([]);
    setView(next);
  }
  function edit(item: QuickCommand) {
    setDraft(item);
    setTags((item.tags ?? []).join(', '));
  }
  async function saveCommand(event: FormEvent) {
    event.preventDefault();
    if (draft && await onSaveCommand({ ...draft, tags: tags.split(/[,，]/).map(tag => tag.trim()).filter(Boolean) })) setDraft(undefined);
  }
  async function saveRule(event: FormEvent) {
    event.preventDefault();
    if (rule && await onSaveRule(rule)) setRule(undefined);
  }

  function openPlaybookBuilder(items: QuickCommand[]) {
    if (!items.length) {
      toast.warning(t('terminal.toPlaybook.selectAtLeastOne'));
      return;
    }
    const defaultName = items.length === 1
      ? commandName(items[0], language === 'zh')
      : `${activeHost?.name || activeHost?.ip || 'Terminal'} Playbook`;
    const firstGroup = groups.find(group => activeGroupIds.includes(group.id))?.name;
    setPbName(defaultName);
    setPbHosts(firstGroup || activeHost?.ip || 'all');
    setPbError('');
    setDraftCommands(items);
  }

  const generatedYaml = useMemo(() => {
    if (!draftCommands?.length) return '';
    return buildPlaybookFromCommands({
      name: pbName,
      targetHosts: pbHosts,
      commands: draftCommands.map(item => ({ ...item, name: commandName(item, language === 'zh') })),
    });
  }, [draftCommands, pbName, pbHosts, language]);

  async function submitCreatePlaybook(openNow: boolean) {
    if (!draftCommands?.length || creatingPb) return;
    const trimmedName = pbName.trim();
    if (!trimmedName) return;
    setCreatingPb(true);
    setPbError('');
    try {
      const id = await api.projects.create({ name: trimmedName, config: generatedYaml });
      toast.success(t('terminal.toPlaybook.created', { name: trimmedName }));
      setDraftCommands(undefined);
      setSelectMode(false);
      setSelectedIds([]);
      onPlaybookCreated(id, openNow);
    } catch (failure) {
      setPbError(String(failure));
    } finally {
      setCreatingPb(false);
    }
  }

  const shown = commands.filter(item => (category === 'all' || (category === 'frequent' ? item.pinned || item.use_count > 0 : item.category === category)) &&
    matchesCommand(item, query, commandName(item, language === 'zh')));

  const matchedRuleCount = rules.filter(item => item.enabled && matchesScope(item, activeHost?.id, activeGroupIds)).length;

  const effectiveView: TerminalLibraryView = isLocal && view !== 'commands' ? 'commands' : view;

  return <aside className="terminal-tools terminal-library" aria-label={t('terminal.lib.title')}>
    <div className="terminal-tools-head">
      <h2>{t('terminal.lib.title')}</h2>
      {(effectiveView === 'commands' || effectiveView === 'responses') && <button type="button" className="btn btn-primary btn-sm terminal-library-new" disabled={busy}
        onClick={() => effectiveView === 'commands' ? edit(newCommand()) : setRule(newResponse())}>+ {t('terminal.lib.new')}</button>}
      <IconButton icon="close" label={t('terminal.toolsClose')} onClick={onClose} />
    </div>
    <div className="terminal-library-segments" role="group" aria-label={t('terminal.lib.title')}>
      {(['commands', 'responses', 'macros', 'workflows'] as const).map(tab => {
        const sshOnlyDisabled = isLocal && tab !== 'commands';
        return <button type="button" key={tab} aria-pressed={effectiveView === tab}
          disabled={sshOnlyDisabled} title={sshOnlyDisabled ? t('terminal.local.sshOnlyFeature') : undefined}
          onClick={() => changeView(tab)}>{t(`terminal.lib.${tab}`)}</button>;
      })}
    </div>
    {error && <p role="alert" className="terminal-workspace-error">{error}</p>}
    {effectiveView === 'workflows' ? children : effectiveView === 'macros' ? macrosPanel : effectiveView === 'commands' ? draft ? <form className="terminal-tools-editor" onSubmit={saveCommand}>
      <fieldset disabled={busy}>
        <label>{t('terminal.toolsName')}<input autoFocus className="form-input" required maxLength={80} value={draft.name}
          onChange={event => setDraft({ ...draft, name: event.target.value })} /></label>
        <label>{t('terminal.toolsCommand')}<textarea className="form-input" rows={4} required maxLength={8192}
          value={draft.command} onChange={event => setDraft({ ...draft, command: event.target.value })} /></label>
        <small>{t('terminal.lib.paramHint')} <code>{'{{name:default}} · {{name:a|b}} · ${cursor}'}</code></small>
        <label>{t('terminal.lib.category')}
          <select className="form-input" value={draft.category} onChange={event => setDraft({ ...draft, category: event.target.value as QuickCommand['category'] })}>
            {categories.map(value => <option key={value} value={value}>{t(`terminal.lib.${value}`)}</option>)}
          </select>
        </label>
        <label>{t('terminal.lib.tags')}<input className="form-input" value={tags} onChange={event => setTags(event.target.value)} /></label>
        <ScopeFields scope={draft} hosts={hosts} groups={groups} update={scope => setDraft({ ...draft, ...scope })} />
        <label>{t('terminal.lib.mode')}
          <select className="form-input" value={draft.exec_mode} onChange={event => setDraft({ ...draft, exec_mode: event.target.value as QuickCommand['exec_mode'] })}>
            <option value="insert">{t('terminal.toolsInsert')}</option><option value="execute">{t('terminal.toolsSend')}</option>
          </select>
        </label>
        <label>{t('terminal.lib.risk')}
          <select className="form-input" value={draft.risk_level} onChange={event => {
            const risk = event.target.value as QuickCommand['risk_level'];
            setDraft({ ...draft, risk_level: risk, exec_mode: risk === 'danger' ? 'insert' : draft.exec_mode });
          }}>
            {(['normal', 'confirm', 'danger'] as const).map(value => <option key={value} value={value}>{t(`terminal.lib.${value}`)}</option>)}
          </select>
        </label>
      </fieldset>
      <EditorButtons busy={busy} cancel={() => setDraft(undefined)} />
    </form> : <>
      <input className="form-input" type="search" value={query} onChange={event => setQuery(event.target.value)}
        placeholder={t('terminal.lib.search')} aria-label={t('terminal.lib.search')} />
      <div className="terminal-library-filters" role="group" aria-label={t('terminal.lib.category')}>
        {['all', 'frequent', ...categories].map(value => <button type="button" key={value} aria-pressed={category === value}
          onClick={() => setCategory(value)}>{t(`terminal.lib.${value}`)}</button>)}
      </div>
      {selectMode && <div className="terminal-library-selectbar">
        <button type="button" className="btn btn-primary btn-sm" disabled={!selectedIds.length}
          onClick={() => openPlaybookBuilder(commands.filter(item => selectedIds.includes(item.id)))}>
          {t('terminal.toPlaybook.create', { count: selectedIds.length })}
        </button>
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => { setSelectMode(false); setSelectedIds([]); }}>
          {t('terminal.toPlaybook.cancel')}
        </button>
      </div>}
      <div className="terminal-library-list">
        {!shown.length && <p>{t('terminal.toolsEmpty')}</p>}
        {shown.map(item => {
          const checked = selectedIds.includes(item.id);
          return <article className={`terminal-library-card ${checked ? 'is-selected' : ''}`} key={item.id}>
            <div className="terminal-card-title">
              {selectMode && <input type="checkbox" checked={checked} aria-label={commandName(item, language === 'zh')}
                onChange={event => setSelectedIds(prev => event.target.checked ? [...prev, item.id] : prev.filter(id => id !== item.id))} />}
              <strong title={commandName(item, language === 'zh')}>{commandName(item, language === 'zh')}</strong>
              <span className="badge badge-info">{t(`terminal.lib.${item.category}`)}</span>
              {commandParameters(item.command).length > 0 && <span className="badge badge-secondary">{t('terminal.lib.params')}</span>}
              {item.risk_level !== 'normal' && <span className={`badge badge-${item.risk_level === 'danger' ? 'danger' : 'warning'}`}>{t(`terminal.lib.${item.risk_level}`)}</span>}
            </div>
            <code title={item.command}>{item.command}</code>
            <div className="terminal-card-actions">
              {item.scope_type !== 'global' && <span className="badge badge-info">{t(item.scope_type === 'group' ? 'terminal.lib.groupMatch' : 'terminal.lib.hostMatch')}</span>}
              <IconButton icon="pin" label={t(item.pinned ? 'terminal.lib.unpin' : 'terminal.lib.pin')} disabled={busy} aria-pressed={item.pinned} onClick={() => onPin(item)} />
              <IconButton icon="playbook" label={t('terminal.toPlaybook.enter')} disabled={busy} onClick={() => openPlaybookBuilder([item])} />
              <IconButton icon="copy" label={t('terminal.toolsInsert')} disabled={!connected} onClick={() => onRun(item, false)} />
              <IconButton icon="play" label={t('terminal.toolsSend')} disabled={!connected} onClick={() => onRun(item, true)} />
              <IconButton icon="edit" label={t('terminal.toolsEdit')} disabled={busy} onClick={() => edit(item)} />
              <IconButton icon="trash" label={t('terminal.toolsRemove')} disabled={busy} onClick={() => onRemoveCommand(item.id)} />
            </div>
          </article>;
        })}
      </div>
      <footer className="terminal-library-footer">
        <label className="terminal-check"><input type="checkbox" checked={pinnedBar} onChange={onBar} />{t('terminal.lib.pinnedBar')}</label>
        <IconButton icon="playbook" label={t('terminal.toPlaybook.enter')} aria-pressed={selectMode} disabled={busy || !commands.length}
          onClick={() => { setSelectMode(value => !value); setSelectedIds([]); }} />
        <IconButton icon="upload" label={t('terminal.lib.import')} disabled={busy} onClick={onImport} />
        <IconButton icon="download" label={t('terminal.lib.export')} disabled={busy} onClick={onExport} />
      </footer>
    </> : rule ? <form className="terminal-tools-editor" onSubmit={saveRule}>
      <fieldset disabled={busy}>
        <label>{t('terminal.toolsName')}<input autoFocus className="form-input" required maxLength={80} value={rule.name}
          onChange={event => setRule({ ...rule, name: event.target.value })} /></label>
        <label>{t('terminal.lib.pattern')}<input className="form-input" required maxLength={512} value={rule.pattern}
          onChange={event => setRule({ ...rule, pattern: event.target.value })} /></label>
        <small>{t('terminal.lib.patternHint')}</small>
        <label className="terminal-check"><input type="checkbox" checked={rule.is_regex} disabled={rule.action_type === 'send_secret'}
          onChange={event => setRule({ ...rule, is_regex: event.target.checked })} />{t('terminal.lib.regex')}</label>
        <label>{t('terminal.lib.action')}
          <select className="form-input" value={rule.action_type} onChange={event => {
            const action = event.target.value as AutoRespondRule['action_type'];
            setRule({ ...rule, action_type: action, response_text: undefined, secret_ref: undefined, command_id: undefined,
              ...(action === 'send_secret' ? { scope_type: 'host', scope_id: undefined, is_regex: false, one_shot: true } : {}),
              ...(action === 'run_command' ? { append_enter: true } : {}) });
          }}>
            {(['notify', 'send_text', 'send_secret', 'run_command'] as const).map(value => <option key={value} value={value}>{t(`terminal.lib.${value}`)}</option>)}
          </select>
        </label>
        {rule.action_type === 'send_text' && <label>{t('terminal.toolsReply')}
          <input className="form-input" value={rule.response_text ?? ''} maxLength={4096}
            onChange={event => setRule({ ...rule, response_text: event.target.value })} />
        </label>}
        {rule.action_type === 'run_command' && (() => {
          const picked = libraryCommands.find(item => item.id === rule.command_id);
          return <>
            <label>{t('terminal.lib.selectCommand')}
              <select className="form-input" required value={rule.command_id || ''}
                onChange={event => setRule({ ...rule, command_id: event.target.value })}>
                <option value="">{t('terminal.lib.selectCommandPlaceholder')}</option>
                {libraryCommands.map(item => (
                  <option key={item.id} value={item.id}>
                    {commandName(item, language === 'zh')} — {item.command.replace(/\s+/g, ' ').slice(0, 48)}
                  </option>
                ))}
              </select>
            </label>
            {picked && <code title={picked.command}>{picked.command}</code>}
            {rule.command_id && !picked && <small className="terminal-workspace-error">{t('terminal.lib.missingCommand')}</small>}
          </>;
        })()}
        <ScopeFields scope={rule} hosts={hosts} groups={groups} hostOnly={rule.action_type === 'send_secret'}
          update={scope => setRule({ ...rule, ...scope })} />
        {rule.action_type === 'send_secret' && <label>{t('terminal.lib.credential')}
          <select className="form-input" required value={rule.secret_ref || ''}
            onChange={event => setRule({ ...rule, secret_ref: Number(event.target.value) })}>
            <option value="">{t('terminal.lib.credential')}</option>
            {credentials.filter(item => item.method !== 'key').map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>
        </label>}
        {rule.action_type !== 'notify' && <label className="terminal-check"><input type="checkbox" checked={rule.append_enter}
          onChange={event => setRule({ ...rule, append_enter: event.target.checked })} />{t('terminal.lib.appendEnter')}</label>}
        <label className="terminal-check"><input type="checkbox" checked={rule.one_shot} disabled={rule.action_type === 'send_secret'}
          onChange={event => setRule({ ...rule, one_shot: event.target.checked })} />{t('terminal.lib.once')}</label>
        <label>{t('terminal.lib.cooldown')}<input className="form-input" required type="number" min={1000} max={3600000}
          value={rule.cooldown_ms || ''} onChange={event => setRule({ ...rule, cooldown_ms: Number(event.target.value) })} /></label>
      </fieldset>
      <EditorButtons busy={busy} cancel={() => setRule(undefined)} />
    </form> : <>
      <div className="terminal-library-footer">
        <label className="terminal-check"><input type="checkbox" checked={enabled} onChange={onToggle} />{t('terminal.lib.rulesEnabled')}</label>
        <small>{t('terminal.lib.hits', { count: hits })}</small>
      </div>
      {rules.length > 0 && <div className="terminal-responses-summary">
        <small>{t('terminal.lib.rulesMatchedCount', { matched: matchedRuleCount, total: rules.length })}</small>
        {!enabled && matchedRuleCount > 0 && <p className="terminal-responses-hint" role="status">{t('terminal.lib.rulesDisabledHint')}</p>}
      </div>}
      <div className="terminal-library-list">
        {!rules.length && <p>{t('terminal.lib.noRules')}</p>}
        {rules.map(item => {
          const matchesCurrent = matchesScope(item, activeHost?.id, activeGroupIds);
          const linkedCommand = item.action_type === 'run_command'
            ? libraryCommands.find(cmd => cmd.id === item.command_id)
            : undefined;
          return <article className="terminal-library-card" key={item.id}>
            <div className="terminal-card-title"><strong>{item.name}</strong><span className="badge badge-secondary">{item.cooldown_ms}ms</span></div>
            <code title={item.pattern}>{item.is_regex ? `/${item.pattern}/` : item.pattern}</code>
            {item.action_type === 'run_command' && (
              <small title={linkedCommand?.command}>
                {linkedCommand
                  ? `→ ${commandName(linkedCommand, language === 'zh')} (${linkedCommand.command})`
                  : t('terminal.lib.missingCommand')}
              </small>
            )}
            <div className="terminal-card-actions">
              <span className="badge badge-info">{t(`terminal.lib.${item.action_type}`)}</span>
              {item.scope_type !== 'global' && <span className={`badge ${matchesCurrent ? 'badge-success' : 'badge-secondary'}`}>
                {t(matchesCurrent ? (item.scope_type === 'group' ? 'terminal.lib.groupMatch' : 'terminal.lib.hostMatch') : 'terminal.lib.otherScope')}
              </span>}
              <input type="checkbox" aria-label={item.name} checked={item.enabled} disabled={busy}
                onChange={event => void onSaveRule({ ...item, enabled: event.target.checked })} />
              <IconButton icon="edit" label={t('terminal.toolsEdit')} disabled={busy} onClick={() => setRule(item)} />
              <IconButton icon="trash" label={t('terminal.toolsRemove')} disabled={busy} onClick={() => onRemoveRule(item.id)} />
            </div>
          </article>;
        })}
      </div>
    </>}
    {draftCommands && <TerminalModal title={t('terminal.toPlaybook.title')} close={() => { if (!creatingPb) setDraftCommands(undefined); }}>
      <form className="terminal-tools-editor" onSubmit={event => { event.preventDefault(); void submitCreatePlaybook(false); }}>
        <label>{t('terminal.toPlaybook.name')}
          <input autoFocus required maxLength={120} className="form-input" value={pbName} onChange={event => setPbName(event.target.value)} />
        </label>
        <label>{t('terminal.toPlaybook.hosts')}
          <input required maxLength={240} className="form-input" value={pbHosts} onChange={event => setPbHosts(event.target.value)} />
        </label>
        <label>{t('terminal.toPlaybook.preview')}
          <pre className="terminal-command-preview">{generatedYaml}</pre>
        </label>
        {pbError && <p role="alert" className="terminal-workspace-error">{pbError}</p>}
        <div className="terminal-tools-actions">
          <button type="button" className="btn btn-secondary btn-sm" disabled={creatingPb} onClick={() => setDraftCommands(undefined)}>{t('common.cancel')}</button>
          <button type="submit" className="btn btn-secondary btn-sm" disabled={creatingPb || !pbName.trim()}>{t('terminal.toPlaybook.submit')}</button>
          <button type="button" className="btn btn-primary btn-sm" disabled={creatingPb || !pbName.trim()}
            onClick={() => void submitCreatePlaybook(true)}>{t('terminal.toPlaybook.submitAndOpen')}</button>
        </div>
      </form>
    </TerminalModal>}
  </aside>;
}

function EditorButtons({ cancel, busy }: { cancel: () => void; busy: boolean }) {
  const { t } = useI18n();
  return <div className="terminal-tools-actions">
    <button type="button" className="btn btn-secondary btn-sm" onClick={cancel}>{t('common.cancel')}</button>
    <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{t('common.save')}</button>
  </div>;
}

export function TerminalModal({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const { t } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => { if (!ref.current?.open) ref.current?.showModal(); }, []);
  return <dialog ref={ref} className="modal inventory-dialog terminal-library-modal" aria-label={title}
    onCancel={event => { event.preventDefault(); close(); }}
    onKeyDown={event => { if (event.key === 'Escape') { event.preventDefault(); close(); } }}>
    <header className="modal-header"><h2 className="modal-title">{title}</h2>
      <IconButton icon="close" label={t('common.cancel')} onClick={close} /></header>
    <div className="terminal-library-modal-body">{children}</div>
  </dialog>;
}

export function CommandParameters({ item, execute, count, close, submit }: {
  item: QuickCommand; execute: boolean; count: number; close: () => void;
  submit: (rendered: ReturnType<typeof renderCommand>, execute: boolean) => void;
}) {
  const { t, language } = useI18n();
  const parameters = commandParameters(item.command);
  const [values, setValues] = useState(() => Object.fromEntries(parameters.map(parameter => [parameter.name, parameter.value])));
  const [armed, setArmed] = useState(false);
  const [error, setError] = useState(false);
  const preview = renderCommand(item.command, values);
  const risky = item.risk_level === 'danger';
  function run(doExecute: boolean) {
    if (parameters.some(parameter => !values[parameter.name]?.trim())) { setError(true); return; }
    if (doExecute && risky && !armed) { setArmed(true); return; }
    submit(preview, doExecute);
  }
  return <TerminalModal title={commandName(item, language === 'zh')} close={close}>
    <form className="terminal-tools-editor" onSubmit={event => { event.preventDefault(); run(execute); }}>
      {parameters.map(parameter => <label key={parameter.name}>{parameter.name}
        {parameter.options ? <select className="form-input" value={values[parameter.name]} onChange={event => {
          setArmed(false); setValues({ ...values, [parameter.name]: event.target.value });
        }}>
          {parameter.options.map((option, index) => <option key={index}>{option}</option>)}
        </select> : <input className="form-input" required value={values[parameter.name]} onChange={event => {
          setArmed(false); setValues({ ...values, [parameter.name]: event.target.value });
        }} />}
      </label>)}
      <pre className="terminal-command-preview">{preview.text}</pre>
      {count > 1 && <p>{t('terminal.lib.targets', { count })}</p>}
      {(risky || item.risk_level === 'confirm') && <p className="terminal-command-warning">
        {t(armed ? 'terminal.lib.dangerConfirm' : risky ? 'terminal.lib.dangerHint' : 'terminal.lib.confirmHint')}
      </p>}
      {error && <p role="alert">{t('terminal.lib.fillParams')}</p>}
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" onClick={close}>{t('common.cancel')}</button>
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => run(false)}>{t('terminal.toolsInsert')}</button>
        <button type="button" className={`btn btn-sm ${risky ? 'btn-danger' : 'btn-primary'}`}
          onClick={() => run(true)}>{t(armed ? 'terminal.lib.confirmExecute' : 'terminal.toolsSend')}</button>
      </div>
    </form>
  </TerminalModal>;
}

export function CommandPalette({ commands, close, run }: { commands: QuickCommand[]; close: () => void; run: RunCommand }) {
  const { t, language } = useI18n();
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState(0);
  const options = commands.filter(item => matchesCommand(item, query, commandName(item, language === 'zh')));
  const optionRefs = useRef<(HTMLButtonElement | null)[]>([]);
  useEffect(() => { optionRefs.current[selected]?.scrollIntoView({ block: 'nearest' }); }, [selected, query]);
  return <TerminalModal title={t('terminal.lib.title')} close={close}>
    <input autoFocus type="search" className="form-input" placeholder={t('terminal.lib.search')} aria-label={t('terminal.lib.search')}
      value={query} onChange={event => { setQuery(event.target.value); setSelected(0); }}
      onKeyDown={event => {
        if (event.key === 'Enter' && options[selected]) { event.preventDefault(); run(options[selected]); }
        if ((event.key === 'ArrowDown' || event.key === 'ArrowUp') && options.length) {
          event.preventDefault();
          setSelected((selected + (event.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length);
        }
      }} />
    <div className="terminal-palette-results">
      {options.map((item, index) => <button type="button" key={item.id} data-active={index === selected}
        ref={element => { optionRefs.current[index] = element; }} onClick={() => run(item)}>
        <strong>{commandName(item, language === 'zh')}</strong><code>{item.command}</code>
      </button>)}
      {!options.length && <p>{t('terminal.noMatches')}</p>}
    </div>
  </TerminalModal>;
}
