import { useEffect, useId, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type Project } from '../../services/api';
import type { ProjectCheckReport } from '../../services/pluginImpact';
import { checkMessage } from '../../services/checkMessage';
import { Icon, IconButton } from '../common/ActionIcon';
import './ProjectCheckDialog.css';

const severityGroups = [
  { level: 'error', titleZh: '阻断问题', titleEn: 'Errors' },
  { level: 'warning', titleZh: '需复核', titleEn: 'Warnings' },
  { level: 'deferred', titleZh: '运行时确认', titleEn: 'Deferred' },
];

export function ProjectCheckResults({ report }: { report: ProjectCheckReport }) {
  const { language } = useI18n();
  const zh = language === 'zh';
  const counts = severityGroups.map(group => ({
    ...group,
    count: report.issues.filter(issue => issue.severity === group.level).length,
  }));
  const hasIssues = report.issues.length > 0;
  return <div className="project-check-results">
    <section className="project-check-overview" aria-label={zh ? '体检总览' : 'Preflight overview'}>
      <div className="project-check-overview-head">
        <span className="project-check-eyebrow">{zh ? '体检总览' : 'Overview'}</span>
        <strong className="project-check-checked">
          {zh ? `检查了 ${report.checked} 个静态任务` : `Checked ${report.checked} static tasks`}
        </strong>
      </div>
      <ul className="project-check-counts">
        {counts.map(({ level, titleZh, titleEn, count }) => (
          <li key={level} className={`project-check-count project-check-count-${level}`}
            data-zero={count === 0 ? 'true' : undefined}>
            <span className="project-check-dot" aria-hidden="true" />
            <span>{zh ? titleZh : titleEn}</span>
            <strong className="project-check-count-value">{count}</strong>
          </li>
        ))}
      </ul>
    </section>
    {!hasIssues ? <div className="project-check-empty" role="status">
      <span className="project-check-empty-icon" aria-hidden="true"><Icon name="check" /></span>
      <strong>{zh ? '未发现静态问题。' : 'No static issues found.'}</strong>
    </div> : <div className="project-check-groups">
      {severityGroups.map(({ level, titleZh, titleEn }) => {
        const items = report.issues.filter(issue => issue.severity === level);
        if (!items.length) return null;
        return <section key={level} className={`project-check-group project-check-group-${level}`}>
          <h3 className="project-check-group-title">
            <span className="project-check-dot" aria-hidden="true" />
            <span>{zh ? titleZh : titleEn}</span>
            <span className="project-check-group-count">({items.length})</span>
          </h3>
          <ul className="project-check-issues">
            {items.map((item, index) => <li key={`${item.location}-${item.severity}-${index}`} className="project-check-issue">
              <code className="project-check-location">{item.location}</code>
              <p className="project-check-message">{checkMessage(item.message, zh)}</p>
            </li>)}
          </ul>
        </section>;
      })}
    </div>}
  </div>;
}

export function ProjectCheckDialog({ project, onClose }: { project: Project; onClose: () => void }) {
  const { t, language } = useI18n();
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const [report, setReport] = useState<ProjectCheckReport>();
  const [failed, setFailed] = useState(false);
  const zh = language === 'zh';

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  useEffect(() => {
    let active = true;
    setReport(undefined);
    setFailed(false);
    api.projects.preflight(project.id).then(result => {
      if (active) setReport(result);
    }).catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [project.id]);

  const loading = !report && !failed;
  return <dialog ref={dialog} className="project-check-dialog" aria-labelledby={titleId}
    aria-busy={loading || undefined} onClose={onClose}>
    <header className="project-check-header">
      <h2 id={titleId} className="project-check-title">
        <span className="project-check-title-label">{zh ? '项目体检' : 'Project preflight'}</span>
        <span className="project-check-title-project">{project.name}</span>
      </h2>
      <IconButton icon="close" label={t('projects.close')} className="project-check-close" onClick={onClose} />
    </header>
    <div className="project-check-body">
      <p className="project-check-note">{zh ? '仅检查已保存的项目。不会连接主机、运行任务或验证实际登录。'
        : 'Checks the saved project only. No host connections, task execution or login attempts.'}</p>
      {failed ? <div className="project-check-failure" role="alert">
        <strong>{zh ? '项目体检失败' : 'Preflight failed'}</strong>
        <p>{zh ? '无法读取项目，请检查配置和工作区。' : 'Could not read the project. Check its configuration and workspace.'}</p>
      </div> : report ? <ProjectCheckResults report={report} /> : <div className="project-check-loading" role="status">
        <span className="project-check-spinner" aria-hidden="true" />
        <span>{t('common.loading')}</span>
      </div>}
    </div>
    <footer className="project-check-footer">
      <button type="button" className="btn btn-secondary btn-sm" onClick={onClose}>{t('projects.close')}</button>
    </footer>
  </dialog>;
}
