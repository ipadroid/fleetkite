import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { OnFileDrop, OnFileDropOff } from '../../../wailsjs/runtime/runtime';
import { useI18n } from '../../i18n';
import {
  api,
  type InventoryImportFormat,
  type InventoryImportPreview,
  type InventoryImportResult,
} from '../../services/api';
import { Icon } from '../common/ActionIcon';
import './InventoryImportDialog.css';

function formatLabelKey(format: InventoryImportFormat): string {
  switch (format) {
    case 'ansible_yaml':
      return 'inventoryImport.formatYaml';
    case 'ansible_ini':
      return 'inventoryImport.formatIni';
    case 'ssh_config':
      return 'inventoryImport.formatSsh';
    default:
      return 'inventoryImport.formatAuto';
  }
}

function hostStatusBadge(status: 'new' | 'duplicate' | 'blocked'): string {
  switch (status) {
    case 'new':
      return 'badge-success';
    case 'duplicate':
      return 'badge-secondary';
    case 'blocked':
      return 'badge-danger';
  }
}

export type DropBox = { left: number; right: number; top: number; bottom: number };

export type DropEvaluation =
  | { kind: 'ignore' }
  | { kind: 'multiple' }
  | { kind: 'single'; file: string };

/** 根据放置区矩形坐标与拖入文件列表判定 Wails OnFileDrop 动作。 */
export function classifyInventoryDrop(
  bounds: DropBox | undefined,
  x: number,
  y: number,
  files: string[] | undefined,
): DropEvaluation {
  if (!bounds || x < bounds.left || x > bounds.right || y < bounds.top || y > bounds.bottom) {
    return { kind: 'ignore' };
  }
  if (!files || files.length === 0) return { kind: 'ignore' };
  if (files.length > 1) return { kind: 'multiple' };
  return { kind: 'single', file: files[0] };
}

