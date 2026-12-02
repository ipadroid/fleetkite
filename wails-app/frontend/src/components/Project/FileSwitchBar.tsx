import React, { useEffect, useMemo, useState } from 'react';
import { useI18n } from '../../i18n';
import { ConfirmDialog } from '../common/ConfirmDialog';
import { normalizeRelativeFileName, type FileNameValidationError } from './taskFilePaths';
import { CompactFileSwitch } from './CompactFileSwitch';

export interface FileSwitchItem {
  id: string;
  label: string;
  path: string;
  isEntry?: boolean;
  dirty?: boolean;
  missing?: boolean;
  referenced?: boolean;
  title?: string;
  canRename?: boolean;
  canDelete?: boolean;
}

export interface FileSwitchBarProps {
  items: FileSwitchItem[];
  activeId: string;
  onSelect: (item: FileSwitchItem) => void;
  onCreateFile?: (normalizedPath: string) => Promise<void> | void;
  onRenameFile?: (item: FileSwitchItem, newPath: string) => Promise<void> | void;
  onDeleteFile?: (item: FileSwitchItem) => Promise<void> | void;
  defaultPrefix?: string;
  defaultExtension: string;
  allowedExtensions?: string[];
  createButtonLabel?: string;
  createModalTitle?: string;
  createPlaceholder?: string;
  fileGroupLabel?: string;
  protectedEntryHint?: string;
  disabled?: boolean;
}

/**
 * 公共轻量多文件切换条组件
 * 内置应用内新建、重命名、删除确认弹窗（禁止使用 window.confirm / window.prompt）
 */
