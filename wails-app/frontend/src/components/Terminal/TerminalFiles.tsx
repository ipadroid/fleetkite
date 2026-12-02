import { useEffect, useRef, useState } from 'react';
import { OnFileDrop, OnFileDropOff } from '../../../wailsjs/runtime/runtime';
import { useI18n } from '../../i18n';
import { api, type TerminalDirectory, type TerminalTransfer } from '../../services/api';
import { formatTransferSize, formatTransferSpeed, isTransferActive, transferPercent } from '../../services/terminal-playbooks';
import { Icon, IconButton } from '../common/ActionIcon';
import { useToast } from '../common/Toast';
import { TerminalFileEditor } from './TerminalFileEditor';
import { TerminalBrowseQueue } from '../../services/terminal-browse-queue';
import './TerminalFiles.css';

export function TerminalFiles({
  token,
  hidden,
  transfers,
  terminalCwd,
  cwdRevision,
  followCwd,
  onToggleFollowCwd,
  onTransferStarted,
  onCancelTransfer,
  onDismissTransfer,
  onClearFinishedTransfers,
  onClose,
}: {
  token: string;
  hidden: boolean;
  transfers: TerminalTransfer[];
  terminalCwd?: string;
  cwdRevision?: number;
  followCwd: boolean;
  onToggleFollowCwd: () => void;
  onTransferStarted: (items: TerminalTransfer[]) => void;
  onCancelTransfer: (id: string) => void;
  onDismissTransfer: (id: string) => void;
  onClearFinishedTransfers: (token: string) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const [directory, setDirectory] = useState<TerminalDirectory>();
  const [address, setAddress] = useState('');
  const [editingPath, setEditingPath] = useState(false);
  const [showHidden, setShowHidden] = useState(false);
  const [transfersCollapsed, setTransfersCollapsed] = useState(false);
  const [edit, setEdit] = useState<{ operation: 'mkdir' | 'rename' | 'delete'; name: string; value: string }>();
  const [editingFile, setEditingFile] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const browseQueue = useRef(new TerminalBrowseQueue());
  const mounted = useRef(true);
  const following = useRef(false);
  following.current = followCwd && !hidden;
  const pane = useRef<HTMLElement>(null);
  const crumbs = useRef<HTMLDivElement>(null);
  const completedUploadsRef = useRef<Set<string>>(new Set());

  async function runBrowse(action: () => Promise<void>, silent = false) {
    await browseQueue.current.run(async () => {
      if (!mounted.current) return;
      setBusy(true);
      if (!silent) { setError(''); setNotice(''); }
      try { await action(); }
      catch (failure) { if (!silent && mounted.current) setError(String(failure)); }
      finally { if (mounted.current) setBusy(false); }
    });
  }

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; browseQueue.current.cancelPending(); };
  }, []);

  async function read(target: string, automatic = false) {
    const next = await api.terminal.listFiles(token, target);
    if (!mounted.current || !browseQueue.current.isLatest || (automatic && !following.current)) return;
    setDirectory(next);
    setAddress(next.path);
    setEditingPath(false);
    setEdit(undefined);
  }

  useEffect(() => { void runBrowse(() => read('')); }, [token]);
  useEffect(() => {
    if (crumbs.current) crumbs.current.scrollLeft = crumbs.current.scrollWidth;
  }, [directory?.path, editingPath]);

  const current = directory?.path;
  const parent = current?.replace(/\/[^/]+\/?$/, '') || '/';
  const child = (name: string) => `${current?.replace(/\/$/, '')}/${name}`;
  const navigate = (target: string) => void runBrowse(() => read(target));
  const segments = current?.split('/').filter(Boolean) ?? [];
  const entries = directory?.entries.filter(entry => showHidden || !entry.name.startsWith('.')) ?? [];

  const activeTransfers = transfers.filter(item => isTransferActive(item.phase));
  const finishedTransfers = transfers.filter(item => !isTransferActive(item.phase));

  // Each prompt report can restore follow after manual browsing, even at the
  // same CWD. Browse completion itself must not pull manual browsing back.
  useEffect(() => {
    if (!followCwd || hidden) return;
    if (!terminalCwd || (terminalCwd === current && !browseQueue.current.busy)) return;
    void runBrowse(async () => { if (following.current) await read(terminalCwd, true); }, true);
  }, [followCwd, hidden, terminalCwd, cwdRevision]);

  // 当本会话有上传任务完成且目标位于当前目录时，自动静默刷新目录列表。
  useEffect(() => {
    if (!current) return;
    let shouldRefresh = false;
    for (const item of transfers) {
      if (item.direction === 'upload' && item.phase === 'completed' && !completedUploadsRef.current.has(item.id)) {
        completedUploadsRef.current.add(item.id);
        const dir = item.remote_path.replace(/\/[^/]+$/, '') || '/';
        if (dir === current) shouldRefresh = true;
      }
    }
    if (shouldRefresh && !browseQueue.current.busy) {
      void runBrowse(() => read(current), true);
    }
  }, [transfers, current]);

  async function startDownload(name: string) {
    if (!current) return;
    setError('');
    try {
      const task = await api.terminal.startDownloadFile(token, child(name));
      if (!task) return;
      setTransfersCollapsed(false);
      onTransferStarted([task]);
      toast.info(t('terminal.files.downloadStarted', { name: task.name }));
    } catch (failure) {
      const msg = String(failure);
      setError(msg);
      toast.error(msg);
    }
  }

  async function startUpload(isDirectory: boolean) {
    if (!current) return;
    setError('');
    try {
      const task = isDirectory
        ? await api.terminal.startUploadDirectory(token, current)
        : await api.terminal.startUploadFile(token, current);
      if (!task) return;
      setTransfersCollapsed(false);
      onTransferStarted([task]);
      toast.info(t('terminal.files.uploadStarted', { name: task.name }));
    } catch (failure) {
      const msg = String(failure);
      setError(msg);
      toast.error(msg);
    }
  }

  useEffect(() => {
    if (hidden || !current || !('runtime' in window)) return;
    OnFileDrop((x, y, files) => {
      const bounds = pane.current?.getBoundingClientRect();
      if (!bounds || !files.length || x < bounds.left || x > bounds.right || y < bounds.top || y > bounds.bottom) return;
      setError('');
      void api.terminal.startUploadDroppedFiles(token, current, files).then(tasks => {
        if (tasks.length) {
          setTransfersCollapsed(false);
          onTransferStarted(tasks);
          toast.info(tasks.length === 1
            ? t('terminal.files.uploadStarted', { name: tasks[0].name })
            : t('terminal.files.uploadBatchStarted', { count: tasks.length }));
        }
      }).catch(failure => {
        const msg = String(failure);
        setError(msg);
        toast.error(msg);
      });
    }, true);
    return OnFileDropOff;
  }, [hidden, current, token, t]);

  return <aside ref={pane} className="terminal-tools terminal-files" hidden={hidden} aria-label={t('terminal.files.title')}>
    <div className="terminal-tools-head">
      <h2>{t('terminal.files.title')}</h2>
      <IconButton icon="close" label={t('terminal.toolsClose')} onClick={onClose} />
    </div>
    <form className="terminal-file-path" onSubmit={event => { event.preventDefault(); navigate(address || '.'); }}>
      {editingPath ? <input autoFocus className="form-input" value={address} aria-label={t('terminal.files.path')}
        onChange={event => setAddress(event.target.value)} readOnly={busy} spellCheck={false}
        onKeyDown={event => { if (event.key === 'Escape') { setAddress(current ?? ''); setEditingPath(false); } }} />
        : <div className="terminal-breadcrumb-field">
          <div className="terminal-breadcrumb" ref={crumbs}>
            <button type="button" disabled={busy} onClick={() => navigate('/')}>/</button>
            {segments.map((segment, index) => <button type="button" disabled={busy} key={index} title={segment} aria-label={segment}
              onClick={() => navigate('/' + segments.slice(0, index + 1).join('/'))}>{segment}</button>)}
          </div>
          <IconButton icon="edit" label={t('terminal.files.path')} disabled={busy} onClick={() => setEditingPath(true)} />
        </div>}
    </form>
    <div className="terminal-file-toolbar">
      <IconButton icon="up" label={t('terminal.files.up')} disabled={busy || !current || current === '/'} onClick={() => navigate(parent)} />
      <IconButton icon="refresh" label={t('terminal.files.refresh')} disabled={busy} onClick={() => navigate(current ?? '')} />
      <IconButton icon="upload" label={t('terminal.files.upload')} disabled={!current} onClick={() => void startUpload(false)} />
      <IconButton icon="folder" label={t('terminal.files.uploadDirectory')} disabled={!current} onClick={() => void startUpload(true)} />
      <IconButton icon="folderPlus" label={t('terminal.files.mkdir')} disabled={busy || !current}
        onClick={() => setEdit({ operation: 'mkdir', value: '', name: '' })} />
      <IconButton icon="eye" label={t(showHidden ? 'terminal.files.hideDotfiles' : 'terminal.files.showDotfiles')}
        aria-pressed={showHidden} onClick={() => setShowHidden(!showHidden)} />
      <IconButton icon="compass" label={t('terminal.files.followCwd')}
        aria-pressed={followCwd} onClick={onToggleFollowCwd} />
    </div>
    {terminalCwd && terminalCwd !== current && (
      <div className="terminal-cwd-sync">
        <span title={terminalCwd}>{t('terminal.files.cwdDetected', { path: terminalCwd })}</span>
        <button type="button" className="terminal-transfers-clear" disabled={busy}
          onClick={() => navigate(terminalCwd)}>{t('terminal.files.syncCwd')}</button>
      </div>
    )}
    {transfers.length > 0 && <section className="terminal-transfers" aria-label={t('terminal.files.transfers')}>
      <div className="terminal-transfers-head">
        <button type="button" className="terminal-transfers-toggle" aria-expanded={!transfersCollapsed}
          onClick={() => setTransfersCollapsed(!transfersCollapsed)}>
          <strong>{t('terminal.files.transfers')}</strong>
          <span className={`badge ${activeTransfers.length ? 'badge-info' : 'badge-secondary'}`}>
            {activeTransfers.length ? t('terminal.files.transfersActive', { count: activeTransfers.length }) : transfers.length}
          </span>
        </button>
        {finishedTransfers.length > 0 && <button type="button" className="terminal-transfers-clear"
          onClick={() => onClearFinishedTransfers(token)}>{t('terminal.files.clearFinished')}</button>}
      </div>
      {!transfersCollapsed && <ul className="terminal-transfer-list">
        {transfers.map(item => {
          const active = isTransferActive(item.phase);
          const percent = transferPercent(item);
          const speed = active ? formatTransferSpeed(item.speed_bps) : '';
          return <li key={item.id} className={`terminal-transfer-item is-${item.phase}`}>
            <div className="terminal-transfer-top">
              <Icon name={item.direction === 'download' ? 'download' : 'upload'} />
              <span className="terminal-transfer-name" title={`${item.remote_path} → ${item.local_path}`}>{item.name}</span>
              <span className="terminal-transfer-percent">
                {percent !== null ? `${percent}%` : t(`terminal.files.phase.${item.phase}`)}
              </span>
              {active ? <IconButton icon="close" label={t('terminal.files.cancelTransfer')} onClick={() => onCancelTransfer(item.id)} />
                : <IconButton icon="close" label={t('terminal.files.dismissTransfer')} onClick={() => onDismissTransfer(item.id)} />}
            </div>
            <div className={`terminal-transfer-bar ${active && percent === null ? 'is-indeterminate' : ''}`}
              role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent ?? undefined}>
              <div className="terminal-transfer-bar-fill" style={{ width: `${percent ?? 35}%` }} />
            </div>
            <div className="terminal-transfer-meta">
              <span>{t(`terminal.files.phase.${item.phase}`)}</span>
              {item.total_bytes > 0 && <span>{formatTransferSize(item.transferred_bytes)} / {formatTransferSize(item.total_bytes)}</span>}
              {item.files_total > 1 && <span>{t('terminal.files.filesProgress', { done: item.files_done, total: item.files_total })}</span>}
              {speed && <span>{speed}</span>}
            </div>
            {item.error && <p className="terminal-transfer-error" role="alert">{item.error}</p>}
          </li>;
        })}
      </ul>}
    </section>}
    {edit && <form className="terminal-file-editor" onSubmit={event => {
      event.preventDefault();
      if (!current) return;
      const { operation, name, value } = edit;
      void runBrowse(async () => {
        await api.terminal.changeFile(token, current, operation === 'mkdir' ? value : name, value, operation);
        setEdit(undefined);
        await read(current);
      });
    }}>
      <label>{t(`terminal.files.${edit.operation}`)}
        {edit.operation === 'delete' ? <span title={edit.name}>{edit.name}</span> : <input autoFocus required
          className="form-input" value={edit.value} onChange={event => setEdit({ ...edit, value: event.target.value })} />}
      </label>
      <div className="terminal-tools-actions">
        <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => setEdit(undefined)}>{t('common.cancel')}</button>
        <button type="submit" className={`btn btn-sm ${edit.operation === 'delete' ? 'btn-danger' : 'btn-primary'}`}
          disabled={busy}>{t(edit.operation === 'delete' ? 'inventory.delete' : 'common.save')}</button>
      </div>
    </form>}
    {busy && <p role="status">{t('terminal.files.working')}</p>}
    {notice && <p role="status">{notice}</p>}
    {error && <p role="alert" className="terminal-workspace-error">{error}</p>}
    {directory && (entries.length ? <ul className="terminal-file-list" aria-label={directory.path}>
      {entries.map(entry => <li key={entry.name} tabIndex={entry.kind === 'directory' ? undefined : 0}>
        <Icon name={entry.kind === 'directory' ? 'folder' : 'file'} />
        {entry.kind === 'directory' ? <button type="button" className="terminal-file-directory" title={entry.name}
          disabled={busy} onClick={() => navigate(child(entry.name))}>{entry.name}</button>
          : <span className={`terminal-file-name ${entry.kind === 'file' ? 'is-editable' : ''}`} title={entry.kind === 'file' ? `${entry.name} (${t('terminal.files.doubleClickEdit')})` : entry.name}
              onDoubleClick={() => { if (entry.kind === 'file' && current) setEditingFile(child(entry.name)); }}>{entry.name}</span>}
        <small>{entry.kind === 'file' ? formatTransferSize(entry.size) : entry.kind === 'link' ? t('terminal.files.link') : ''}</small>
        <div className="terminal-file-row-actions">
          {entry.kind === 'file' && <IconButton icon="fileEdit" label={t('terminal.files.editText')} disabled={busy}
            onClick={() => current && setEditingFile(child(entry.name))} />}
          {(entry.kind === 'file' || entry.kind === 'directory') && <IconButton icon="download" label={t('terminal.files.downloadName', { name: entry.name })}
            onClick={() => void startDownload(entry.name)} />}
          <IconButton icon="edit" label={t('terminal.files.rename')} disabled={busy}
            onClick={() => setEdit({ operation: 'rename', name: entry.name, value: entry.name })} />
          <IconButton icon="trash" label={t('terminal.files.delete')} disabled={busy}
            onClick={() => setEdit({ operation: 'delete', name: entry.name, value: '' })} />
        </div>
      </li>)}
    </ul> : <p>{t('terminal.files.empty')}</p>)}
    {editingFile && <TerminalFileEditor
      token={token}
      remotePath={editingFile}
      onSaved={() => { if (current) void runBrowse(() => read(current), true); }}
      onClose={() => setEditingFile(undefined)}
    />}
  </aside>;
}
