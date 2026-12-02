import type { ReactNode } from 'react';
import { useI18n } from '../../i18n';
import type { TargetPreview } from '../../services/api';
import { targetSourceLabels } from './ProjectTargetPicker';

const groupNamePattern = /^[A-Za-z_][A-Za-z0-9_-]*$/;

export function ProjectTargetsOverview({ pattern, preview, error, playSelector, creatingGroup, onCreateGroup, onOpenInventory }: {
  pattern: string;
  preview?: TargetPreview;
  error?: string;
  playSelector?: ReactNode;
  creatingGroup: boolean;
  onCreateGroup: (name: string) => void;
  onOpenInventory?: () => void;
}) {
  const { t } = useI18n();
  const source = preview?.source;
  const usesAssets = source === 'assets';
  const target = preview?.pattern || pattern;

  return <details className="project-overview-targets">
    <summary>
      <span className="project-play-summary">
        <span className="project-play-summary-text" title={target}>{t('projects.playTargetSummary', { target })}</span>
        {preview && <span className="project-play-summary-count">{t('projects.playHostCount', { count: preview.matched })}</span>}
      </span>
    </summary>
    <div className="project-overview-targets-body">
      {playSelector}
      {source ? <>
        <div className="project-overview-targets-source">
          <span>{t('projects.targetSource')} <strong>{t(targetSourceLabels[source])}</strong></span>
          {usesAssets && onOpenInventory && <button type="button" className="btn btn-secondary btn-sm" onClick={onOpenInventory}>
            {t('projects.openBundleInventory')}
          </button>}
        </div>
        <p>{t('projects.availableTargetGroups')} {preview.groups.length ? preview.groups.join('、') : t('projects.noTargetGroups')}</p>
        {preview.unmatched.length > 0 && <>
          <p>{t('projects.targetUnmatched', { targets: preview.unmatched.join('、') })}</p>
          {usesAssets && <ul>
            {preview.unmatched.filter(name => name !== 'all' && groupNamePattern.test(name)).map(name => (
              <li key={name}>
                <strong>{name}</strong>
                {preview.groups.includes(name) ? <span> · {t('projects.bundleAssignHost')}</span> : (
                  <button type="button" className="btn btn-secondary btn-sm" disabled={creatingGroup}
                    onClick={() => onCreateGroup(name)}>{t('projects.bundleCreateGroup')}</button>
                )}
              </li>
            ))}
          </ul>}
        </>}
      </> : <p role={error ? 'alert' : 'status'}>
        {error ? t('projects.targetPreviewUnavailable', { error }) : t('projects.targetPreviewLoading')}
      </p>}
    </div>
  </details>;
}
