import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type Group, type Project } from '../../services/api';
import { subscribeExecutionProgress } from '../../services/events';
import { analyzeProjectForHost, presetToQuickCommand } from '../../services/terminal-playbooks';
import type { TerminalHost } from '../../services/terminal';
import type { QuickCommand } from '../../services/terminal-library';
import type { TerminalPreset } from '../../services/terminal-presets';
import { IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';
import { TerminalModal } from './TerminalLibrary';

type MiniExecution = {
  id: number;
  projectId: number;
  projectName: string;
  checkMode: boolean;
  limit: string;
  status: 'queued' | 'running' | 'success' | 'failed' | 'stopped';
  currentTask: string;
  ok: number;
  changed: number;
  failed: number;
  lastError: string;
};

export function TerminalPlaybooks({
  activeHost,
  activeGroupIds,
  groups,
  broadcastHosts,
  projectRevision,
  onOpenProject,
  onOpenAudit,
  onImportLegacyCommands,
}: {
  activeHost?: TerminalHost;
  activeGroupIds: number[];
  groups: Group[];
  broadcastHosts: TerminalHost[];
  projectRevision: number;
  onOpenProject: (projectId: number) => void;
  onOpenAudit: () => void;
  onImportLegacyCommands: (items: QuickCommand[]) => Promise<boolean>;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const [projects, setProjects] = useState<Project[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [matchedOnly, setMatchedOnly] = useState(true);
  const [legacyPresets, setLegacyPresets] = useState<TerminalPreset[]>([]);
  const [migrating, setMigrating] = useState(false);

  // 执行参数弹窗
  const [launchTarget, setLaunchTarget] = useState<{ project: Project; checkMode: boolean }>();
  const [scopeMode, setScopeMode] = useState<'current' | 'broadcast'>('current');
  const [tags, setTags] = useState('');
  const [extraVars, setExtraVars] = useState('');
  const [launching, setLaunching] = useState(false);
  const [launchError, setLaunchError] = useState('');

  // 内嵌迷你执行状态卡片
  const [miniExec, setMiniExec] = useState<MiniExecution>();
  const [stopping, setStopping] = useState(false);

  useEffect(() => {
    let alive = true;
    setLoading(true);
    setError('');
    Promise.all([
      api.projects.list(),
      api.terminal.listPresets().catch(() => [] as TerminalPreset[]),
    ]).then(([list, presets]) => {
      if (!alive) return;
      setProjects(list ?? []);
      setLegacyPresets((presets ?? []).filter(item => item.command?.trim()));
    }).catch(failure => {
      if (alive) setError(String(failure));
    }).finally(() => {
      if (alive) setLoading(false);
    });
    return () => { alive = false; };
  }, [projectRevision]);

  // 订阅当前迷你执行的进度事件，并轮询收尾状态
  useEffect(() => {
    if (!miniExec) return;
    if (miniExec.status !== 'queued' && miniExec.status !== 'running') return;
    const execId = miniExec.id;
    let disposed = false;

    const unsubscribe = subscribeExecutionProgress(execId, progress => {
      if (disposed) return;
      setMiniExec(prev => {
        if (!prev || prev.id !== execId) return prev;
        const next = { ...prev };
        if (next.status === 'queued') next.status = 'running';
        if (progress.type === 'task_start' && progress.task) {
          next.currentTask = progress.task;
        } else if (progress.type === 'task_end') {
          const st = (progress.status || '').toLowerCase();
          if (st === 'changed') next.changed += 1;
          else if (st === 'failed') next.failed += 1;
          else if (st === 'ok') next.ok += 1;
          if (progress.err) next.lastError = progress.err;
        } else if (progress.type === 'error' && progress.err) {
          next.lastError = progress.err;
        }
        return next;
      });
    });

    const timer = window.setInterval(() => {
      void api.executions.get(execId).then(record => {
        if (disposed || !record) return;
        const st = record.status;
        if (st === 'success' || st === 'failed' || st === 'stopped' || st === 'interrupted') {
          setMiniExec(prev => prev && prev.id === execId ? {
            ...prev,
            status: st === 'interrupted' ? 'failed' : st,
            lastError: st === 'failed' && !prev.lastError ? (record.summary || '') : prev.lastError,
          } : prev);
        } else if (st === 'running') {
          setMiniExec(prev => prev && prev.id === execId && prev.status === 'queued'
            ? { ...prev, status: 'running' } : prev);
        }
      }).catch(() => {});
    }, 1500);

    return () => {
      disposed = true;
      unsubscribe();
      window.clearInterval(timer);
    };
  }, [miniExec?.id, miniExec?.status]);

  const activeGroupNames = useMemo(
    () => groups.filter(group => activeGroupIds.includes(group.id)).map(group => group.name),
    [groups, activeGroupIds],
  );

  const uniqueBroadcastIps = useMemo(() => {
    const ips = broadcastHosts.map(host => host.ip.trim()).filter(Boolean);
    return Array.from(new Set(ips));
  }, [broadcastHosts]);

  const analyzed = useMemo(() => {
    const rank = { host: 3, group: 2, all: 1, none: 0 } as const;
    return projects
      .map(project => analyzeProjectForHost(project, activeHost, activeGroupNames))
      .sort((a, b) => rank[b.matchReason] - rank[a.matchReason] || a.project.name.localeCompare(b.project.name));
  }, [projects, activeHost, activeGroupNames]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return analyzed.filter(item => {
      if (matchedOnly && activeHost && !item.matched) return false;
      if (!q) return true;
      return item.project.name.toLowerCase().includes(q) || item.hostsSummary.toLowerCase().includes(q);
    });
  }, [analyzed, matchedOnly, activeHost, query]);

  function openLaunchModal(project: Project, checkMode: boolean) {
    setLaunchTarget({ project, checkMode });
    setScopeMode(uniqueBroadcastIps.length >= 2 ? 'broadcast' : 'current');
    setTags('');
    setExtraVars('');
    setLaunchError('');
  }

  async function submitLaunch(event: FormEvent) {
    event.preventDefault();
    if (!launchTarget || launching) return;
    const limit = scopeMode === 'broadcast' && uniqueBroadcastIps.length >= 2
      ? uniqueBroadcastIps.join(',')
      : (activeHost?.ip ?? '');
    setLaunching(true);
    setLaunchError('');
    try {
      const execId = await api.executions.execute(launchTarget.project.id, {
        check_mode: launchTarget.checkMode,
        diff_mode: true,
        limit,
        tags: tags.trim() || undefined,
        extra_vars: extraVars.trim() || undefined,
      });
      setMiniExec({
        id: execId,
        projectId: launchTarget.project.id,
        projectName: launchTarget.project.name,
        checkMode: launchTarget.checkMode,
        limit,
        status: 'queued',
        currentTask: '',
        ok: 0,
        changed: 0,
        failed: 0,
        lastError: '',
      });
      toast.success(t('terminal.playbooks.launched', { id: execId }));
      setLaunchTarget(undefined);
    } catch (failure) {
      setLaunchError(String(failure));
    } finally {
      setLaunching(false);
    }
  }

  async function stopMiniExec() {
    if (!miniExec || stopping) return;
    setStopping(true);
    try {
      await api.executions.stop(miniExec.id);
    } catch (failure) {
      toast.error(String(failure));
    } finally {
      setStopping(false);
    }
  }

  async function migrateLegacy() {
    if (!legacyPresets.length || migrating) return;
    setMigrating(true);
    try {
      const converted = legacyPresets.map(presetToQuickCommand);
      const ok = await onImportLegacyCommands(converted);
      if (ok) {
        await api.terminal.savePresets([]);
        setLegacyPresets([]);
        toast.success(t('terminal.playbooks.migrated', { count: converted.length }));
      }
    } catch (failure) {
      toast.error(String(failure));
    } finally {
      setMigrating(false);
    }
  }

  return <div className="terminal-playbooks">
    {miniExec && <section className={`terminal-mini-exec is-${miniExec.status}`} role="status">
      <div className="terminal-mini-exec-head">
        <strong title={miniExec.projectName}>{miniExec.projectName}</strong>
        <span className={`badge badge-${miniExec.status === 'failed' ? 'danger' : miniExec.status === 'success' ? 'success' : 'info'}`}>
          {t(`terminal.playbooks.${miniExec.status}`)}
        </span>
      </div>
      <div className="terminal-mini-exec-meta">
        <span>#{miniExec.id}</span>
        {miniExec.checkMode && <span>{t('terminal.playbooks.checkDiff')}</span>}
        {miniExec.limit && <code title={miniExec.limit}>{miniExec.limit}</code>}
      </div>
      {miniExec.currentTask && <small className="terminal-mini-exec-task" title={miniExec.currentTask}>{miniExec.currentTask}</small>}
      <div className="terminal-mini-exec-stats">
        <span>OK {miniExec.ok}</span>
        <span>Changed {miniExec.changed}</span>
        <span>Failed {miniExec.failed}</span>
      </div>
      {miniExec.lastError && <p className="terminal-workspace-error">{miniExec.lastError}</p>}
      <div className="terminal-tools-actions">
        {(miniExec.status === 'queued' || miniExec.status === 'running') && <button type="button" className="btn btn-secondary btn-sm"
          disabled={stopping} onClick={() => void stopMiniExec()}>{t('terminal.playbooks.stop')}</button>}
        <button type="button" className="btn btn-secondary btn-sm" onClick={onOpenAudit}>{t('terminal.playbooks.openAudit')}</button>
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => onOpenProject(miniExec.projectId)}>{t('terminal.playbooks.openDetail')}</button>
      </div>
    </section>}

    <input className="form-input" type="search" value={query} onChange={event => setQuery(event.target.value)}
      placeholder={t('terminal.playbooks.search')} aria-label={t('terminal.playbooks.search')} />
    <div className="terminal-library-filters" role="group">
      <button type="button" aria-pressed={matchedOnly} onClick={() => setMatchedOnly(true)}>{t('terminal.playbooks.matchedOnly')}</button>
      <button type="button" aria-pressed={!matchedOnly} onClick={() => setMatchedOnly(false)}>{t('terminal.playbooks.showAll')}</button>
    </div>

    {error && <p role="alert" className="terminal-workspace-error">{error}</p>}
    {loading && <p role="status">{t('common.loading')}</p>}

    {!loading && <div className="terminal-library-list">
      {!projects.length && <p>{t('terminal.playbooks.empty')}</p>}
      {projects.length > 0 && !filtered.length && <p>{t('terminal.playbooks.noMatched')}</p>}
      {filtered.map(item => <article className="terminal-library-card" key={item.project.id}>
        <div className="terminal-card-title">
          <strong title={item.project.name}>{item.project.name}</strong>
          {item.matchReason !== 'none' && <span className={`badge ${item.matchReason === 'host' ? 'badge-success' : 'badge-info'}`}>
            {t(item.matchReason === 'host' ? 'terminal.playbooks.matchHost'
              : item.matchReason === 'group' ? 'terminal.playbooks.matchGroup' : 'terminal.playbooks.matchAll')}
          </span>}
        </div>
        <small className="terminal-playbook-meta">
          {t('terminal.playbooks.summary', { plays: item.playCount, tasks: item.taskCount })}
          {item.hostsSummary ? ` · ${item.hostsSummary}` : ''}
        </small>
        <div className="terminal-card-actions">
          <button type="button" className="btn btn-secondary btn-sm" disabled={!activeHost || !!item.parseError}
            onClick={() => openLaunchModal(item.project, true)}>{t('terminal.playbooks.checkDiff')}</button>
          <button type="button" className="btn btn-primary btn-sm" disabled={!activeHost || !!item.parseError}
            onClick={() => openLaunchModal(item.project, false)}>{t('terminal.playbooks.run')}</button>
          <IconButton icon="external" label={t('terminal.playbooks.openDetail')} onClick={() => onOpenProject(item.project.id)} />
        </div>
      </article>)}
    </div>}

    {legacyPresets.length > 0 && <footer className="terminal-playbook-legacy">
      <button type="button" className="btn btn-secondary btn-sm" disabled={migrating} onClick={() => void migrateLegacy()}>
        {t('terminal.playbooks.migrateLegacy', { count: legacyPresets.length })}
      </button>
    </footer>}

    {launchTarget && <TerminalModal title={t('terminal.playbooks.runTitle')} close={() => { if (!launching) setLaunchTarget(undefined); }}>
      <form className="terminal-tools-editor" onSubmit={submitLaunch}>
        <strong>{launchTarget.project.name}</strong>
        <label className="terminal-check">
          <input type="checkbox" checked={launchTarget.checkMode}
            onChange={event => setLaunchTarget({ ...launchTarget, checkMode: event.target.checked })} />
          {t('terminal.playbooks.modeCheck')}
        </label>
        <div className="terminal-playbook-scope">
          <small>{t('terminal.playbooks.scopeLabel')}</small>
          <label className="terminal-check">
            <input type="radio" name="pb-scope" checked={scopeMode === 'current'} onChange={() => setScopeMode('current')} />
            {t('terminal.playbooks.scopeCurrent', { host: activeHost?.ip ?? '' })}
          </label>
          {uniqueBroadcastIps.length >= 2 && <label className="terminal-check">
            <input type="radio" name="pb-scope" checked={scopeMode === 'broadcast'} onChange={() => setScopeMode('broadcast')} />
            {t('terminal.playbooks.scopeBroadcast', { count: uniqueBroadcastIps.length, hosts: uniqueBroadcastIps.join(', ') })}
          </label>}
        </div>
        <label>{t('terminal.playbooks.tagsLabel')}
          <input className="form-input" value={tags} onChange={event => setTags(event.target.value)} placeholder="deploy,verify" />
        </label>
        <label>{t('terminal.playbooks.extraVarsLabel')}
          <textarea className="form-input" rows={3} value={extraVars} onChange={event => setExtraVars(event.target.value)} placeholder='{"env": "staging"}' />
        </label>
        {launchError && <p role="alert" className="terminal-workspace-error">{launchError}</p>}
        <div className="terminal-tools-actions">
          <button type="button" className="btn btn-secondary btn-sm" disabled={launching} onClick={() => setLaunchTarget(undefined)}>{t('common.cancel')}</button>
          <button type="submit" className="btn btn-primary btn-sm" disabled={launching}>
            {t(launchTarget.checkMode ? 'terminal.playbooks.launchCheck' : 'terminal.playbooks.launchRun')}
          </button>
        </div>
      </form>
    </TerminalModal>}
  </div>;
}
