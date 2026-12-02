import { useEffect, useState, type ReactNode } from 'react';
import { useI18n } from '../../i18n';
import { api, type Execution, type Project } from '../../services/api';
import { ExecutionConsoleModal } from '../Execution/ExecutionConsoleModal';

const recentLimit = 50;

export function ProjectExecutionOverview({ project, targetDetails, submittedId, onOpenTerminal }: {
  project: Project;
  targetDetails: ReactNode;
  submittedId?: number;
  onOpenTerminal?: (assetId: number) => void;
}) {
  const { t } = useI18n();
  const [records, setRecords] = useState<Execution[]>();
  const [error, setError] = useState('');
  const projectId = project.id;

  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const result = await api.executions.list(projectId, recentLimit);
        if (active) {
          setRecords(result ?? []);
          setError('');
        }
      } catch (failure) {
        if (active) setError(String(failure));
      } finally {
        if (active) timer = setTimeout(load, 5000);
      }
    }
    void load();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [projectId, submittedId]);

  const success = records?.filter(record => record.status === 'success').length ?? 0;
  const failure = records?.filter(record => record.status === 'failed').length ?? 0;
  const running = records?.filter(record => record.status === 'running').length ?? 0;
  const latest = records?.[0];
  const submitted = records?.find(record => record.id === submittedId);
  const showSubmitted = submittedId !== undefined &&
    (submittedId > (latest?.id ?? 0) || submitted?.status === 'queued' || submitted?.status === 'running');
  const executionId = showSubmitted ? submittedId : latest?.id;
  const executionStatus = showSubmitted ? submitted?.status ?? 'queued' : latest?.status;

  return (
    <div className="project-overview">
      <div className="project-overview-cards">
        <section className="card project-play-overview">
          <h3>{t('projects.overviewExecutionConfig')}</h3>
          {targetDetails}
        </section>
        <section className="card project-execution-summary">
          <h3>{t('projects.recentExecutions')}</h3>
          {records && <dl aria-label={t('projects.recentExecutionsLimit', { count: recentLimit })}>
            <div><dt>{t('projects.recentExecutionsTotal')}</dt><dd>{records.length}</dd></div>
            <div><dt>{t('history.success')}</dt><dd className="project-execution-success">{success}</dd></div>
            <div><dt>{t('history.failed')}</dt><dd className={failure ? 'project-execution-failed' : undefined}>{failure}</dd></div>
            <div><dt>{t('history.running')}</dt><dd className="project-execution-running">{running}</dd></div>
          </dl>}
          {error && <p role="alert">{t('projects.recentExecutionsError', { error })}</p>}
          {!records && !error && <p role="status">{t('common.loading')}</p>}
          {records?.length === 0 && !executionId && <p>{t('projects.noProjectExecutions')}</p>}
        </section>
      </div>
      {executionId && (
        <ExecutionConsoleModal
          key={executionId}
          isOpen
          embedded
          executionId={executionId}
          projectName={project.name}
          initialStatus={executionStatus}
          initialLogText={`[Execution #${executionId}]`}
          onOpenTerminal={onOpenTerminal}
        />
      )}
    </div>
  );
}
