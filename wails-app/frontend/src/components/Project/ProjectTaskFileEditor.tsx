import React, { useMemo, useState } from 'react';
import { useI18n } from '../../i18n';
import type { ProjectTaskFileEntry } from '../../services/api';
import { useToast } from '../common/Toast';
import { visualYamlError, pinsUsedInTasks, dumpTasksYaml, parseTasksYaml, readBlockTasks } from './playbookParser';
import { getPluginByType, previewTaskArguments, type PluginDefinition, type TaskItem } from './pluginSchema';
import { isDynamicTemplatePath } from './taskFilePaths';
import { TaskDrawer } from './TaskDrawer';
import { ProjectEditorToolbar, type ProjectEditorMode } from './ProjectEditorToolbar';
import { reorderTasks, TaskConditionButton, TaskDragHandle, TaskRowActions, useTaskRowOrder } from './TaskRowControls';

export const DEFAULT_PROJECT_TASK_FILE_TEMPLATE = `- name: 示例任务步骤
  type: debug
  args:
    msg: Hello from included tasks
`;

interface ProjectTaskFileEditorProps {
  filePath: string;
  fileControls?: React.ReactNode;
  entry?: ProjectTaskFileEntry;
  content: string;
  savedContent: string;
  draftPins?: Record<string, string>;
  mode: ProjectEditorMode;
  onModeChange: (mode: ProjectEditorMode) => void;
  onDraftChange: (nextContent: string, nextPins?: Record<string, string>) => void;
  onSave: (content: string, pins?: Record<string, string>) => Promise<boolean>;
  onDiscard: () => void;
  onJumpIncludeTask: (includeFile: string) => void;
  projectPlugins: PluginDefinition[];
  pluginVersions: Record<string, PluginDefinition[]>;
  saving: boolean;
  loading: boolean;
}

/**
 * 提取任务及 block/rescue/always 内的静态 include_tasks 引用路径
 */
export function extractIncludeTaskPaths(task: TaskItem): string[] {
  const paths: string[] = [];
  if (task.type === 'include_tasks' && !isDynamicTemplatePath(task.action_args?.file)) {
    paths.push(String(task.action_args.file).trim());
  }
  if (task.rawTask?.block !== undefined) {
    try {
      const sections = readBlockTasks(task);
      for (const list of [sections.block, sections.rescue, sections.always]) {
        if (!list) continue;
        for (const child of list) {
          paths.push(...extractIncludeTaskPaths(child));
        }
      }
    } catch {
      // 忽略无效块解析错误
    }
  }
  return Array.from(new Set(paths));
}

export { pinsUsedInTasks, filterPinsUsedInTaskYaml } from './playbookParser';

/**
 * 项目级任务文件独立编辑器（支持可视化任务编排与 YAML 源码双模式）
 */
