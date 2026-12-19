import { useEffect, useMemo, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type ProjectTaskFileEntry } from '../../services/api';
import type { ConfirmDialogProps } from '../common/ConfirmDialog';
import { useToast } from '../common/Toast';
import type { FileSwitchItem } from './FileSwitchBar';
import { DEFAULT_PROJECT_TASK_FILE_TEMPLATE, filterPinsUsedInTaskYaml } from './ProjectTaskFileEditor';
import { resolveProjectIncludeTaskPath } from './taskFilePaths';

interface ProjectTaskFilesOptions {
  projectId?: number;
  projectTaskFiles: ProjectTaskFileEntry[];
  loadProjectTaskFiles: (projectId: number) => Promise<ProjectTaskFileEntry[]>;
  inOverview: boolean;
  onOpenEditor: () => void;
  onPinsSaved: () => void;
  isYamlDirty: boolean;
  discardYamlDraft: () => void;
  requestConfirm: (options: Pick<ConfirmDialogProps, 'title' | 'message' | 'confirmLabel' | 'danger'>) => Promise<boolean>;
}

export function useProjectTaskFiles({
  projectId, projectTaskFiles, loadProjectTaskFiles, inOverview, onOpenEditor, onPinsSaved,
  isYamlDirty, discardYamlDraft, requestConfirm,
}: ProjectTaskFilesOptions) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const [activeProjectFile, setActiveProjectFile] = useState<string | null>(null);
  const [taskFileDraft, setTaskFileDraft] = useState('');
  const [taskFileSavedContent, setTaskFileSavedContent] = useState('');
  const [taskFileDraftPins, setTaskFileDraftPins] = useState<Record<string, string>>({});
  const [loadingTaskFile, setLoadingTaskFile] = useState(false);
  const [savingTaskFile, setSavingTaskFile] = useState(false);
  const [taskFileMode, setTaskFileMode] = useState<'visual' | 'yaml'>('visual');

  const isTaskFileDirty = activeProjectFile !== null && (
    taskFileDraft !== taskFileSavedContent || Object.keys(filterPinsUsedInTaskYaml(taskFileDraft, taskFileDraftPins)).length > 0
  );

  useEffect(() => {
    setActiveProjectFile(null);
    setTaskFileDraft('');
    setTaskFileSavedContent('');
    setTaskFileDraftPins({});
  }, [projectId]);

  const activateTaskFile = (path: string | null, content: string) => {
    if (path !== null && activeProjectFile === null && isYamlDirty) discardYamlDraft();
    setActiveProjectFile(path);
    setTaskFileSavedContent(content);
    setTaskFileDraft(content);
    setTaskFileDraftPins({});
  };

  const updateTaskFileDraft = (nextContent: string, nextPins?: Record<string, string>) => {
    setTaskFileDraft(nextContent);
    if (nextPins !== undefined) {
      setTaskFileDraftPins(nextPins);
    }
  };

  const discardTaskFileDraft = () => {
    setTaskFileDraft(taskFileSavedContent);
    setTaskFileDraftPins({});
  };

  const openFromOverview = () => {
    if (!inOverview) return;
    onOpenEditor();
    setTaskFileMode('visual');
  };

  const openProjectTaskFile = async (relPath: string) => {
    if (projectId === undefined) return;
    setLoadingTaskFile(true);
    try {
      const content = await api.projects.readTaskFile(projectId, relPath);
      activateTaskFile(relPath, content);
      openFromOverview();
    } catch (error) {
      showToast(t('projects.taskFileLoadFailed', { error: String(error) }), 'error');
    } finally {
      setLoadingTaskFile(false);
    }
  };

  const confirmDiscardActiveFileIfDirty = async (): Promise<boolean> => {
    const editingPlaybook = activeProjectFile === null;
    if (!(editingPlaybook ? isYamlDirty : isTaskFileDirty)) return true;
    return requestConfirm({
      title: t('fileSwitch.unsavedSwitchTitle'),
      message: t('fileSwitch.unsavedSwitchMessage'),
      confirmLabel: t('fileSwitch.discardAndSwitch'),
      danger: true,
    });
  };

  const createTaskFile = async (id: number, path: string) => {
    await api.projects.saveTaskFile(id, path, DEFAULT_PROJECT_TASK_FILE_TEMPLATE, true);
    await loadProjectTaskFiles(id);
    activateTaskFile(path, DEFAULT_PROJECT_TASK_FILE_TEMPLATE);
    showToast(t('projects.taskFileCreated', { path }), 'success');
  };

  const confirmCreateMissingTaskFile = async (id: number, path: string, openEditor: boolean) => {
    const confirmed = await requestConfirm({
      title: t('fileSwitch.createMissingTitle'),
      message: t('fileSwitch.createMissingMessage', { path }),
      confirmLabel: t('fileSwitch.createAndOpen'),
    });
    if (!confirmed) return;
    try {
      await createTaskFile(id, path);
      if (openEditor) openFromOverview();
    } catch (error) {
      showToast(t('projects.taskFileSaveFailed', { error: String(error) }), 'error');
    }
  };

  const openMainPlaybook = async () => {
    if (activeProjectFile === null) return true;
    if (!await confirmDiscardActiveFileIfDirty()) return false;
    activateTaskFile(null, '');
    return true;
  };

  const handleSelectProjectFileItem = async (item: FileSwitchItem) => {
    if (projectId === undefined) return;
    const currentId = activeProjectFile ?? '__playbook__';
    if (item.id === currentId && !item.missing) return;

    if (item.id === '__playbook__') {
      await openMainPlaybook();
      return;
    }

    if (!(await confirmDiscardActiveFileIfDirty())) return;

    if (item.missing) {
      await confirmCreateMissingTaskFile(projectId, item.path, false);
      return;
    }

    await openProjectTaskFile(item.path);
  };

  const handleCreateProjectTaskFile = async (relPath: string) => {
    if (projectId === undefined) return;
    if (!(await confirmDiscardActiveFileIfDirty())) return;
    await createTaskFile(projectId, relPath);
    openFromOverview();
  };

  const handleRenameProjectTaskFile = async (item: FileSwitchItem, newPath: string) => {
    if (projectId === undefined) return;
    await api.projects.renameTaskFile(projectId, item.path, newPath);
    await loadProjectTaskFiles(projectId);
    if (activeProjectFile === item.path) {
      setActiveProjectFile(newPath);
    }
    showToast(t('projects.taskFileRenamed', { path: newPath }), 'success');
  };

  const handleDeleteProjectTaskFile = async (item: FileSwitchItem) => {
    if (projectId === undefined) return;
    await api.projects.deleteTaskFile(projectId, item.path);
    await loadProjectTaskFiles(projectId);
    if (activeProjectFile === item.path) {
      activateTaskFile(null, '');
    }
    showToast(t('projects.taskFileDeleted', { path: item.path }), 'info');
  };

  const handleSaveProjectTaskFile = async (content: string, explicitPins?: Record<string, string>): Promise<boolean> => {
    if (projectId === undefined || activeProjectFile === null) return false;
    setSavingTaskFile(true);
    try {
      await api.projects.validateDraft('tasks', content);
      const pinsToSave = filterPinsUsedInTaskYaml(content, explicitPins ?? taskFileDraftPins);
      if (Object.keys(pinsToSave).length > 0) {
        await api.projects.saveTaskFileWithPluginPins(projectId, activeProjectFile, content, false, pinsToSave);
        onPinsSaved();
      } else {
        await api.projects.saveTaskFile(projectId, activeProjectFile, content, false);
      }
      setTaskFileSavedContent(content);
      setTaskFileDraft(content);
      setTaskFileDraftPins({});
      await loadProjectTaskFiles(projectId);
      showToast(t('projects.taskFileSaved', { path: activeProjectFile }), 'success');
      return true;
    } catch (error) {
      showToast(t('projects.taskFileSaveFailed', { error: String(error) }), 'error');
      return false;
    } finally {
      setSavingTaskFile(false);
    }
  };

  const handleJumpProjectIncludeTask = async (currentFile: string | null, rawIncludeFile: string) => {
    if (projectId === undefined) return;
    const resolved = resolveProjectIncludeTaskPath(currentFile, rawIncludeFile);
    if (!resolved) {
      showToast(t('projects.includePathInvalid'), 'warning');
      return;
    }
    if (resolved === activeProjectFile) return;

    if (!(await confirmDiscardActiveFileIfDirty())) return;

    const existing = projectTaskFiles.find((entry) => entry.path === resolved);
    if (existing?.exists) {
      await openProjectTaskFile(resolved);
      return;
    }

    await confirmCreateMissingTaskFile(projectId, resolved, true);
  };

  const projectFileSwitchItems: FileSwitchItem[] = useMemo(() => {
    const mainItem: FileSwitchItem = {
      id: '__playbook__',
      label: t('projects.mainPlaybookChip'),
      path: 'playbook.yml',
      isEntry: true,
      dirty: isYamlDirty,
      canRename: false,
      canDelete: false,
    };
    const tasksDirItems = projectTaskFiles
      .filter((entry) => entry.source === 'tasks_dir')
      .sort((a, b) => a.path.localeCompare(b.path));
    const referencedItems = projectTaskFiles
      .filter((entry) => entry.source !== 'tasks_dir')
      .sort((a, b) => a.path.localeCompare(b.path));
    const mapped = [...tasksDirItems, ...referencedItems].map((entry): FileSwitchItem => ({
      id: entry.path,
      label: entry.path,
      path: entry.path,
      isEntry: false,
      dirty: activeProjectFile === entry.path && isTaskFileDirty,
      missing: !entry.exists,
      referenced: entry.source === 'referenced',
      canRename: entry.exists,
      canDelete: entry.exists,
    }));
    if (activeProjectFile !== null && !mapped.some(item => item.id === activeProjectFile)) {
      mapped.push({ id: activeProjectFile, label: activeProjectFile, path: activeProjectFile, dirty: isTaskFileDirty });
    }
    return [mainItem, ...mapped];
  }, [projectTaskFiles, isYamlDirty, activeProjectFile, isTaskFileDirty, t]);

  return {
    activeProjectFile, isTaskFileDirty, taskFileDraft, taskFileSavedContent, taskFileDraftPins,
    setTaskFileDraft: updateTaskFileDraft, discardTaskFileDraft,
    loadingTaskFile, savingTaskFile, taskFileMode, setTaskFileMode, projectFileSwitchItems,
    openMainPlaybook, handleSelectProjectFileItem, handleCreateProjectTaskFile, handleRenameProjectTaskFile,
    handleDeleteProjectTaskFile, handleSaveProjectTaskFile, handleJumpProjectIncludeTask,
  };
}
