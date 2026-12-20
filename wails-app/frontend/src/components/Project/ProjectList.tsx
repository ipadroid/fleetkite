import { useMemo } from 'react';
import { useI18n } from '../../i18n';
import { Icon, IconButton } from '../common/ActionIcon';
import { WorkspaceSearch } from '../common/WorkspaceSearch';
import type { Project, ProjectActivity } from '../../services/api';
import { filterProjects, type ProjectCategoryFilter } from '../../pages/projectList';
import { getPlaybookCounts } from './playbookParser';
import './ProjectList.css';

interface ProjectListProps {
  projects: Project[];
  activity: ReadonlyMap<number, ProjectActivity>;
  selectedProjectId?: number;
  loading: boolean;
  importing: boolean;
  importDisabled: boolean;
  searchQuery: string;
  setSearchQuery: (query: string) => void;
  categoryFilter: ProjectCategoryFilter;
  setCategoryFilter: (category: ProjectCategoryFilter) => void;
  listCollapsed: boolean;
  toggleList: () => void;
  onSelect: (project: Project) => void;
  onCreate: () => void;
  onImport: () => void;
  onOpenWizard?: () => void;
  onPin: (project: Project, pinned: boolean) => void;
  onCopy: (project: Project) => void;
  onEdit: (project: Project) => void;
  onRun: (project: Project) => void;
  onDelete: (project: Project) => void;
  onSchedule: (project: Project, scheduled: boolean) => void;
  actionsDisabled: boolean;
}

export function ProjectRunStatus({ status }: { status?: string }) {
  const { t, language } = useI18n();
  const en = language === 'en';
  const key = status === 'pending' ? 'queued' : status;
  const known = key && ['success', 'failed', 'queued', 'running', 'interrupted', 'stopped'].includes(key);
  const value = known ? t('history.' + key) : status === '' ? (en ? 'Not run' : '未执行') : (en ? 'Unknown' : '未知');
  return <span className="project-run-status" data-status={key}>
    {en ? 'Last run · ' : '最近执行 · '}{value}
  </span>;
}

export function ProjectList({
  projects, activity, selectedProjectId, loading, importing, importDisabled, searchQuery, setSearchQuery,
  categoryFilter, setCategoryFilter, listCollapsed, toggleList, onSelect, onCreate, onImport, onOpenWizard,
  onPin, onCopy, onEdit, onRun, onDelete, onSchedule, actionsDisabled,
}: ProjectListProps) {
  const { t, language } = useI18n();
  const en = language === 'en';
  const counts = useMemo(() => new Map(projects.map(p => [p.id, getPlaybookCounts(p.config)])), [projects]);
  const visible = filterProjects(projects, searchQuery, categoryFilter, activity);
  const pinnedCount = projects.filter(p => activity.get(p.id)?.pinned).length;
  return (
    <aside className="workspace-list workspace-project-list" aria-label={t('projects.title')} data-collapsed={listCollapsed} hidden={listCollapsed}>
      <div className="workspace-list-content" id="project-list-content">
        <div className="workspace-search-row">
          <WorkspaceSearch label={t('projects.searchPlaceholder')} value={searchQuery} onChange={setSearchQuery} />
          {onOpenWizard && <IconButton icon="wizard" label={t('projects.openWizard')} onClick={onOpenWizard} />}
          <IconButton icon="hosts" label={t('layout.collapse', { panel: t('projects.title') })}
            aria-controls="project-list-content" aria-expanded={!listCollapsed} onClick={toggleList} />
        </div>
        <div className="project-list-tools">
          <button type="button" aria-pressed={categoryFilter === 'all'} onClick={() => setCategoryFilter('all')}>
            {t('projects.tabAll')} {projects.length}
          </button>
          <button type="button" aria-pressed={categoryFilter === 'pinned'} onClick={() => setCategoryFilter('pinned')}>
            {en ? 'Pinned' : '已固定'} {pinnedCount}
          </button>
          <button type="button" className="btn btn-primary btn-sm project-list-create-btn"
            onClick={onCreate} aria-label={t('projects.newProject')} title={t('projects.newProject')}>
            <Icon name="plus" />
          </button>
          <IconButton icon="upload" label={t(importing ? 'projects.importing' : 'projects.importProject')}
            disabled={importDisabled} onClick={onImport} />
        </div>
        <div className="project-card-list">
          {loading ? <p role="status">{t('common.loading')}</p> :
            !visible.length ? <p>{t('projects.noMatchedProjects')}</p> : visible.map(project => {
              const info = activity.get(project.id);
              const pinned = !!info?.pinned;
              const schedules = info?.schedule_count ?? 0;
              const { tasks, plays } = counts.get(project.id)!;
              return <article className="playbook-card" data-selected={selectedProjectId === project.id} key={project.id}>
                <button type="button" className="playbook-summary" onClick={() => onSelect(project)}
                  aria-current={selectedProjectId === project.id} title={project.name}>
                  <strong>{project.name}</strong>
                  <span className="playbook-line" data-status={info?.last_status} />
                  <span className="playbook-counts">{plays} Plays · <span>{tasks} {t('projects.tasksUnit')}</span></span>
                  <ProjectRunStatus status={info?.last_status} />
                </button>
                <IconButton icon="clock" className="playbook-clock" data-scheduled={schedules > 0} disabled={!info}
                  label={schedules ? (en ? 'View schedules (' + schedules + ')' : '查看定时任务（' + schedules + '）')
                    : t('automation.newSchedule')}
                  onClick={() => onSchedule(project, schedules > 0)} />
                <div className="playbook-actions" role="group" aria-label={project.name}>
                  <IconButton icon="pin" aria-pressed={pinned} disabled={!info}
                    label={pinned ? (en ? 'Unpin' : '取消固定') : (en ? 'Pin' : '固定到顶部')}
                    onClick={() => onPin(project, !pinned)} />
                  <IconButton icon="copy" label={en ? 'Duplicate project' : '复制项目'} disabled={actionsDisabled} onClick={() => onCopy(project)} />
                  <IconButton icon="play" label={t('projects.btnRun')} disabled={actionsDisabled} onClick={() => onRun(project)} />
                  <IconButton icon="edit" label={t('projects.modalEditTitle')} disabled={actionsDisabled} onClick={() => onEdit(project)} />
                  <IconButton icon="trash" label={t('projects.btnDelete')} disabled={actionsDisabled} onClick={() => onDelete(project)} />
                </div>
              </article>;
            })}
        </div>
      </div>
    </aside>
  );
}