export function FileSwitchBar({
  items,
  activeId,
  onSelect,
  onCreateFile,
  onRenameFile,
  onDeleteFile,
  defaultPrefix,
  defaultExtension,
  allowedExtensions,
  createButtonLabel,
  createModalTitle,
  createPlaceholder,
  fileGroupLabel,
  protectedEntryHint,
  disabled = false,
}: FileSwitchBarProps) {
  const { t } = useI18n();

  const [nameModalMode, setNameModalMode] = useState<'create' | 'rename' | null>(null);
  const [nameInput, setNameInput] = useState('');
  const [renameTarget, setRenameTarget] = useState<FileSwitchItem | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<FileSwitchItem | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState('');

  const activeItem = items.find((item) => item.id === activeId);

  useEffect(() => {
    if (!nameModalMode) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !submitting) {
        setNameModalMode(null);
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [nameModalMode, submitting]);

  const errorText = (code: FileNameValidationError): string => {
    switch (code) {
      case 'empty':
        return t('fileSwitch.errEmpty');
      case 'absolute':
        return t('fileSwitch.errAbsolute');
      case 'traversal':
        return t('fileSwitch.errTraversal');
      case 'trailingSlash':
        return t('fileSwitch.errTrailingSlash');
      case 'invalidExtension':
        return t('fileSwitch.errExtension', { ext: (allowedExtensions || [defaultExtension]).join(', ') });
      default:
        return t('fileSwitch.errInvalidChars');
    }
  };

  const nameDefaultPrefix = nameModalMode === 'create' ? defaultPrefix
    : renameTarget ? renameTarget.path.slice(0, renameTarget.path.lastIndexOf('/') + 1) : undefined;

  const validation = useMemo(() => {
    if (!nameModalMode) return { path: undefined, error: '' };
    const explicitRoot = nameModalMode === 'rename' && /^\.[/\\]/.test(nameInput.trim());
    const normalized = normalizeRelativeFileName(nameInput, {
      defaultPrefix: explicitRoot ? undefined : nameDefaultPrefix,
      defaultExtension,
      allowedExtensions,
    });
    if (normalized.error || !normalized.path) {
      return { path: undefined, error: normalized.error ? errorText(normalized.error) : t('fileSwitch.errInvalidChars') };
    }
    if (nameModalMode === 'rename' && renameTarget && normalized.path === renameTarget.path) {
      return { path: normalized.path, error: t('fileSwitch.errSamePath') };
    }
    const existsConflict = items.some((item) => {
      if (item.missing) return false;
      if (nameModalMode === 'rename' && renameTarget && item.id === renameTarget.id) return false;
      return item.path.toLowerCase() === normalized.path!.toLowerCase();
    });
    if (existsConflict) {
      return { path: normalized.path, error: t('fileSwitch.errDuplicate', { path: normalized.path }) };
    }
    return { path: normalized.path, error: '' };
  }, [nameModalMode, nameInput, nameDefaultPrefix, defaultExtension, allowedExtensions, items, renameTarget]);

  const openCreate = () => {
    setSubmitError('');
    setRenameTarget(null);
    setNameInput('');
    setNameModalMode('create');
  };

  const openRename = (item: FileSwitchItem) => {
    setSubmitError('');
    setRenameTarget(item);
    setNameInput(item.path);
    setNameModalMode('rename');
  };

  const handleNameSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!nameModalMode || submitting || validation.error || !validation.path) return;
    setSubmitting(true);
    setSubmitError('');
    try {
      if (nameModalMode === 'create' && onCreateFile) {
        await onCreateFile(validation.path);
      } else if (nameModalMode === 'rename' && renameTarget && onRenameFile) {
        await onRenameFile(renameTarget, validation.path);
      }
      setNameModalMode(null);
    } catch (err: any) {
      setSubmitError(err?.message || String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget || !onDeleteFile || submitting) return;
    setSubmitting(true);
    setSubmitError('');
    try {
      await onDeleteFile(deleteTarget);
      setDeleteTarget(null);
    } catch (err: any) {
      setSubmitError(err?.message || String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const canRenameActive = Boolean(activeItem && onRenameFile && !activeItem.isEntry && !activeItem.missing && activeItem.canRename !== false);
  const canDeleteActive = Boolean(activeItem && onDeleteFile && !activeItem.isEntry && !activeItem.missing && activeItem.canDelete !== false);
  const openDelete = (item: FileSwitchItem) => {
    setSubmitError('');
    setDeleteTarget(item);
  };

  return (
    <>
      <CompactFileSwitch items={items} activeItem={activeItem} disabled={disabled}
        onSelect={onSelect} onCreate={onCreateFile ? openCreate : undefined}
        createLabel={createButtonLabel} fileGroupLabel={fileGroupLabel} protectedEntryHint={protectedEntryHint}
        onRename={canRenameActive ? openRename : undefined} onDelete={canDeleteActive ? openDelete : undefined} />

      {/* 新建 / 重命名弹窗 */}
      {nameModalMode && (
        <div
          className="modal-overlay"
          style={{ zIndex: 1100 }}
          onClick={() => {
            if (!submitting) setNameModalMode(null);
          }}
        >
          <section
            className="modal"
            role="dialog"
            aria-modal="true"
            aria-labelledby="file-switch-modal-title"
            style={{ maxWidth: '460px' }}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="modal-header">
              <h2 className="modal-title" id="file-switch-modal-title">
                {nameModalMode === 'create'
                  ? (createModalTitle || t('fileSwitch.createTitle'))
                  : t('fileSwitch.renameTitle')}
              </h2>
              <button
                type="button"
                className="modal-close"
                aria-label={t('common.cancel')}
                disabled={submitting}
                onClick={() => setNameModalMode(null)}
              >
                ✕
              </button>
            </div>
            <form onSubmit={handleNameSubmit}>
              <div className="modal-body" style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
                <label className="form-label" htmlFor="file-switch-path-input" style={{ marginBottom: 0 }}>
                  {t('fileSwitch.pathLabel')}
                </label>
                <input
                  id="file-switch-path-input"
                  type="text"
                  className="form-input"
                  autoFocus
                  value={nameInput}
                  disabled={submitting}
                  placeholder={createPlaceholder || (defaultPrefix ? `${defaultPrefix}install${defaultExtension}` : `install${defaultExtension}`)}
                  onChange={(e) => {
                    setNameInput(e.target.value);
                    setSubmitError('');
                  }}
                />
                <div style={{ fontSize: '12px', color: '#64748b' }}>
                  {nameDefaultPrefix
                    ? t('fileSwitch.prefixAndExtHint', { prefix: nameDefaultPrefix, ext: defaultExtension })
                    : t('fileSwitch.extHint', { ext: defaultExtension })}
                </div>
                {nameInput.trim() && !validation.error && validation.path && (
                  <div style={{ fontSize: '12px', color: '#059669', background: '#ecfdf5', padding: '6px 10px', borderRadius: '6px', border: '1px solid #a7f3d0' }}>
                    {t('fileSwitch.normalizedPreview', { path: validation.path })}
                  </div>
                )}
                {nameInput.trim() && validation.error && (
                  <div role="alert" style={{ fontSize: '12px', color: '#b91c1c', background: '#fef2f2', padding: '6px 10px', borderRadius: '6px', border: '1px solid #fecaca' }}>
                    {validation.error}
                  </div>
                )}
                {submitError && (
                  <div role="alert" style={{ fontSize: '12px', color: '#b91c1c', overflowWrap: 'anywhere' }}>
                    {submitError}
                  </div>
                )}
              </div>
              <div className="modal-footer form-actions" style={{ marginTop: '16px' }}>
                <button
                  type="button"
                  className="btn btn-secondary"
                  disabled={submitting}
                  onClick={() => setNameModalMode(null)}
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="submit"
                  className="btn btn-primary"
                  disabled={submitting || !nameInput.trim() || Boolean(validation.error) || !validation.path}
                >
                  {submitting ? t('common.loading') : t('common.confirm')}
                </button>
              </div>
            </form>
          </section>
        </div>
      )}

      {/* 删除确认弹窗 */}
      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={t('fileSwitch.deleteTitle')}
        message={deleteTarget ? t('fileSwitch.confirmDelete', { path: deleteTarget.path }) : ''}
        confirmLabel={t('fileSwitch.deleteBtn')}
        danger
        busy={submitting}
        error={submitError}
        onCancel={() => {
          setSubmitError('');
          setDeleteTarget(null);
        }}
        onConfirm={handleConfirmDelete}
      />
    </>
  );
}
