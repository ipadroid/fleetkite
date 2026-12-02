import type { ReactNode } from 'react';
import { useI18n } from '../../i18n';

export type ProjectEditorMode = 'visual' | 'yaml';

export function ProjectEditorToolbar({ title, fileControls, badge, mode, onModeChange, dirty, valid, errorLine, busy, onDiscard, onSave, children }: {
  title: string;
  fileControls?: ReactNode;
  badge?: string | null;
  mode: ProjectEditorMode;
  onModeChange: (mode: ProjectEditorMode) => void;
  dirty: boolean;
  valid: boolean;
  errorLine?: number;
  busy: boolean;
  onDiscard: () => void;
  onSave: () => void;
  children?: ReactNode;
}) {
  const { t } = useI18n();
  return <div className="project-yaml-toolbar">
    <div className="project-yaml-heading">
      {fileControls ?? <h3><code>{title}</code></h3>}
      {badge && <span className="project-editor-status">{badge}</span>}
      <span className={`project-editor-status ${dirty ? 'is-dirty' : 'is-synced'}`}>
        {dirty ? '● ' : '✓ '}{t(dirty ? 'projects.unsaved' : 'projects.synced')}
      </span>
      <span className={`project-editor-status ${valid ? 'is-valid' : 'is-invalid'}`}>
        {valid ? '✓ ' : '⚠️ '}{t(valid ? 'projects.yamlValid' : 'projects.yamlError')}{errorLine ? ` (${errorLine})` : ''}
      </span>
    </div>
    <div className="project-yaml-actions">
      <div className="project-editor-modes">
        <button type="button" aria-pressed={mode === 'visual'} disabled={busy}
          onClick={() => onModeChange('visual')}>🎨 {t('roles.modeVisual')}</button>
        <button type="button" aria-pressed={mode === 'yaml'} disabled={busy}
          onClick={() => onModeChange('yaml')}>📝 {t('roles.modeYaml')}</button>
      </div>
      {children}
      {dirty && <button type="button" className="btn btn-secondary btn-sm" disabled={busy}
        onClick={onDiscard}>↺ {t('projects.discard')}</button>}
      <button type="button" className="btn btn-primary btn-sm" disabled={busy || !valid || !dirty}
        title={!valid ? t('projects.yamlErrorSaveForbidden') : undefined} onClick={onSave}>
        💾 {t(busy ? 'projects.saving' : 'projects.saveChanges')}
      </button>
    </div>
  </div>;
}
