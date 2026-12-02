import { useState } from 'react';
import { useI18n } from '../../i18n';
import type { TargetPreview } from '../../services/api';

export const targetSourceLabels: Record<TargetPreview['source'], string> = {
  assets: 'projects.sourceAssets',
  inventory: 'projects.sourceEmbeddedGroups',
  servers: 'projects.sourceEmbeddedServers',
};

export function ProjectTargetPicker({ preview, error, pattern, onChange }: {
  preview?: TargetPreview;
  error?: string;
  pattern: string;
  onChange: (next: string) => Promise<boolean>;
}) {
  const { t } = useI18n();
  const [custom, setCustom] = useState(false);
  const [draft, setDraft] = useState('');
  const [pickerOpen, setPickerOpen] = useState(false);
  const all = pattern === 'all' || pattern === '*';
  const selected = all ? [] : pattern.split(/[,:]+/).map(token => token.trim()).filter(Boolean);

  const toggleGroup = (name: string) => {
    const next = selected.includes(name) ? selected.filter(value => value !== name) : [...selected, name];
    if (next.length) void onChange(next.join(','));
  };

  const saveDraft = async () => {
    const value = draft.trim();
    if (!value) return;
    if (await onChange(value)) setCustom(false);
  };

  return (
    <section className="card project-target-card" aria-labelledby="project-target-title">
      <div className="project-target-heading">
        <h3 id="project-target-title">{t('projects.executionTarget')}</h3>
        <button type="button" className="btn btn-secondary btn-sm" aria-expanded={custom}
          onClick={() => { setDraft(pattern); setCustom(!custom); setPickerOpen(false); }}>
          {t(custom ? 'projects.hostsBackToSelect' : 'projects.editTargetExpression')}
        </button>
      </div>
      {preview ? (
        <p className="project-target-source">
          {t('projects.targetSource')} <strong>{t(targetSourceLabels[preview.source])}</strong>
          <span> · {t('projects.targetInventorySize', { count: preview.total })}</span>
        </p>
      ) : <p role={error ? 'alert' : 'status'} className="project-target-source">
        {error ? t('projects.targetPreviewUnavailable', { error }) : t('projects.targetPreviewLoading')}
      </p>}
      {custom ? (
        <div className="project-target-expression">
          <label className="form-label" htmlFor="project-target-expression">{t('projects.editTargetExpression')}</label>
          <div className="project-target-fields">
            <input id="project-target-expression" className="form-input" value={draft}
              placeholder="web,db" onChange={event => setDraft(event.target.value)}
              onKeyDown={event => { if (event.key === 'Enter') { event.preventDefault(); saveDraft(); } }} />
            <button type="button" className="btn btn-primary btn-sm" disabled={!draft.trim()} onClick={saveDraft}>{t('common.save')}</button>
          </div>
        </div>
      ) : (
        <details className="project-target-picker" open={pickerOpen} onToggle={event => setPickerOpen(event.currentTarget.open)}>
          <summary>
            <span>{t('projects.selectExecutionTargets')}</span>
            <strong>{all ? t('projects.targetAllHosts') : pattern || t('projects.targetUnset')}</strong>
          </summary>
          {preview && <div className="project-target-options">
            <button type="button" className="btn btn-secondary btn-sm" aria-pressed={all}
              onClick={async () => { if (await onChange('all')) setPickerOpen(false); }}>{t('projects.targetAllHosts')}</button>
            {preview.groups.map(name => {
              const checked = selected.includes(name);
              return <label key={name} className="project-target-option">
                <input type="checkbox" checked={checked} disabled={checked && selected.length === 1}
                  onChange={() => toggleGroup(name)} />
                {name}
              </label>;
            })}
          </div>}
        </details>
      )}
      {preview && <div className="project-target-result" role="status">
        <span>{t(preview.matched ? 'projects.targetMatched' : 'projects.targetNoMatches', { count: preview.matched })}</span>
        {preview.unmatched.length > 0 && <span className="project-target-warning">
          {t('projects.targetUnmatched', { targets: preview.unmatched.join('、') })}
        </span>}
      </div>}
    </section>
  );
}
