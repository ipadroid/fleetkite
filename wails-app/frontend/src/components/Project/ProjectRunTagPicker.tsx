import { useEffect, useId, useRef, useState } from 'react';
import { useI18n } from '../../i18n';

export interface ProjectTagSelection {
  include: string[];
  skip: string[];
}

export function addProjectTags(selection: ProjectTagSelection, field: keyof ProjectTagSelection, input: string): ProjectTagSelection {
  const blocked = selection[field === 'include' ? 'skip' : 'include'];
  const tags = input.split(',').map(tag => tag.trim()).filter(tag => tag && !blocked.includes(tag));
  return { ...selection, [field]: [...new Set([...selection[field], ...tags])] };
}

interface Props {
  choices: string[];
  selection: ProjectTagSelection;
  status: 'loading' | 'ready' | 'error';
  onChange: (value: ProjectTagSelection) => void;
}

export function ProjectRunTagPicker({ choices, selection, status, onChange }: Props) {
  const { t } = useI18n();
  const id = useId();
  const rowRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<keyof ProjectTagSelection>();
  const [custom, setCustom] = useState('');

  useEffect(() => {
    if (!open) return;
    const closeOutside = (event: PointerEvent) => {
      if (event.target instanceof Node && !rowRef.current?.contains(event.target)) setOpen(undefined);
    };
    document.addEventListener('pointerdown', closeOutside);
    return () => document.removeEventListener('pointerdown', closeOutside);
  }, [open]);

  const tags = [...new Set([...choices, ...selection.include, ...selection.skip])];
  return (
    <div className="project-run-row" ref={rowRef}>
      {(['include', 'skip'] as const).map(field => {
        const label = t(field === 'include' ? 'projects.tags' : 'projects.skipTags');
        const selected = selection[field];
        const blocked = selection[field === 'include' ? 'skip' : 'include'];
        const buttonId = `${id}-${field}`;
        return (
          <div className="project-run-tag-field" key={field} onKeyDown={event => {
            if (event.key === 'Escape' && open === field) {
              event.stopPropagation();
              setOpen(undefined);
              document.getElementById(buttonId)?.focus();
            }
          }}>
            <label className="form-label" htmlFor={buttonId}>{label}</label>
            <button type="button" id={buttonId} className="form-input project-run-tag-trigger"
              aria-expanded={open === field} aria-controls={open === field ? `${buttonId}-choices` : undefined}
              aria-label={`${label} · ${selected.join(', ') || t('projects.noTagsSelected')}`}
              title={selected.join(', ') || undefined}
              onClick={() => { setCustom(''); setOpen(open === field ? undefined : field); }}>
              <span>{selected.join(', ') || t('projects.noTagsSelected')}</span><span aria-hidden="true">▾</span>
            </button>
            {open === field && (
              <div id={`${buttonId}-choices`} className="project-run-tag-dropdown">
                <div className="project-run-tag-options" role="group" aria-labelledby={buttonId}>
                  {status !== 'ready' && <small role="status">{t(status === 'loading' ? 'common.loading' : 'projects.tagDiscoveryFailed')}</small>}
                  {tags.map(tag => (
                    <label key={tag} className="project-run-tag-option">
                      <input type="checkbox" checked={selected.includes(tag)} disabled={blocked.includes(tag)}
                        onChange={event => onChange(event.target.checked
                          ? addProjectTags(selection, field, tag)
                          : { ...selection, [field]: selected.filter(value => value !== tag) })} />
                      <span>{tag}</span>
                    </label>
                  ))}
                </div>
                <form className="project-run-custom-tag" onSubmit={event => {
                  event.preventDefault();
                  onChange(addProjectTags(selection, field, custom));
                  setCustom('');
                }}>
                  <input className="form-input" aria-label={t('projects.customTags')}
                    placeholder={t('projects.customTags')} value={custom} onChange={event => setCustom(event.target.value)} />
                  <button type="submit" className="btn btn-secondary btn-sm"
                    disabled={!custom.split(',').some(tag => tag.trim() && !blocked.includes(tag.trim()) && !selected.includes(tag.trim()))}>
                    {t('projects.addTags')}
                  </button>
                </form>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
