import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type Project } from '../../services/api';
import type { ProjectCheckReport } from '../../services/pluginImpact';
import { checkMessage } from '../../services/checkMessage';
import { IconButton } from '../common/ActionIcon';

export function ProjectCheckResults({ report }: { report: ProjectCheckReport }) {
  const { language } = useI18n();
  const zh = language === 'zh';
  const groups = [
    { level: 'error', title: zh ? '阻断问题' : 'Errors', color: '#b91c1c' },
    { level: 'warning', title: zh ? '需复核' : 'Warnings', color: '#92400e' },
    { level: 'deferred', title: zh ? '运行时确认' : 'Deferred', color: '#1d4ed8' },
  ];
  return <>
    <strong>{zh ? `检查了 ${report.checked} 个静态任务` : `Checked ${report.checked} static tasks`}</strong>
    {report.issues.length === 0 && <p role="status">{zh ? '未发现静态问题。' : 'No static issues found.'}</p>}
    {groups.map(({ level, title, color }) => {
      const items = report.issues.filter(issue => issue.severity === level);
      if (!items.length) return null;
      return <section key={level}>
        <h3 style={{ color, fontSize: 14 }}>{title} ({items.length})</h3>
        <ul style={{ paddingLeft: 18, overflowWrap: 'anywhere' }}>
          {items.map((item, index) => <li key={index} style={{ marginBottom: 10 }}>
            <code>{item.location}</code><br />{checkMessage(item.message, zh)}
          </li>)}
        </ul>
      </section>;
    })}
  </>;
}

export function ProjectCheckDialog({ project, onClose }: { project: Project; onClose: () => void }) {
  const { t, language } = useI18n();
  const dialog = useRef<HTMLDialogElement>(null);
  const [report, setReport] = useState<ProjectCheckReport>();
  const [failed, setFailed] = useState(false);
  const zh = language === 'zh';
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
    let active = true;
    api.projects.preflight(project.id).then(result => {
      if (active) setReport(result);
    }).catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [project.id]);
  return <dialog ref={dialog} className="modal inventory-dialog inventory-host-dialog"
    aria-labelledby="check-title" onClose={onClose}>
    <header className="modal-header">
      <h2 className="modal-title" id="check-title">{zh ? '项目体检' : 'Project preflight'} · {project.name}</h2>
      <IconButton icon="close" label={t('projects.close')} onClick={onClose} />
    </header>
    <div className="modal-body" style={{ maxHeight: '65vh', overflowY: 'auto' }}>
      <p className="page-subtitle">{zh ? '仅检查已保存的项目。不会连接主机、运行任务或验证实际登录。'
        : 'Checks the saved project only. No host connections, task execution or login attempts.'}</p>
      {failed ? <p role="alert">{zh ? '无法读取项目，请检查配置和工作区。' : 'Could not read the project. Check its configuration and workspace.'}</p>
        : report ? <ProjectCheckResults report={report} /> : <p role="status">{t('common.loading')}</p>}
    </div>
  </dialog>;
}
