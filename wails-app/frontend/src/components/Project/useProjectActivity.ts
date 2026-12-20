import { useEffect, useReducer, useState } from 'react';
import { api, type Project, type ProjectActivity, type ProjectTaskFileEntry } from '../../services/api';
import type { ProjectCheckReport } from '../../services/pluginImpact';

export function useProjectActivity(projects: Project[], submittedId?: number) {
  const [revision, refresh] = useReducer((n: number) => n + 1, 0);
  const [activity, setActivity] = useState(new Map<number, ProjectActivity>());
  useEffect(() => {
    if (!projects.length) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const rows = await api.projects.activity();
        if (active) setActivity(new Map(rows.map(row => [row.project_id, row])));
      } catch {
        if (active) setActivity(new Map());
      } finally {
        if (active) timer = setTimeout(load, 5000);
      }
    }
    void load();
    return () => { active = false; clearTimeout(timer); };
  }, [projects, submittedId, revision]);
  return { activity, refresh };
}

export type CheckResult = ProjectCheckReport | null | undefined;

export function usePlaybookCheck(project: Project | null, files: ProjectTaskFileEntry[], dirty: boolean) {
  const [revision, refresh] = useReducer((n: number) => n + 1, 0);
  const [result, setResult] = useState<{ project: Project; report: CheckResult }>();
  useEffect(() => {
    setResult(undefined);
    if (!project || dirty) return;
    let active = true;
    // Avoid scanning every transient selection while switching between projects.
    const timer = setTimeout(() => {
      api.projects.preflight(project.id).then(report => {
        if (active) setResult({ project, report });
      }).catch(() => {
        if (active) setResult({ project, report: null });
      });
    }, 180);
    return () => { active = false; clearTimeout(timer); };
  }, [project, files, dirty, revision]);
  return { report: result?.project === project ? result?.report : undefined, refresh };
}

export function checkBadge(report: CheckResult, dirty: boolean, en: boolean) {
  if (dirty) return ['dirty', en ? 'Save to check' : '待保存'];
  if (report === undefined) return ['running', en ? 'Checking' : '检查中'];
  if (report === null) return ['failed', en ? 'Unavailable' : '检查失败'];
  if (report.issues.some(i => i.severity === 'error')) return ['failed', en ? 'Blocked' : '有阻断'];
  if (report.issues.some(i => i.severity === 'warning')) return ['warning', en ? 'Review' : '需复核'];
  if (report.issues.length) return ['warning', en ? 'Deferred' : '运行时确认'];
  return ['success', en ? 'Passed' : '通过'];
}
