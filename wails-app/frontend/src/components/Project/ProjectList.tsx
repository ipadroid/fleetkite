import { useMemo } from 'react';
import { useI18n } from '../../i18n';
import { Icon, IconButton } from '../common/ActionIcon';
import type { Project } from '../../services/api';
import { filterProjects, type ProjectCategoryFilter } from '../../pages/projectList';
import { getPlaybookCounts } from './playbookParser';

interface ProjectListProps {
  projects: Project[];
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
}

// 多彩图标调色盘（参考截图中的蓝、绿、橙、紫、青等多色系微卡片）
const COLOR_PALETTES = [
  { bg: '#eff6ff', color: '#2563eb', border: '#dbeafe' }, // 蓝
  { bg: '#ecfdf5', color: '#059669', border: '#a7f3d0' }, // 绿
  { bg: '#fffbeb', color: '#d97706', border: '#fde68a' }, // 橙
  { bg: '#f5f3ff', color: '#7c3aed', border: '#ddd6fe' }, // 紫
  { bg: '#f0fdfa', color: '#0d9488', border: '#99f6e4' }, // 青
  { bg: '#fff1f2', color: '#e11d48', border: '#fecdd3' }, // 粉
];

export function ProjectList({
  projects, selectedProjectId, loading, importing, importDisabled, searchQuery, setSearchQuery,
  categoryFilter, setCategoryFilter, listCollapsed, toggleList, onSelect, onCreate, onImport, onOpenWizard,
}: ProjectListProps) {
  const { t } = useI18n();
  const visibleProjects = useMemo(
    () => loading ? [] : filterProjects(projects, searchQuery, categoryFilter)
      .map(project => ({ project, counts: getPlaybookCounts(project.config) })),
    [projects, searchQuery, categoryFilter, loading],
  );

  return (
    <aside className="workspace-list workspace-project-list" aria-label={t('projects.title')} data-collapsed={listCollapsed} hidden={listCollapsed}>
      <div className="workspace-list-content" id="project-list-content">
        {/* 列表头部 */}
        <div style={{ padding: '20px 18px 12px 18px' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '14px', gap: '8px' }}>
            <h2 style={{ fontSize: '17px', fontWeight: 700, color: '#0f172a', margin: 0, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
              {t('projects.title')}
            </h2>
            <div style={{ display: 'flex', alignItems: 'center', gap: '4px', flexShrink: 0 }}>
              {onOpenWizard && (
                <IconButton
                  icon="wizard"
                  label={t('projects.openWizard')}
                  onClick={onOpenWizard}
                />
              )}
              <IconButton
                icon="hosts"
                label={t('layout.collapse', { panel: t('projects.title') })}
                aria-controls="project-list-content"
                aria-expanded={!listCollapsed}
                onClick={toggleList}
              />
            </div>
          </div>

          {/* 搜索框 */}
          <div style={{ marginBottom: '12px', position: 'relative' }}>
            <input
              type="text"
              className="form-input"
              aria-label={t('projects.searchPlaceholder')}
              placeholder={t('projects.searchPlaceholder')}
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              style={{
                fontSize: '12px',
                height: '34px',
                paddingLeft: '32px',
                paddingRight: searchQuery ? '30px' : '10px',
                borderRadius: '8px',
                background: '#f8fafc',
                borderColor: '#e2e8f0',
              }}
            />
            <span
              aria-hidden="true"
              style={{
                position: 'absolute',
                left: '10px',
                top: '50%',
                transform: 'translateY(-50%)',
                color: '#94a3b8',
                fontSize: '13px',
                pointerEvents: 'none',
              }}
            >
              🔍
            </span>
            {searchQuery && (
              <button
                type="button"
                aria-label={t('projects.clearSearch')}
                title={t('projects.clearSearch')}
                onClick={() => setSearchQuery('')}
                style={{
                  position: 'absolute',
                  right: '6px',
                  top: '50%',
                  transform: 'translateY(-50%)',
                  width: '20px',
                  height: '20px',
                  border: 'none',
                  borderRadius: '4px',
                  background: 'transparent',
                  color: '#94a3b8',
                  cursor: 'pointer',
                  display: 'inline-flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '12px',
                  padding: 0,
                }}
              >
                ✕
              </button>
            )}
          </div>

          {/* 分类过滤 Tabs (全部 / 已就绪) 与快捷新建/导入操作 */}
          <div
            style={{
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              gap: '8px',
              borderBottom: '1px solid #f1f5f9',
              paddingBottom: '6px',
              marginBottom: '6px',
              fontSize: '12px',
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', gap: '16px', minWidth: 0 }}>
              <button
                type="button"
                onClick={() => setCategoryFilter('all')}
                style={{
                  background: 'transparent',
                  border: 'none',
                  color: categoryFilter === 'all' ? '#2563eb' : '#64748b',
                  fontWeight: categoryFilter === 'all' ? 600 : 500,
                  cursor: 'pointer',
                  height: '28px',
                  padding: 0,
                  display: 'inline-flex',
                  alignItems: 'center',
                  position: 'relative',
                  whiteSpace: 'nowrap',
                }}
              >
                {t('projects.tabAll')} {projects.length}
                {categoryFilter === 'all' && (
                  <span style={{ position: 'absolute', bottom: '-7px', left: 0, right: 0, height: '2px', background: '#2563eb', borderRadius: '2px' }} />
                )}
              </button>
              <button
                type="button"
                onClick={() => setCategoryFilter('ready')}
                style={{
                  background: 'transparent',
                  border: 'none',
                  color: categoryFilter === 'ready' ? '#2563eb' : '#64748b',
                  fontWeight: categoryFilter === 'ready' ? 600 : 500,
                  cursor: 'pointer',
                  height: '28px',
                  padding: 0,
                  display: 'inline-flex',
                  alignItems: 'center',
                  position: 'relative',
                  whiteSpace: 'nowrap',
                }}
              >
                {t('projects.tabReady')} {projects.length}
                {categoryFilter === 'ready' && (
                  <span style={{ position: 'absolute', bottom: '-7px', left: 0, right: 0, height: '2px', background: '#2563eb', borderRadius: '2px' }} />
                )}
              </button>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '4px', flexShrink: 0 }}>
              <button
                type="button"
                className="btn btn-primary btn-sm project-list-create-btn"
                onClick={onCreate}
                aria-label={t('projects.newProject')}
                title={t('projects.newProject')}
              >
                <Icon name="plus" />
              </button>
              <IconButton
                icon="upload"
                label={t(importing ? 'projects.importing' : 'projects.importProject')}
                disabled={importDisabled}
                onClick={onImport}
              />
            </div>
          </div>
        </div>

        {/* 项目卡片列表滚动区 */}
        <div style={{ flex: 1, overflowY: 'auto', padding: '4px 12px 16px 12px' }}>
          {loading ? (
            <div style={{ textAlign: 'center', padding: '40px 0', color: '#94a3b8' }}>
              <div className="spinner" style={{ margin: '0 auto 10px auto' }}></div>
              {t('common.loading')}
            </div>
          ) : visibleProjects.length === 0 ? (
            <div style={{ textAlign: 'center', padding: '40px 10px', color: '#94a3b8', fontSize: '13px' }}>
              {t('projects.noMatchedProjects')}
            </div>
          ) : (
            visibleProjects.map(({ project, counts }, idx) => {
              const isSelected = selectedProjectId === project.id;
              const palette = COLOR_PALETTES[idx % COLOR_PALETTES.length];
              const { tasks: taskCount, plays: playCount } = counts;

              return (
                <div
                  key={project.id}
                  onClick={() => onSelect(project)}
                  style={{
                    display: 'flex',
                    alignItems: 'flex-start',
                    gap: '12px',
                    padding: '12px',
                    marginBottom: '8px',
                    borderRadius: '10px',
                    cursor: 'pointer',
                    border: isSelected ? '1px solid #bfdbfe' : '1px solid #f1f5f9',
                    background: isSelected ? '#f0f7ff' : '#ffffff',
                    boxShadow: isSelected ? '0 2px 6px rgba(37, 99, 235, 0.08)' : '0 1px 2px rgba(0,0,0,0.02)',
                    transition: 'all 0.15s ease',
                    position: 'relative',
                  }}
                >
                  {/* 选中高亮左边线指示 */}
                  {isSelected && (
                    <div
                      style={{
                        position: 'absolute',
                        left: 0,
                        top: '12px',
                        bottom: '12px',
                        width: '3px',
                        background: '#2563eb',
                        borderRadius: '0 2px 2px 0',
                      }}
                    />
                  )}

                  {/* 多彩微卡图标 (截图同款) */}
                  <div
                    style={{
                      width: '36px',
                      height: '36px',
                      borderRadius: '8px',
                      background: palette.bg,
                      color: palette.color,
                      border: `1px solid ${palette.border}`,
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      fontSize: '16px',
                      flexShrink: 0,
                      marginTop: '2px',
                    }}
                  >
                    📜
                  </div>

                  {/* 卡片信息 */}
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '4px' }}>
                      <div style={{ fontWeight: 600, fontSize: '13px', color: '#0f172a', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                        {project.name}
                      </div>
                      <span
                        style={{
                          fontSize: '10px',
                          fontWeight: 600,
                          padding: '1px 6px',
                          borderRadius: '4px',
                          background: '#ecfdf5',
                          color: '#059669',
                          flexShrink: 0,
                        }}
                      >
                        {t('projects.statusReady')}
                      </span>
                    </div>

                    {/* 进度条 (截图同款) */}
                    <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '6px' }}>
                      <div style={{ flex: 1, height: '4px', background: '#f1f5f9', borderRadius: '2px', overflow: 'hidden' }}>
                        <div
                          style={{
                            width: `${Math.min(100, Math.max(30, taskCount * 25))}%`,
                            height: '100%',
                            background: '#10b981',
                            borderRadius: '2px',
                          }}
                        />
                      </div>
                      <span style={{ fontSize: '11px', color: '#94a3b8' }}>{taskCount} {t('projects.tasksUnit')}</span>
                    </div>

                    <div style={{ fontSize: '11px', color: '#94a3b8' }}>
                      {playCount} Plays • {project.updated_at ? t('projects.updatedRecently') : t('projects.statusReady')}
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </div>
    </aside>
  );
}
