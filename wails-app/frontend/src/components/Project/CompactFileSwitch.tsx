import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { useI18n } from '../../i18n';
import { Icon } from '../common/ActionIcon';
import type { FileSwitchItem } from './FileSwitchBar';

export function CompactFileSwitch({ items, activeItem, disabled, onSelect, onCreate, createLabel,
  fileGroupLabel, protectedEntryHint, onRename, onDelete }: {
  items: FileSwitchItem[];
  activeItem?: FileSwitchItem;
  disabled: boolean;
  onSelect: (item: FileSwitchItem) => void;
  onCreate?: () => void;
  createLabel?: string;
  fileGroupLabel?: string;
  protectedEntryHint?: string;
  onRename?: (item: FileSwitchItem) => void;
  onDelete?: (item: FileSwitchItem) => void;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState<'files' | 'actions'>();
  const [search, setSearch] = useState('');
  const wrapper = useRef<HTMLDivElement>(null);
  const fileButton = useRef<HTMLButtonElement>(null);
  const actionButton = useRef<HTMLButtonElement>(null);
  const filePanel = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const panelId = useId();
  const actionsId = useId();
  const query = search.trim().toLowerCase();
  const matching = items.filter(item => !query
    || [item.path, item.label, item.title].some(value => value?.toLowerCase().includes(query)));

  useEffect(() => {
    if (!expanded) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!wrapper.current?.contains(event.target as Node)) setExpanded(undefined);
    };
    document.addEventListener('pointerdown', onPointerDown);
    return () => document.removeEventListener('pointerdown', onPointerDown);
  }, [expanded]);

  const closeAndFocus = () => {
    setExpanded(undefined);
    (expanded === 'actions' ? actionButton : fileButton).current?.focus();
  };

  const onFilesKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp' && event.key !== 'Enter') return;
    const options = Array.from(filePanel.current?.querySelectorAll<HTMLButtonElement>('button') ?? []);
    if (!options.length) return;
    if (event.key === 'Enter') {
      if (event.target === searchInput.current) {
        event.preventDefault();
        options[0].click();
      }
      return;
    }
    event.preventDefault();
    const index = options.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === 'ArrowDown') options[Math.min(index + 1, options.length - 1)].focus();
    else if (index > 0) options[index - 1].focus();
    else if (index === 0) searchInput.current?.focus();
    else options[options.length - 1].focus();
  };

  const renderOption = (item: FileSwitchItem) => (
    <button type="button" className="project-more-item project-file-option" key={item.id}
      title={item.title || item.path} aria-pressed={item.id === activeItem?.id}
      onClick={() => { closeAndFocus(); onSelect(item); }}>
      <span className="project-file-name">{item.label}</span>
      {item.isEntry && protectedEntryHint && <span className="project-editor-status"
        title={protectedEntryHint}>{t('fileSwitch.entryBadge')}</span>}
      {item.dirty && <span aria-label={t('fileSwitch.unsavedDot')} className="project-file-dirty">●</span>}
      {item.missing && <span className="project-editor-status">{t('fileSwitch.missingBadge')}</span>}
    </button>
  );
  const groups = [
    { label: fileGroupLabel, files: matching.filter(item => !item.isEntry && !item.referenced) },
    { label: t('fileSwitch.referencedFiles'), files: matching.filter(item => !item.isEntry && item.referenced) },
  ];
  const filePath = activeItem?.title ?? activeItem?.path;

  return <div className="project-file-controls" ref={wrapper}
    onBlur={event => {
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget as Node)) setExpanded(undefined);
    }}
    onKeyDown={event => {
      if (event.key !== 'Escape' || !expanded) return;
      event.preventDefault();
      event.stopPropagation();
      closeAndFocus();
    }}>
    <div className="project-file-select">
      <button ref={fileButton} className="btn btn-secondary btn-sm project-file-trigger" type="button"
        disabled={disabled} title={filePath} aria-label={filePath ? `${t('fileSwitch.selectFile')} · ${filePath}` : t('fileSwitch.selectFile')}
        aria-expanded={expanded === 'files'} aria-controls={expanded === 'files' ? panelId : undefined}
        onClick={() => { setSearch(''); setExpanded(expanded === 'files' ? undefined : 'files'); }}>
        <code className="project-file-name">{filePath ?? t('fileSwitch.selectFile')}</code>
        {activeItem?.dirty && <span aria-label={t('fileSwitch.unsavedDot')} className="project-file-dirty">●</span>}
        <Icon name="chevronDown" />
      </button>
      {!disabled && expanded === 'files' && <div className="project-more-menu project-file-menu" ref={filePanel} id={panelId}
        onKeyDown={onFilesKeyDown}>
        <input type="search" autoFocus ref={searchInput} className="form-input" aria-label={t('fileSwitch.searchFiles')}
          placeholder={t('fileSwitch.searchFiles')} value={search} onChange={event => setSearch(event.target.value)} />
        <div className="project-file-options">
          {matching.filter(item => item.isEntry).map(renderOption)}
          {groups.filter(group => group.files.length > 0).map(group => group.label ? <section key={group.label} aria-label={group.label}>
            <h4>{group.label}</h4>
            {group.files.map(renderOption)}
          </section> : group.files.map(renderOption))}
          {!matching.length && <p role="status">{t('fileSwitch.noMatchingFiles')}</p>}
        </div>
      </div>}
    </div>
    {onCreate && <button type="button" className="btn btn-secondary btn-sm" disabled={disabled}
      onClick={() => { setExpanded(undefined); onCreate(); }}>+ {createLabel || t('fileSwitch.newFile')}</button>}
    {activeItem?.isEntry && protectedEntryHint && <span className="project-editor-status" title={protectedEntryHint}>
      {t('fileSwitch.entryBadge')}
    </span>}
    {activeItem && (onRename || onDelete) && <div className="project-more-actions">
      <button type="button" ref={actionButton} className="btn btn-secondary btn-sm" disabled={disabled}
        title={t('fileSwitch.fileActions')} aria-label={t('fileSwitch.fileActions')}
        aria-expanded={expanded === 'actions'} aria-controls={expanded === 'actions' ? actionsId : undefined}
        onClick={() => setExpanded(expanded === 'actions' ? undefined : 'actions')}><Icon name="more" /></button>
      {!disabled && expanded === 'actions' && <div className="project-more-menu" id={actionsId}>
        {onRename && <button type="button" className="project-more-item"
          onClick={() => { closeAndFocus(); onRename(activeItem); }}>{t('fileSwitch.renameFile')}</button>}
        {onDelete && <button type="button" className="project-more-item project-more-item-danger"
          onClick={() => { closeAndFocus(); onDelete(activeItem); }}>{t('fileSwitch.deleteFile')}</button>}
      </div>}
    </div>}
  </div>;
}