export function InventoryImportDialog({
  initialPreview,
  onClose,
  onImported,
}: {
  initialPreview?: InventoryImportPreview;
  onClose: () => void;
  onImported: (result: InventoryImportResult) => void;
}) {
  const { t } = useI18n();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const dropZoneRef = useRef<HTMLDivElement>(null);
  const mountedRef = useRef(true);
  const busyRef = useRef(false);

  const [preview, setPreview] = useState<InventoryImportPreview | undefined>(initialPreview);
  const [selectedKeys, setSelectedKeys] = useState<string[]>(() =>
    initialPreview ? initialPreview.hosts.filter(h => h.status === 'new').map(h => h.entry_key) : [],
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (!dialogRef.current?.open) dialogRef.current?.showModal();
  }, []);

  useEffect(() => {
    if (!preview) {
      setSelectedKeys([]);
      return;
    }
    setSelectedKeys(preview.hosts.filter(h => h.status === 'new').map(h => h.entry_key));
    setError('');
  }, [preview]);

  const setBusyState = useCallback((next: boolean) => {
    busyRef.current = next;
    if (mountedRef.current) setBusy(next);
  }, []);

  const enterPreview = useCallback((next: InventoryImportPreview) => {
    if (!mountedRef.current) return;
    setError('');
    setPreview(next);
  }, []);

  const loadPreviewByPath = useCallback(async (filename: string, nextFormat: InventoryImportFormat) => {
    if (busyRef.current) return;
    setBusyState(true);
    setError('');
    try {
      const next = await api.inventory.previewImportFile(filename, nextFormat);
      enterPreview(next);
    } catch (err) {
      if (mountedRef.current) {
        setError(t('inventoryImport.previewFailed', { error: err instanceof Error ? err.message : String(err) }));
      }
    } finally {
      setBusyState(false);
    }
  }, [enterPreview, setBusyState, t]);

  const handlePickFile = useCallback(async () => {
    if (busyRef.current) return;
    setBusyState(true);
    setError('');
    try {
      const next = await api.inventory.pickAndPreviewImport('auto');
      if (next) enterPreview(next);
    } catch (err) {
      if (mountedRef.current) {
        setError(t('inventoryImport.previewFailed', { error: err instanceof Error ? err.message : String(err) }));
      }
    } finally {
      setBusyState(false);
    }
  }, [enterPreview, setBusyState, t]);

  // 仅在说明弹框的放置区处于激活态时绑定 Wails 全局文件拖放，并在离开或卸载时解绑。
  useEffect(() => {
    if (preview) return;
    const wailsRuntime = typeof window !== 'undefined'
      ? (window as { runtime?: { OnFileDrop?: unknown; OnFileDropOff?: unknown } }).runtime
      : undefined;
    if (!wailsRuntime || typeof wailsRuntime.OnFileDrop !== 'function') return;

    OnFileDrop((x, y, files) => {
      if (busyRef.current) return;
      const decision = classifyInventoryDrop(dropZoneRef.current?.getBoundingClientRect(), x, y, files);
      if (decision.kind === 'ignore') return;
      if (decision.kind === 'multiple') {
        if (mountedRef.current) setError(t('inventoryImport.dropMultipleFiles'));
        return;
      }
      void loadPreviewByPath(decision.file, 'auto');
    }, true);

    return () => {
      if (typeof wailsRuntime.OnFileDropOff === 'function') {
        OnFileDropOff();
      }
    };
  }, [preview, loadPreviewByPath, t]);

  const importableHosts = useMemo(
    () => (preview ? preview.hosts.filter(host => host.status === 'new') : []),
    [preview],
  );
  const selectedSet = useMemo(() => new Set(selectedKeys), [selectedKeys]);
  const allImportableSelected =
    importableHosts.length > 0 && importableHosts.every(host => selectedSet.has(host.entry_key));

  async function handleReloadFormat(nextFormat: InventoryImportFormat) {
    if (!preview || busyRef.current) return;
    await loadPreviewByPath(preview.source_path, nextFormat);
  }

  async function handleConfirm() {
    if (!preview || busyRef.current || selectedKeys.length === 0) return;
    setBusyState(true);
    setError('');
    try {
      const result = await api.inventory.confirmImport({
        source_path: preview.source_path,
        source_hash: preview.source_hash,
        format: preview.format,
        selected_keys: selectedKeys,
        has_selection: true,
      });
      if (mountedRef.current) onImported(result);
    } catch (err) {
      if (mountedRef.current) setError(String(err));
    } finally {
      setBusyState(false);
    }
  }

  return (
    <dialog
      ref={dialogRef}
      className="modal inventory-dialog inventory-import-dialog"
      aria-labelledby="inventory-import-title"
      onClose={onClose}
      onCancel={event => {
        if (busy) event.preventDefault();
      }}
    >
      <header className="modal-header">
        <h2 className="modal-title" id="inventory-import-title">
          {t(preview ? 'inventoryImport.title' : 'inventoryImport.guideTitle')}
        </h2>
        <button
          type="button"
          className="modal-close"
          aria-label={t('common.cancel')}
          disabled={busy}
          onClick={onClose}
        >
          ×
        </button>
      </header>

      {!preview ? (
        <>
          <p className="inventory-import-guide-intro">{t('inventoryImport.guideSubtitle')}</p>
          <div className="inventory-import-guide-grid">
            <section className="inventory-import-guide-card">
              <strong>{t('inventoryImport.guidePurposeTitle')}</strong>
              <p>{t('inventoryImport.guidePurpose')}</p>
            </section>
            <section className="inventory-import-guide-card">
              <strong>{t('inventoryImport.guideFormatsTitle')}</strong>
              <p>{t('inventoryImport.guideFormats')}</p>
            </section>
            <section className="inventory-import-guide-card">
              <strong>{t('inventoryImport.guidePreviewTitle')}</strong>
              <p>{t('inventoryImport.guidePreview')}</p>
            </section>
            <section className="inventory-import-guide-card">
              <strong>{t('inventoryImport.guideDuplicatesTitle')}</strong>
              <p>{t('inventoryImport.guideDuplicates')}</p>
            </section>
          </div>

          <div
            ref={dropZoneRef}
            className="inventory-import-dropzone"
            data-testid="inventory-import-dropzone"
            role="group"
            aria-label={t('inventoryImport.dropTitle')}
          >
            <span className="inventory-import-dropzone-icon" aria-hidden="true">
              <Icon name="upload" />
            </span>
            <strong>{t('inventoryImport.dropTitle')}</strong>
            <p>{t('inventoryImport.dropHint')}</p>
            <button
              type="button"
              className="btn btn-primary"
              disabled={busy}
              onClick={() => void handlePickFile()}
            >
              {busy ? t('common.loading') : t('inventoryImport.pickFile')}
            </button>
          </div>

          {error && (
            <p className="inventory-import-alert" role="alert">
              {error}
            </p>
          )}

          <div className="form-actions">
            <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
              {t('common.cancel')}
            </button>
          </div>
        </>
      ) : (
        <>
          <div className="inventory-import-meta">
            <div className="inventory-import-file">
              <strong>{preview.source_name}</strong>
              <code title={preview.source_path}>{preview.source_path}</code>
            </div>
            <div className="inventory-import-controls">
              <span className="badge badge-info">{t(formatLabelKey(preview.format))}</span>
              <select
                className="form-input"
                aria-label={t('inventoryImport.formatLabel')}
                value={preview.format}
                disabled={busy}
                onChange={event => void handleReloadFormat(event.target.value as InventoryImportFormat)}
              >
                <option value="auto">{t('inventoryImport.formatAuto')}</option>
                <option value="ansible_yaml">{t('inventoryImport.formatYaml')}</option>
                <option value="ansible_ini">{t('inventoryImport.formatIni')}</option>
                <option value="ssh_config">{t('inventoryImport.formatSsh')}</option>
              </select>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={busy}
                onClick={() => void handlePickFile()}
              >
                {t('inventoryImport.pickAnother')}
              </button>
            </div>
          </div>

          <div className="inventory-import-summary">
            <div className="inventory-import-stat">
              <span>{t('inventoryImport.statImportable')}</span>
              <strong>{preview.summary.importable}</strong>
            </div>
            <div className="inventory-import-stat">
              <span>{t('inventoryImport.statDuplicates')}</span>
              <strong>{preview.summary.duplicates}</strong>
            </div>
            <div className="inventory-import-stat">
              <span>{t('inventoryImport.statBlocked')}</span>
              <strong>{preview.summary.blocked}</strong>
            </div>
            <div className="inventory-import-stat">
              <span>{t('inventoryImport.statGroups')}</span>
              <strong>
                {preview.summary.groups_total}
                {preview.summary.groups_total > 0 && (
                  <small style={{ fontSize: '11px', fontWeight: 500, marginLeft: '6px', color: '#64748b' }}>
                    +{preview.summary.groups_new} / ={preview.summary.groups_existing}
                  </small>
                )}
              </strong>
            </div>
          </div>

          {preview.issues.length > 0 && (
            <section className="inventory-import-section" aria-label={t('inventoryImport.issuesTitle')}>
              <h3>{t('inventoryImport.issuesTitle')} ({preview.issues.length})</h3>
              <ul className="inventory-import-issues">
                {preview.issues.map((issue, idx) => (
                  <li key={`${issue.code}-${issue.target}-${idx}`}>
                    <span className={`badge ${issue.severity === 'error' ? 'badge-danger' : 'badge-warning'}`}>
                      {t(issue.severity === 'error' ? 'inventoryImport.severityError' : 'inventoryImport.severityWarning')}
                    </span>
                    <strong>{issue.target}{issue.line ? `:${issue.line}` : ''}</strong>
                    <span>{issue.message}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {preview.groups.length > 0 && (
            <section className="inventory-import-section" aria-label={t('inventoryImport.groupsTitle')}>
              <h3>{t('inventoryImport.groupsTitle')} ({preview.groups.length})</h3>
              <div className="inventory-import-groups">
                {preview.groups.map(group => (
                  <div className="inventory-import-group-card" key={group.name}>
                    <div className="inventory-import-group-head">
                      <strong>{group.name}</strong>
                      <span className={`badge ${group.already_exists ? 'badge-secondary' : 'badge-info'}`}>
                        {t(group.already_exists ? 'inventoryImport.groupExisting' : 'inventoryImport.groupNew')}
                      </span>
                    </div>
                    <div className="inventory-import-group-meta">
                      {t('inventoryImport.groupHostsSummary', { count: group.host_count })}
                      {group.children.length > 0 && ` · children: ${group.children.join(', ')}`}
                      {group.parents.length > 0 && ` · ↑ ${group.parents.join(', ')}`}
                    </div>
                  </div>
                ))}
              </div>
            </section>
          )}

          <section className="inventory-import-section" aria-label={t('inventoryImport.hostsTitle')}>
            <h3>{t('inventoryImport.hostsTitle')} ({preview.hosts.length})</h3>
            {preview.hosts.length === 0 ? (
              <p className="inventory-import-reason">{t('inventoryImport.emptyHosts')}</p>
            ) : (
              <div className="inventory-import-table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th style={{ width: '34px' }}>
                        <input
                          type="checkbox"
                          aria-label={t('inventoryImport.selectAll')}
                          disabled={busy || importableHosts.length === 0}
                          checked={allImportableSelected}
                          onChange={event =>
                            setSelectedKeys(event.target.checked ? importableHosts.map(h => h.entry_key) : [])
                          }
                        />
                      </th>
                      <th>{t('inventory.hostName')}</th>
                      <th>{t('inventory.addressPort')}</th>
                      <th>{t('inventory.user')}</th>
                      <th>{t('inventory.sshKeyPath')}</th>
                      <th>{t('inventory.groups')}</th>
                      <th>{t('inventory.status')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {preview.hosts.map(host => {
                      const selectable = host.status === 'new';
                      return (
                        <tr
                          key={host.entry_key}
                          className={host.status === 'blocked' ? 'inventory-import-row-blocked' : undefined}
                        >
                          <td>
                            <input
                              type="checkbox"
                              disabled={busy || !selectable}
                              checked={selectable && selectedSet.has(host.entry_key)}
                              aria-label={host.alias}
                              onChange={event =>
                                setSelectedKeys(prev =>
                                  event.target.checked
                                    ? [...prev, host.entry_key]
                                    : prev.filter(k => k !== host.entry_key),
                                )
                              }
                            />
                          </td>
                          <td><strong>{host.alias || '—'}</strong></td>
                          <td>
                            <code>{host.ip ? `${host.ip}:${host.effective_port}` : '—'}</code>
                          </td>
                          <td>{host.user || '—'}</td>
                          <td><code>{host.key_path || '—'}</code></td>
                          <td>{host.groups.length > 0 ? host.groups.join(', ') : '—'}</td>
                          <td>
                            <span className={`badge ${hostStatusBadge(host.status)}`}>
                              {t(`inventoryImport.status.${host.status}`)}
                            </span>
                            {host.reason && <span className="inventory-import-reason">{host.reason}</span>}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </section>

          {error && (
            <p className="inventory-import-alert" role="alert">
              {error}
            </p>
          )}

          <div className="form-actions inventory-import-actions-split">
            <button
              type="button"
              className="btn btn-secondary"
              disabled={busy}
              onClick={() => {
                setError('');
                setPreview(undefined);
              }}
            >
              {t('inventoryImport.backToGuide')}
            </button>
            <div className="inventory-import-actions-right">
              <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className="btn btn-primary"
                disabled={busy || selectedKeys.length === 0}
                onClick={() => void handleConfirm()}
              >
                {busy ? t('common.loading') : t('inventoryImport.confirm', { count: selectedKeys.length })}
              </button>
            </div>
          </div>
        </>
      )}
    </dialog>
  );
}
