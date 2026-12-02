import { useState } from 'react';
import { useI18n } from '../../i18n';
import { KeyValueEditor } from '../common/KeyValueEditor';
import { ProjectSidePanel } from './ProjectSidePanel';

export function ProjectVariablesPanel({ playName, globalVars, playVars, onGlobalChange, onPlayChange, onClose }: {
  playName: string;
  globalVars: Record<string, unknown>;
  playVars: Record<string, unknown>;
  onGlobalChange: (vars: Record<string, unknown>) => void;
  onPlayChange: (vars: Record<string, unknown>) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [scope, setScope] = useState<'global' | 'play'>('global');
  return <ProjectSidePanel title={t('projects.variables')} onClose={onClose}>
    <div className="project-editor-modes">
      <button type="button" aria-pressed={scope === 'global'} onClick={() => setScope('global')}>
        {t('projects.globalVarsTitle')} ({Object.keys(globalVars).length})
      </button>
      <button type="button" aria-pressed={scope === 'play'} onClick={() => setScope('play')}>
        {t('projects.playVarsTitle')} ({Object.keys(playVars).length})
      </button>
    </div>
    <section hidden={scope !== 'global'} aria-label={t('projects.globalVarsTitle')}>
      <p>{t('projects.globalVarsDesc')}</p>
      <KeyValueEditor vars={globalVars} onChange={onGlobalChange} jsonValues />
    </section>
    <section hidden={scope !== 'play'} aria-label={t('projects.playVarsTitle')}>
      <p>{t('projects.playVarsDesc', { name: playName })}</p>
      <KeyValueEditor vars={playVars} onChange={onPlayChange} jsonValues />
    </section>
    <p className="project-side-panel-hint">{t('projects.variablesSaveHint')}</p>
  </ProjectSidePanel>;
}
