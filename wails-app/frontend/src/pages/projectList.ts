import type { Project } from '../services/api';

export type ProjectCategoryFilter = 'all' | 'ready' | 'archived';

/** 根据当前分类筛选与搜索关键词过滤剧本项目，空或纯空白关键词恢复当前筛选下的全部项目。 */
export function filterProjects(
  projects: Project[],
  searchQuery: string,
  categoryFilter: ProjectCategoryFilter = 'all',
): Project[] {
  const byCategory = categoryFilter === 'archived' ? [] : projects;
  const search = searchQuery.trim().toLowerCase();
  if (!search) return byCategory;
  return byCategory.filter((project) => (project.name ?? '').toLowerCase().includes(search));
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