export function ProjectTaskFileEditor({
  filePath,
  fileControls,
  entry,
  content,
  savedContent,
  draftPins = {},
  mode,
  onModeChange,
  onDraftChange,
  onSave,
  onDiscard,
  onJumpIncludeTask,
  projectPlugins,
  pluginVersions,
  saving,
  loading,
}: ProjectTaskFileEditorProps) {
  const { t } = useI18n();
  const { showToast } = useToast();

  const [isDrawerOpen, setIsDrawerOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<TaskItem | null>(null);

  const parsed = useMemo(() => {
    try {
      const list = parseTasksYaml(content);
      return { tasks: list, valid: true, error: '' };
    } catch (error) {
      return {
        tasks: [] as TaskItem[],
        valid: false,
        error: error instanceof Error ? error.message : String(error),
      };
    }
  }, [content]);

  const visualError = useMemo(() => visualYamlError(content), [content]);
  const canEditVisually = parsed.valid && !visualError;
  const effectivePins = useMemo(
    () => (parsed.valid ? pinsUsedInTasks(parsed.tasks, draftPins) : draftPins),
    [parsed, draftPins],
  );

  const dirty = content !== savedContent || Object.keys(effectivePins).length > 0;

  const handleToggleMode = (nextMode: ProjectEditorMode) => {
    if (nextMode === 'visual' && !canEditVisually) {
      showToast(visualError || t('projects.taskFileYamlInvalidSwitch'), 'warning');
      return;
    }
    onModeChange(nextMode);
  };

  const applyVisualTasks = (nextTasks: TaskItem[], nextPinCandidates?: Record<string, string>) => {
    const filteredPins = pinsUsedInTasks(nextTasks, nextPinCandidates ?? draftPins);
    onDraftChange(dumpTasksYaml(nextTasks), filteredPins);
  };

  const handleSaveDrawerTask = (task: TaskItem, pins: Record<string, string> = {}) => {
    const nextTasks = editingTask
      ? parsed.tasks.map((item) => (item.id === editingTask.id ? task : item))
      : [...parsed.tasks, task];
    applyVisualTasks(nextTasks, { ...draftPins, ...pins });
    setIsDrawerOpen(false);
    setEditingTask(null);
    showToast(t('projects.taskFileDraftUpdated'), 'info');
  };

  const handleMoveTask = (from: number, to: number) => {
    const next = reorderTasks(parsed.tasks, from, to);
    if (next !== parsed.tasks) applyVisualTasks(next);
  };
  const taskOrder = useTaskRowOrder(`${filePath}:${mode}`, handleMoveTask);

  const handleDeleteTask = (index: number) => {
    const next = parsed.tasks.filter((_, i) => i !== index);
    applyVisualTasks(next);
  };

  const locationLabel = entry?.location && entry.location !== 'none'
    ? t(`projects.taskFileLocation.${entry.location}`)
    : null;

  if (loading) {
    return (
      <div className="card" style={{ padding: '40px', textAlign: 'center', color: '#64748b' }}>
        {t('common.loading')}
      </div>
    );
  }

  return (
    <div className="card project-file-editor">
      <ProjectEditorToolbar title={filePath} fileControls={fileControls} badge={locationLabel} mode={canEditVisually ? mode : 'yaml'}
        onModeChange={handleToggleMode} dirty={dirty} valid={parsed.valid} busy={saving}
        onDiscard={onDiscard} onSave={() => void onSave(content, effectivePins)}>
        <button type="button" className="btn btn-secondary btn-sm" disabled={saving}
          onClick={() => onDraftChange(DEFAULT_PROJECT_TASK_FILE_TEMPLATE, {})}>📋 {t('roles.fillExample')}</button>
        {mode === 'visual' && canEditVisually && (
          <button type="button" className="btn btn-primary btn-sm" disabled={saving}
            onClick={() => { setEditingTask(null); setIsDrawerOpen(true); }}>➕ {t('projects.addTaskStep')}</button>
        )}
      </ProjectEditorToolbar>

      {visualError && <p role="alert">{visualError}</p>}
      {!parsed.valid && (
        <div
          style={{
            padding: '10px 20px',
            background: '#fef2f2',
            borderBottom: '1px solid #fee2e2',
            color: '#991b1b',
            fontSize: '12px',
          }}
        >
          ❌ <strong>{t('projects.yamlError')}:</strong> {parsed.error}
        </div>
      )}

      {mode === 'visual' && canEditVisually ? (
        parsed.tasks.length > 0 ? (
          <div style={{ overflowX: 'auto' }}>
            <table className="table" style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px', margin: 0 }}>
              <thead>
                <tr style={{ background: '#f8fafc', borderBottom: '1px solid #e2e8f0', color: '#475569' }}>
                  <th style={{ width: '60px', textAlign: 'center', padding: '10px 8px' }}>{t('projects.colOrder')}</th>
                  <th style={{ width: '40px', textAlign: 'center', padding: '10px 8px' }}>{t('projects.colIndex')}</th>
                  <th style={{ width: '220px', textAlign: 'left', padding: '10px 14px' }}>{t('projects.colName')}</th>
                  <th style={{ width: '150px', textAlign: 'left', padding: '10px 14px' }}>{t('projects.colType')}</th>
                  <th style={{ textAlign: 'left', padding: '10px 14px' }}>{t('projects.colParams')}</th>
                  <th style={{ width: '160px', textAlign: 'center', padding: '10px 14px' }}>{t('projects.colActions')}</th>
                </tr>
              </thead>
              <tbody>
                {parsed.tasks.map((task, index) => {
                  const pluginDef = getPluginByType(task.type)
                    ?? projectPlugins.find((p) => p.type === task.type)
                    ?? pluginVersions[task.type]?.find((p) => p.sha256 === effectivePins[task.type]);
                  const summary = previewTaskArguments(task, pluginDef) || t('projects.noParams');
                  const includeTargets = extractIncludeTaskPaths(task);
                  return (
                    <tr key={task.id || index} {...taskOrder.row(index)}
                      style={{ borderBottom: '1px solid #f1f5f9', background: '#ffffff' }}>
                      <td style={{ textAlign: 'center', padding: '10px 4px' }}>
                        <TaskDragHandle order={taskOrder} index={index} disabled={saving || parsed.tasks.length < 2} />
                      </td>
                      <td style={{ textAlign: 'center', padding: '10px 8px', color: '#64748b', fontWeight: 600 }}>{index + 1}</td>
                      <td style={{ padding: '10px 14px', fontWeight: 600, color: '#0f172a' }}>{task.name || '-'}</td>
                      <td style={{ padding: '10px 14px' }}>
                        <span
                          style={{
                            display: 'inline-flex',
                            alignItems: 'center',
                            gap: '5px',
                            padding: '3px 8px',
                            borderRadius: '6px',
                            background: '#f8fafc',
                            border: '1px solid #e2e8f0',
                            fontSize: '12px',
                          }}
                        >
                          <span>{pluginDef?.icon || '🔧'}</span>
                          <span>{pluginDef?.name || task.type}</span>
                        </span>
                      </td>
                      <td style={{ padding: '10px 14px' }}>
                        <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                          <div
                            style={{
                              fontFamily: "'JetBrains Mono', monospace",
                              fontSize: '11px',
                              color: '#475569',
                              maxWidth: '420px',
                              whiteSpace: 'nowrap',
                              overflow: 'hidden',
                              textOverflow: 'ellipsis',
                              background: '#f8fafc',
                              padding: '4px 8px',
                              borderRadius: '4px',
                            }}
                            title={summary}
                          >
                            {summary}
                          </div>
                          {task.when && <TaskConditionButton condition={task.when} disabled={saving}
                            onEdit={() => { setEditingTask(task); setIsDrawerOpen(true); }} />}
                          {includeTargets.length > 0 && (
                            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px' }}>
                              {includeTargets.map((targetPath) => (
                                <button
                                  key={targetPath}
                                  type="button"
                                  className="role-file-link"
                                  style={{ fontSize: '12px' }}
                                  onClick={() => onJumpIncludeTask(targetPath)}
                                  title={t('projects.openIncludeFileHint', { path: targetPath })}
                                >
                                  ↪ {targetPath}
                                </button>
                              ))}
                            </div>
                          )}
                        </div>
                      </td>
                      <td style={{ textAlign: 'center', padding: '10px 14px' }}>
                        <TaskRowActions index={index} count={parsed.tasks.length} disabled={saving}
                          onMove={handleMoveTask} onDelete={() => handleDeleteTask(index)}
                          onEdit={() => { setEditingTask(task); setIsDrawerOpen(true); }} />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <div style={{ padding: '44px 20px', textAlign: 'center', color: '#64748b' }}>
            <div style={{ fontSize: '28px', marginBottom: '8px' }}>📋</div>
            <div style={{ fontSize: '14px', fontWeight: 600, color: '#1e293b', marginBottom: '4px' }}>
              {t('projects.taskFileEmpty')}
            </div>
            <div style={{ fontSize: '12px', color: '#94a3b8', marginBottom: '16px' }}>
              {t('projects.taskFileEmptyDesc')}
            </div>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              onClick={() => {
                setEditingTask(null);
                setIsDrawerOpen(true);
              }}
            >
              {t('projects.addFirstTask')}
            </button>
          </div>
        )
      ) : (
        <div style={{ padding: '16px', background: '#f8fafc' }}>
          <textarea
            className="form-input project-yaml-editor"
            aria-label={t('roles.modeYaml')}
            value={content}
            readOnly={saving}
            onChange={event => {
              if (mode !== 'yaml') onModeChange('yaml');
              onDraftChange(event.target.value);
            }}
            rows={18}
            placeholder={DEFAULT_PROJECT_TASK_FILE_TEMPLATE}
            style={{
              width: '100%',
              fontFamily: "'JetBrains Mono', Menlo, Consolas, monospace",
              fontSize: '13px',
              lineHeight: '1.6',
              background: '#1e293b',
              color: '#f8fafc',
              padding: '16px',
              borderRadius: '8px',
              border: parsed.valid ? '1px solid #334155' : '1px solid #ef4444',
              outline: 'none',
              resize: 'vertical',
            }}
          />
          <div style={{ display: 'flex', justifyContent: 'space-between', marginTop: '8px', fontSize: '12px', color: '#64748b' }}>
            <span>{t('projects.taskFileYamlSupport')}</span>
            <span>{t('projects.yamlLines', { lines: content.split('\n').length, tasks: parsed.tasks.length })}</span>
          </div>
        </div>
      )}

      <TaskDrawer
        isOpen={isDrawerOpen}
        externalPlugins={projectPlugins}
        pluginVersions={pluginVersions}
        initialPins={effectivePins}
        task={editingTask}
        onClose={() => {
          setIsDrawerOpen(false);
          setEditingTask(null);
        }}
        onSave={handleSaveDrawerTask}
      />
    </div>
  );
}
