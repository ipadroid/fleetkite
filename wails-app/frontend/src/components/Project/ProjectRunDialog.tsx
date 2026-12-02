import React, { useEffect, useId, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { useToast } from '../common/Toast';
import { api, type ExecutionOptions, type Project } from '../../services/api';
import { ProjectRunTagPicker, type ProjectTagSelection } from './ProjectRunTagPicker';
import './ProjectRunDialog.css';

interface ProjectRunDialogProps {
  project: Pick<Project, 'id' | 'name'>;
  checkMode: boolean;
  onClose: () => void;
  onSubmitted: (projectId: number, executionId: number) => void;
  onOpenPluginManager?: () => void;
}

type ProjectRunForm = Omit<ExecutionOptions, 'concurrency' | 'tags' | 'skip_tags'> & { concurrency: string };

export function buildProjectRunOptions(
  { concurrency, ...options }: ProjectRunForm,
  { include, skip }: ProjectTagSelection,
): ExecutionOptions {
  return {
    ...options,
    concurrency: Number(concurrency) || 0,
    tags: include.join(','),
    skip_tags: skip.filter(tag => !include.includes(tag)).join(','),
  };
}

export function ProjectRunDialog({ project, checkMode, onClose, onSubmitted, onOpenPluginManager }: ProjectRunDialogProps) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const [form, setForm] = useState<ProjectRunForm>({
    check_mode: checkMode,
    diff_mode: true,
    concurrency: '',
    limit: '',
  });
  const [isLaunching, setIsLaunching] = useState(false);
  const [launchError, setLaunchError] = useState('');
  const pending = useRef(false);
  const titleId = useId();
  const [selection, setSelection] = useState<ProjectTagSelection>({ include: [], skip: [] });
  const [tagResult, setTagResult] = useState<{ tags: string[]; status: 'loading' | 'ready' | 'error' }>({
    tags: [], status: 'loading',
  });

  useEffect(() => {
    let active = true;
    api.projects.listExecutionTags(project.id).then(tags => {
      if (active) setTagResult({ tags: tags ?? [], status: 'ready' });
    }).catch(() => {
      if (active) setTagResult({ tags: [], status: 'error' });
    });
    return () => { active = false; };
  }, [project.id]);

  const close = () => {
    if (!pending.current) onClose();
  };

  const handleExecute = async () => {
    if (pending.current) return;
    pending.current = true;
    setIsLaunching(true);
    setLaunchError('');
    try {
      const id = await api.projects.execute(project.id, buildProjectRunOptions(form, selection));
      showToast(t('automation.submitted', { id }), 'success');
      onSubmitted(project.id, id);
    } catch (error) {
      setLaunchError(error instanceof Error ? error.message : String(error));
    } finally {
      pending.current = false;
      setIsLaunching(false);
    }
  };

  return (
    <div className="modal-overlay" onClick={close}>
      <div className="modal project-run-dialog" role="dialog" aria-modal="true" aria-labelledby={titleId}
        onClick={event => event.stopPropagation()}>
        <div className="modal-header">
          <h2 className="modal-title" id={titleId}>
            <span>{t('projects.targetProject')}</span>
            {project.name}
          </h2>
          <button type="button" className="modal-close" aria-label={t('common.cancel')} disabled={isLaunching} onClick={close}>✕</button>
        </div>

        <div className="project-run-body">
          <div className="project-run-row project-run-modes">
            <label>
              <input type="checkbox" checked={form.check_mode}
                onChange={event => setForm({ ...form, check_mode: event.target.checked })} />
              {t('projects.checkMode')}
            </label>
            <label>
              <input type="checkbox" checked={form.diff_mode}
                onChange={event => setForm({ ...form, diff_mode: event.target.checked })} />
              {t('projects.diffMode')}
            </label>
          </div>

          <div className="project-run-row">
            <label>
              <span className="form-label">{t('projects.concurrency')}</span>
              <input type="number" className="form-input" min="1" max="50" value={form.concurrency}
                placeholder={t('projects.usePlaybookConfig')}
                onChange={event => setForm({ ...form, concurrency: event.target.value })} />
            </label>
            <label>
              <span className="form-label">{t('projects.taskTimeout')}</span>
              <input className="form-input" value={form.task_timeout || ''} placeholder="2m"
                title={t('projects.taskTimeoutHint')}
                onChange={event => setForm({ ...form, task_timeout: event.target.value })} />
            </label>
          </div>

          <ProjectRunTagPicker choices={tagResult.tags} status={tagResult.status} selection={selection} onChange={setSelection} />

          <label>
            <span className="form-label">{t('projects.limit')}</span>
            <input className="form-input" placeholder={t('projects.limitPlaceholder')} value={form.limit}
              onChange={event => setForm({ ...form, limit: event.target.value })} />
          </label>

          <label>
            <span className="form-label">{t('projects.extraVars')}</span>
            <textarea className="form-input" rows={2} spellCheck={false} autoComplete="off"
              value={form.extra_vars ?? ''} placeholder="release: staging"
              onChange={event => setForm({ ...form, extra_vars: event.target.value })} />
            <small>{t('projects.extraVarsHint')}</small>
          </label>

          {launchError && (
            <div className="project-launch-error" role="alert">
              <strong>{t('projects.launchFailed')}</strong>
              {/ is not approved| has invalid approval/.test(launchError) && <p>{t('projects.pluginApprovalRequired')}</p>}
              <p>{launchError}</p>
              {onOpenPluginManager && /check project plugins before execution:|locked plugin |plugins\.lock\.json/.test(launchError) && (
                <button type="button" className="btn btn-secondary btn-sm" onClick={onOpenPluginManager}>
                  {t('projects.openPluginManager')}
                </button>
              )}
            </div>
          )}
          <div className="form-actions">
            <button type="button" className="btn btn-secondary" disabled={isLaunching} onClick={close}>
              {t('common.cancel')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={handleExecute}
              disabled={isLaunching}
            >
              {isLaunching ? t('projects.launching') : form.check_mode ? t('projects.startCheck') : t('projects.startRun')}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
