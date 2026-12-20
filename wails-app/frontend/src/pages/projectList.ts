import type { Project, ProjectActivity } from '../services/api';

export type ProjectCategoryFilter = 'all' | 'pinned';

export function filterProjects(
  projects: Project[], searchQuery: string, categoryFilter: ProjectCategoryFilter = 'all',
  activity: ReadonlyMap<number, ProjectActivity> = new Map(),
): Project[] {
  const search = searchQuery.trim().toLowerCase();
  const pinned = (p: Project) => !!activity.get(p.id)?.pinned;
  return projects.filter(p => (categoryFilter === 'all' || pinned(p)) && p.name.toLowerCase().includes(search))
    .sort((a,b) => Number(pinned(b)) - Number(pinned(a)));
}

/** 从项目列表中移除已删除的项目。 */
export function removeDeletedProject(projects: Project[], deletedId: number): Project[] {
  return projects.filter((project) => project.id !== deletedId);
}

/** 删除项目后计算下一个应当选中的项目 ID，没有剩余项目时返回 null。 */
export function nextSelectedProjectIdAfterDelete(
  remainingProjects: Project[],
  currentSelectedId: number | null,
  deletedId: number,
): number | null {
  if (
    currentSelectedId !== null &&
    currentSelectedId !== deletedId &&
    remainingProjects.some((project) => project.id === currentSelectedId)
  ) {
    return currentSelectedId;
  }
  return remainingProjects[0]?.id ?? null;
}
