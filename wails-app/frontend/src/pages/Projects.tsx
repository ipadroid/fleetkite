import { useCollapsedPanel } from '../components/Layout/PanelToggle';
import { Icon, IconButton } from '../components/common/ActionIcon';
import { useConfirmation } from '../components/common/useConfirmation';
import { nextSelectedProjectIdAfterDelete, removeDeletedProject, type ProjectCategoryFilter } from './projectList';
import React, { useState, useEffect, useMemo, useRef } from 'react';
import { useI18n } from '../i18n';
import { api, Project, Role, type ProjectTaskFileEntry } from '../services/api';
import { useToast } from '../components/common/Toast';
import { KeyValueEditor } from '../components/common/KeyValueEditor';
import { TaskDrawer } from '../components/Project/TaskDrawer';
import { ProjectEditorToolbar, type ProjectEditorMode } from '../components/Project/ProjectEditorToolbar';
import { reorderTasks, TaskConditionButton, TaskDragHandle, TaskRowActions, useTaskRowOrder } from '../components/Project/TaskRowControls';
import { FileSwitchBar } from '../components/Project/FileSwitchBar';
import {
  ProjectTaskFileEditor,
  extractIncludeTaskPaths,
} from '../components/Project/ProjectTaskFileEditor';
import { useProjectTaskFiles } from '../components/Project/useProjectTaskFiles';
import { useProjectPlaybook } from '../components/Project/useProjectPlaybook';
import { useProjectPluginCatalogue } from '../components/Project/useProjectPluginCatalogue';
import { ProjectEditConflictDialog } from '../components/Project/ProjectEditConflictDialog';
import { ProjectCheckDialog } from '../components/Project/ProjectCheckDialog';
import { ProjectAutomationDialog } from '../components/Project/ProjectAutomationDialog';
import { ProjectBundlePanel } from '../components/Project/ProjectBundlePanel';
import { ProjectSidePanel } from '../components/Project/ProjectSidePanel';
import { ProjectTargetsOverview } from '../components/Project/ProjectTargetsOverview';
import { ProjectVariablesPanel } from '../components/Project/ProjectVariablesPanel';
import { useProjectActivity, usePlaybookCheck, checkBadge } from '../components/Project/useProjectActivity';
import { ProjectList, ProjectRunStatus } from '../components/Project/ProjectList';
import { ProjectRunDialog } from '../components/Project/ProjectRunDialog';
import { ProjectExecutionOverview } from '../components/Project/ProjectExecutionOverview';
import { ProjectTargetPicker } from '../components/Project/ProjectTargetPicker';
import type { RoleDestination } from './Roles';
import type { TerminalHost } from './TerminalWorkspace';
import { TaskItem, getPluginByType, previewTaskArguments, taskControlLabels } from '../components/Project/pluginSchema';
import {
  getPlaybookCounts,
  type ParsedPlaybook,
  validatePlaybookYaml,
  editablePlays,
} from '../components/Project/playbookParser';
import '../App.css';

interface ProjectsProps {
  onNavigate?: (page: string) => void;
  onDraftChange?: (dirty: boolean, projectId?: number) => void;
  onOpenProjectRoles?: (destination: RoleDestination) => void;
  onOpenTerminal?: (host: TerminalHost) => void;
  onOpenSchedules?: (projectId: number, openCreate: boolean) => void;
  projectDestination?: { id: number; nonce: number };
}

const DEFAULT_PLAYBOOK_TEMPLATE = `plays:
  - name: 基础系统巡检
    hosts: all
    tasks:
      - name: 采集系统事实
        type: setup
      - name: 查看系统架构
        type: shell
        changed_when: 'false'
        args:
          command: uname -m
`;

export function Projects({ onNavigate, onDraftChange, onOpenProjectRoles, onOpenTerminal, onOpenSchedules, projectDestination }: ProjectsProps) {
  const [listCollapsed, toggleList] = useCollapsedPanel('projectList');
  const { t, language } = useI18n();
  const { showToast } = useToast();
  const [projects, setProjects] = useState<Project[]>([]);
  const [loading, setLoading] = useState(true);

  // 搜索与分类过滤
  const [searchQuery, setSearchQuery] = useState('');
  const [categoryFilter, setCategoryFilter] = useState<ProjectCategoryFilter>('all');

  // 当前选中的项目
  const [selectedProjectId, setSelectedProjectId] = useState<number | null>(null);
  const [exportProject, setExportProject] = useState<Project | null>(null);
  const [exportPasswords, setExportPasswords] = useState(false);
  const [exportExternalTransfers, setExportExternalTransfers] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [importing, setImporting] = useState(false);
  const [projectToDelete, setProjectToDelete] = useState<Project | null>(null);
  const [deletingProject, setDeletingProject] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const deleteInProgress = useRef(false);

  const [detailTab, setDetailTab] = useState<'overview' | 'tasks'>('overview');
  const [playbookMode, setPlaybookMode] = useState<ProjectEditorMode>('visual');

  // 新建/编辑项目模态框
  const [showEditor, setShowEditor] = useState(false);
  const [editingProject, setEditingProject] = useState<Project | null>(null);
  const [formName, setFormName] = useState('');
  const [formConfig, setFormConfig] = useState('');

  const [runRequest, setRunRequest] = useState<{ project: Project; checkMode: boolean } | null>(null);
  const [automationProject, setAutomationProject] = useState<Project>();
  const [createSchedule, setCreateSchedule] = useState(false);
  const openSchedule = (project: Project) => {
    setMoreActionsOpen(false);
    setCreateSchedule(true);
    setAutomationProject(project);
  };

  const [submittedExecution, setSubmittedExecution] = useState<{ projectId: number; id: number }>();
  const [moreActionsOpen, setMoreActionsOpen] = useState(false);
  const [checkProject, setCheckProject] = useState<Project>();
  const [projectInformationOpen, setProjectInformationOpen] = useState(false);
  const moreActionsRef = useRef<HTMLDivElement>(null);
  const moreActionsBtnRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    setMoreActionsOpen(false);
    setProjectInformationOpen(false);
  }, [selectedProjectId]);

  useEffect(() => {
    if (!moreActionsOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!moreActionsRef.current?.contains(event.target as Node)) {
        setMoreActionsOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setMoreActionsOpen(false);
        moreActionsBtnRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [moreActionsOpen]);

  const [creatingBundleGroup, setCreatingBundleGroup] = useState(false);

  useEffect(() => {
    loadRoles();
  }, []);

  useEffect(() => {
    void loadProjects(projectDestination?.id);
  }, [projectDestination?.nonce]);

  const loadProjects = async (preferProjectId?: number) => {
    setLoading(true);
    try {
      const list = await api.projects.list();
      setProjects(list || []);
      setSelectedProjectId(previous => {
        if (preferProjectId && list?.some(project => project.id === preferProjectId)) return preferProjectId;
        return list?.some(project => project.id === previous) ? previous : list?.[0]?.id ?? null;
      });
    } catch (err: any) {
      showToast('加载项目失败: ' + (err?.message || err), 'error');
    } finally {
      setLoading(false);
    }
  };

  const loadRoles = async () => {
    try {
      const list = await api.roles.list();
      setAvailableRoles(list || []);
    } catch (err: any) {
      console.warn('Failed to load roles:', err);
    }
  };

  // 项目级任务文件列表与独立编辑状态（activeProjectFile === null 表示主剧本）
  const [projectTaskFiles, setProjectTaskFiles] = useState<ProjectTaskFileEntry[]>([]);
  const { requestConfirm, confirmation } = useConfirmation();

  // 角色库加载与绑定状态
  const [availableRoles, setAvailableRoles] = useState<Role[]>([]);
  const [roleResult, setRoleResult] = useState<{
    projectId: number;
    roles?: Record<string, string>;
    error?: boolean;
  } | null>(null);
  const [selectedRoleToAdd, setSelectedRoleToAdd] = useState('');
  const [customRoleInput, setCustomRoleInput] = useState('');

  // 组变量与全局变量编辑面板状态
  const [editingGroupForVars, setEditingGroupForVars] = useState<string | null>(null);
  const [variablesOpen, setVariablesOpen] = useState(false);
  const [showAllVars, setShowAllVars] = useState(false);

  // 任务抽屉与编辑状态
  const [isDrawerOpen, setIsDrawerOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<TaskItem | null>(null);

  // 受控清单分组新增状态
  const [showAddGroup, setShowAddGroup] = useState(false);
  const [editingInventoryGroup, setEditingInventoryGroup] = useState<string | null>(null);
  const [newGroupName, setNewGroupName] = useState('');
  const [newGroupHosts, setNewGroupHosts] = useState('');

  useEffect(() => {
    if (!projectToDelete) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !deletingProject && !deleteInProgress.current) {
        setDeleteError('');
        setProjectToDelete(null);
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [projectToDelete, deletingProject]);

  // 当前选中的项目对象
  const currentSelectedProject = useMemo(() => {
    return projects.find((p) => p.id === selectedProjectId) || projects[0] || null;
  }, [projects, selectedProjectId]);

  const roleProjectId = currentSelectedProject?.id;
  const { refresh: refreshPlugins, plugins: projectPlugins, versions: pluginVersions, missing: missingPlugins } =
    useProjectPluginCatalogue(roleProjectId, isDrawerOpen, currentSelectedProject?.config);
  useEffect(() => {
    setShowAddGroup(false);
    setShowAllVars(false);
    setVariablesOpen(false);
    setEditingGroupForVars(null);
    setProjectTaskFiles([]);
  }, [roleProjectId]);

  const loadProjectTaskFiles = async (projectId: number): Promise<ProjectTaskFileEntry[]> => {
    try {
      const files = await api.projects.listTaskFiles(projectId);
      setProjectTaskFiles(files);
      return files;
    } catch {
      setProjectTaskFiles([]);
      return [];
    }
  };

  useEffect(() => {
    if (roleProjectId === undefined) return;
    let active = true;
    api.projects.listProjectRoles(roleProjectId).then(roles => {
      if (active) setRoleResult({ projectId: roleProjectId, roles });
    }).catch(() => {
      if (active) setRoleResult({ projectId: roleProjectId, error: true });
    });
    api.projects.listTaskFiles(roleProjectId).then(files => {
      if (active) setProjectTaskFiles(files);
    }).catch(() => {
      if (active) setProjectTaskFiles([]);
    });
    return () => { active = false; };
  }, [roleProjectId]);

  const projectRoleResult = roleResult?.projectId === roleProjectId ? roleResult : null;
  const projectRoles = projectRoleResult?.roles;
  const assignableRoles = [
    ...Object.entries(projectRoles ?? {}),
    ...(currentSelectedProject?.bundle_directory ? [] : availableRoles
      .filter(role => !Object.prototype.hasOwnProperty.call(projectRoles ?? {}, role.name))
      .map(role => [role.name, role.tasks_path || role.name])),
  ];

  const {
    yamlDraft, yamlValidation, isYamlDirty, isSavingYaml, handleYamlChange, handleSaveYamlInline,
    checkYamlDraft, formatYamlDraft, discardYamlDraft, draftPins,
    playbookData, playIndex, selectPlay, updatePlaybookDraft, previewResult, targetPreview, previewPlaybookData, refreshTargetPreview,
    editConflict: playbookConflict, reloadEditConflict: reloadPlaybookConflict,
    overwriteEditConflict: overwritePlaybookConflict, dismissEditConflict: dismissPlaybookConflict,
  } = useProjectPlaybook({
    project: currentSelectedProject,
    previewDraft: detailTab === 'tasks' && playbookMode === 'visual',
    requestConfirm,
    onSaved: (projectId, config) => {
      refreshPlugins();
      setProjects(previous => previous.map(project => project.id === projectId ? { ...project, config } : project));
      void loadProjectTaskFiles(projectId);
    },
  });

  const {
    activeProjectFile, isTaskFileDirty, taskFileDraft, taskFileSavedContent, taskFileDraftPins,
    setTaskFileDraft, discardTaskFileDraft,
    loadingTaskFile, savingTaskFile, taskFileMode, setTaskFileMode, projectFileSwitchItems,
    openMainPlaybook, handleSelectProjectFileItem, handleCreateProjectTaskFile, handleRenameProjectTaskFile,
    handleDeleteProjectTaskFile, handleSaveProjectTaskFile, handleJumpProjectIncludeTask,
    editConflict: taskFileConflict, reloadEditConflict: reloadTaskFileConflict,
    overwriteEditConflict: overwriteTaskFileConflict, dismissEditConflict: dismissTaskFileConflict,
  } = useProjectTaskFiles({
    projectId: currentSelectedProject?.id,
    projectTaskFiles,
    loadProjectTaskFiles,
    inOverview: detailTab === 'overview',
    onOpenEditor: () => setDetailTab('tasks'),
    onPinsSaved: refreshPlugins,
    isYamlDirty,
    discardYamlDraft,
    requestConfirm,
  });

  const hasAnyProjectDraft = isYamlDirty || isTaskFileDirty;
  const [copying, setCopying] = useState(false);
  const { activity, refresh: refreshActivity } = useProjectActivity(projects, submittedExecution?.id);
  const preflight = usePlaybookCheck(currentSelectedProject, projectTaskFiles, hasAnyProjectDraft);
  const [checkStatus, checkLabel] = checkBadge(preflight.report, hasAnyProjectDraft, language === 'en');
  const openCheck = () => {
    setMoreActionsOpen(false);
    if (!currentSelectedProject) return;
    if (hasAnyProjectDraft) {
      showToast(language === 'zh' ? '请先保存草稿再体检。' : 'Save your drafts before running preflight.', 'warning');
      return;
    }
    preflight.refresh();
    setCheckProject(currentSelectedProject);
  };

  const pinProject = async (project: Project, pinned: boolean) => {
    try {
      await api.projects.setPinned(project.id, pinned);
      refreshActivity();
    } catch (err) { showToast(String(err), 'error'); }
  };

  // A large bundle may finish copying after the user has switched or started editing.
  const copySelection = useRef(0);
  useEffect(() => { copySelection.current++; }, [roleProjectId, hasAnyProjectDraft, isDrawerOpen, showEditor]);

  const copyProject = async (project: Project) => {
    if (copying) return;
    if (hasAnyProjectDraft) {
      showToast(language === 'zh' ? '请先保存草稿再复制项目。' : 'Save your drafts before duplicating a project.', 'warning');
      return;
    }
    const originalSelection = copySelection.current;
    setCopying(true);
    try {
      const id = await api.projects.duplicate(project.id, language === 'en');
      const copy = await api.projects.get(id);
      if (!copy) throw new Error(language === 'zh' ? '无法读取项目副本' : 'Cannot load project copy');
      setProjects(previous => [copy, ...previous.filter(p => p.id !== id)]);
      if (originalSelection === copySelection.current) {
        setCategoryFilter('all');
        setSearchQuery('');
        setSelectedProjectId(id);
        setPlaybookMode('visual');
        setDetailTab('tasks');
      }
      showToast(language === 'zh' ? '已创建 ' + copy.name : 'Created ' + copy.name, 'success');
    } catch (err) { showToast(String(err), 'error'); }
    finally { setCopying(false); }
  };


  useEffect(() => {
    onDraftChange?.(hasAnyProjectDraft, roleProjectId);
    return () => onDraftChange?.(false);
  }, [hasAnyProjectDraft, onDraftChange, roleProjectId]);

  const openAssetTerminal = async (assetId: number) => {
    if (!onOpenTerminal) return;
    try {
      onOpenTerminal(await api.inventory.getHost(assetId));
    } catch (error) {
      showToast(t('terminal.startFailed', { error: String(error) }), 'error');
    }
  };

  const activePlaybookMode = yamlValidation.valid && !playbookData.visualError ? playbookMode : 'yaml';

  const openMainYaml = async () => {
    if (isSavingYaml || savingTaskFile || loadingTaskFile || !await openMainPlaybook()) return;
    setPlaybookMode('yaml');
    setDetailTab('tasks');
  };

  const handleSaveDrawerTask = async (task: TaskItem, pins: Record<string, string>) => {
    const tasks = editingTask
      ? playbookData.tasks.map(item => item.id === editingTask.id ? task : item)
      : [...playbookData.tasks, task];
    if (!await updatePlaybookDraft({ ...playbookData, tasks }, { pins })) return;
    setIsDrawerOpen(false);
    setEditingTask(null);
  };

  const handleMoveTask = (from: number, to: number) => {
    const tasks = reorderTasks(playbookData.tasks, from, to);
    if (tasks !== playbookData.tasks) void updatePlaybookDraft({ ...playbookData, tasks });
  };
  const taskOrder = useTaskRowOrder(`${roleProjectId}:${playIndex}:${detailTab}:${activeProjectFile}:${activePlaybookMode}`, handleMoveTask);

  const handleDeleteTask = (index: number) => {
    const tasks = playbookData.tasks.filter((_, i) => i !== index);
    void updatePlaybookDraft({ ...playbookData, tasks });
  };

  // 受控目标 hosts 修改
  const handleUpdateHosts = (newHosts: string) => {
    const updated = { ...playbookData, hosts: newHosts };
    return updatePlaybookDraft(updated);
  };

  const openInventoryGroupEditor = (name: string | null) => {
    setNewGroupName(name || '');
    setNewGroupHosts(name ? playbookData.inventory[name].hosts.join(' ') : '');
    setEditingInventoryGroup(name);
    setShowAddGroup(true);
  };

  const handleSaveInventoryGroup = async () => {
    const name = newGroupName.trim();
    if (!name) return;
    if (!editingInventoryGroup && (name === 'all' || name === '*' || /[,:]/.test(name) ||
      Object.prototype.hasOwnProperty.call(playbookData.inventory, name))) {
      showToast(t('projects.invalidInventoryGroup'), 'warning');
      return;
    }
    const hosts = newGroupHosts.split(/[\s,]+/).filter(Boolean);
    const inventory = {
      ...playbookData.inventory,
      [name]: { hosts, vars: playbookData.inventory[name]?.vars ?? {} },
    };
    if (!await updatePlaybookDraft({ ...playbookData, inventory }, { checkInventorySource: true })) return;
    setShowAddGroup(false);
  };

  const handleDeleteInventoryGroup = (name: string) => {
    const inventory = { ...playbookData.inventory };
    delete inventory[name];
    void updatePlaybookDraft({ ...playbookData, inventory }, {
      checkInventorySource: true, confirmMessage: t('projects.confirmDeleteInventoryGroup', { name }),
    });
  };

  // 角色添加与删除
  const handleAddRole = async (roleName: string) => {
    const trimmed = roleName.trim();
    if (!trimmed) return;
    const currentRoles = playbookData.roles || [];
    if (currentRoles.includes(trimmed)) {
      showToast(`角色「${trimmed}」已绑定`, 'info');
      return;
    }
    const updatedRoles = [...currentRoles, trimmed];
    const updated = { ...playbookData, roles: updatedRoles };
    if (!await updatePlaybookDraft(updated)) return;
    setSelectedRoleToAdd('');
    setCustomRoleInput('');
  };

  const handleRemoveRole = (roleIndex: number) => {
    const currentRoles = playbookData.roles || [];
    const updatedRoles = currentRoles.filter((_, i) => i !== roleIndex);
    const updated = { ...playbookData, roles: updatedRoles };
    updatePlaybookDraft(updated);
  };

  const handleUpdateGlobalVars = (globalVars: Record<string, unknown>) => {
    void updatePlaybookDraft({ ...playbookData, globalVars });
  };
  const handleUpdatePlayVars = (vars: Record<string, unknown>) => {
    void updatePlaybookDraft({ ...playbookData, vars });
  };

  // 主机全局默认变量 (all.vars) 更新
  const handleUpdateAllVars = (newAllVars: Record<string, any>) => {
    const updated = { ...playbookData, allVars: newAllVars };
    updatePlaybookDraft(updated, { checkInventorySource: true });
  };

  // 组变量更新
  const handleUpdateGroupVars = (groupName: string, newGroupVars: Record<string, any>) => {
    const updatedInv = { ...playbookData.inventory };
    if (updatedInv[groupName]) {
      updatedInv[groupName] = {
        ...updatedInv[groupName],
        vars: newGroupVars,
      };
      const updated = { ...playbookData, inventory: updatedInv };
      updatePlaybookDraft(updated);
    }
  };

  const handleToggleGatherFacts = (nextValue: boolean) => {
    const updated = { ...playbookData, gatherFacts: nextValue };
    void updatePlaybookDraft(updated);
  };

  const handleSelectProject = async (project: Project) => {
    if (isSavingYaml || savingTaskFile || loadingTaskFile || project.id === currentSelectedProject?.id) return;
    if (hasAnyProjectDraft) {
      const ok = await requestConfirm({
        title: t('projects.discardDraftTitle'),
        message: t('projects.discardProjectDraftMessage'),
        confirmLabel: t('fileSwitch.discardAndSwitch'),
        danger: true,
      });
      if (!ok) return;
    }
    discardYamlDraft();
    selectPlay(0);
    setPlaybookMode('visual');
    setSelectedProjectId(project.id);
  };

  const handleOpenCreate = async () => {
    if (isSavingYaml || savingTaskFile || loadingTaskFile) return;
    if (hasAnyProjectDraft && !await requestConfirm({
      title: t('projects.discardDraftTitle'),
      message: t('projects.discardProjectDraftMessage'),
      confirmLabel: t('fileSwitch.discardAndSwitch'),
      danger: true,
    })) return;
    setEditingProject(null);
    setFormName('');
    setFormConfig(DEFAULT_PLAYBOOK_TEMPLATE);
    setShowEditor(true);
  };

  const handleImportProject = async () => {
    if (importing || isSavingYaml || savingTaskFile || loadingTaskFile) return;
    if (hasAnyProjectDraft) {
      const ok = await requestConfirm({
        title: t('projects.discardDraftTitle'),
        message: t('projects.importDiscardDraft'),
        confirmLabel: t('fileSwitch.discardAndSwitch'),
        danger: true,
      });
      if (!ok) return;
    }
    setImporting(true);
    try {
      const project = await api.projects.importProject();
      if (!project) return;
      setProjects(previous => [...previous.filter(item => item.id !== project.id), project]);
      setSearchQuery('');
      setCategoryFilter('all');
      setSelectedProjectId(project.id);
      discardYamlDraft();
      selectPlay(0);
      setPlaybookMode('yaml');
      setDetailTab('tasks');
      showToast(t('projects.importDone', { name: project.name }), 'success');
    } catch (error) {
      showToast(t('projects.importFailed') + ' · ' + String(error), 'error');
    } finally {
      setImporting(false);
    }
  };

  const handleOpenEdit = (project: Project) => {
    setEditingProject(project);
    setFormName(project.name);
    setFormConfig(project.config || '');
    setShowEditor(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!formName.trim()) {
      showToast('请输入项目名称', 'warning');
      return;
    }

    const validation = validatePlaybookYaml(formConfig);
    if (!validation.valid) {
      showToast(validation.message || '无效的剧本', 'error');
      return;
    }
    try {
      if (editingProject) {
        await api.projects.updateIfCurrent(editingProject.id, {
          id: editingProject.id,
          name: formName.trim(),
          config: formConfig,
          inventory_id: editingProject.inventory_id,
        }, {}, editingProject.config ?? '');
        showToast('项目更新成功', 'success');
      } else {
        const newId = await api.projects.create({
          name: formName.trim(),
          config: formConfig,
          inventory_id: 0,
        });
        showToast('项目创建成功', 'success');
        discardYamlDraft();
        setPlaybookMode('visual');
        setSelectedProjectId(newId);
      }
      setShowEditor(false);
      loadProjects();
    } catch (err: any) {
      if (String(err).includes('PROJECT_EDIT_CONFLICT')) {
        showToast(language === 'zh' ? '项目已经变更，草稿已保留。请复制修改并重新打开项目。' : 'Project changed. Copy your edits and reopen the project.', 'error');
      } else showToast('保存项目失败: ' + (err?.message || err), 'error');
    }
  };

  const openDeleteConfirm = (project: Project) => {
    if (deletingProject || deleteInProgress.current) return;
    setDeleteError('');
    setProjectToDelete(project);
  };

  const closeDeleteConfirm = () => {
    if (deletingProject || deleteInProgress.current) return;
    setDeleteError('');
    setProjectToDelete(null);
  };

  const confirmDeleteProject = async () => {
    if (!projectToDelete || deletingProject || deleteInProgress.current) return;
    const target = projectToDelete;
    deleteInProgress.current = true;
    setDeletingProject(true);
    setDeleteError('');
    try {
      await api.projects.delete(target.id);
      setProjects(previous => {
        const remaining = removeDeletedProject(previous, target.id);
        setSelectedProjectId(currentId => nextSelectedProjectIdAfterDelete(remaining, currentId, target.id));
        return remaining;
      });
      if (exportProject?.id === target.id) setExportProject(null);
      setRunRequest(request => request?.project.id === target.id ? null : request);
      if (automationProject?.id === target.id) setAutomationProject(undefined);
      if (submittedExecution?.projectId === target.id) setSubmittedExecution(undefined);
      if (currentSelectedProject?.id === target.id) {
        discardYamlDraft();
      }
      setProjectToDelete(null);
      showToast(t('projects.deleteDone'), 'info');
      await loadProjects();
    } catch (err: any) {
      const message = err?.message || String(err);
      setDeleteError(t('projects.deleteFailed') + ': ' + message);
      showToast(t('projects.deleteFailed') + ': ' + message, 'error');
    } finally {
      deleteInProgress.current = false;
      setDeletingProject(false);
    }
  };

  const openExport = (project: Project) => {
    if (isYamlDirty || isSavingYaml || isTaskFileDirty || savingTaskFile || loadingTaskFile) {
      setDetailTab('tasks');
      showToast(t('projects.exportSaveFirst'), 'warning');
      return;
    }
    setExportPasswords(false);
    setExportExternalTransfers(false);
    setExportProject(project);
  };

  const handleExport = async () => {
    if (!exportProject || exporting) return;
    setExporting(true);
    try {
      const file = await api.projects.exportBundle(exportProject.id, exportPasswords, exportExternalTransfers);
      if (file) {
        showToast(t('projects.exportDone') + ' · ' + file, 'success');
        setExportProject(null);
      }
    } catch (error) {
      showToast(t('projects.exportFailed') + ' · ' + String(error), 'error');
    } finally {
      setExporting(false);
    }
  };

  const handleOpenRun = (project: Project, checkMode: boolean = false) => {
    if (isSavingYaml || savingTaskFile || loadingTaskFile) return;
    if (project.id !== currentSelectedProject?.id) {
      if (hasAnyProjectDraft || !validatePlaybookYaml(project.config).valid) {
        showToast(t('projects.runSaveFirst'), 'warning');
        return;
      }
      void handleSelectProject(project);
    } else if (hasAnyProjectDraft || !yamlValidation.valid) {
      if (!hasAnyProjectDraft) void openMainYaml();
      else setDetailTab('tasks');
      showToast(t('projects.runSaveFirst'), 'warning');
      return;
    }
    setRunRequest({ project, checkMode });
  };

  const handleCreateBundleGroup = async (name: string) => {
    if (creatingBundleGroup || targetPreview?.source !== 'assets') return;
    setCreatingBundleGroup(true);
    try {
      await api.inventory.createGroup({ name, vars: '{}' });
      showToast(t('projects.bundleGroupCreated', { name }), 'success');
    } catch (error) {
      showToast(t('projects.bundleGroupCreateFailed') + ' · ' + String(error), 'error');
    } finally {
      refreshTargetPreview();
      setCreatingBundleGroup(false);
    }
  };

  const renderPlaySelector = (data: ParsedPlaybook) => {
    const plays = editablePlays(data.rawObject);
    return <div className="project-play-selector">
      {plays.length > 1 ? <>
        <label className="form-label" htmlFor="project-active-play">{t('projects.currentEditingPlay')}</label>
        <select id="project-active-play" className="form-input" value={data.playIndex ?? 0} onChange={event => {
          setEditingTask(null);
          setIsDrawerOpen(false);
          setShowAddGroup(false);
          selectPlay(Number(event.target.value));
        }}>
          {plays.map((play, index) =>
            <option key={index} value={index}>{index + 1}. {play.name || `Play ${index + 1}`}</option>)}
        </select>
      </> : <><span className="form-label">{t('projects.currentEditingPlay')}</span><strong>{data.name}</strong></>}
    </div>;
  };

  const rolesLabel = playbookData.roles.join(', ') || t('projects.playNoRoles');
  const playSummary = (
    <span className="project-play-summary">
      <span className="project-play-summary-text" title={targetPreview?.pattern ?? playbookData.hosts}>
        {t('projects.playTargetSummary', { target: targetPreview?.pattern ?? playbookData.hosts })}
      </span>
      {targetPreview && <span className="project-play-summary-count">
        {t('projects.playHostCount', { count: targetPreview.matched })}
      </span>}
      <span aria-hidden="true">·</span>
      <span className="project-play-summary-text" title={rolesLabel}>
        {t('projects.playRoleSummary', { roles: rolesLabel })}
      </span>
      <span aria-hidden="true">·</span>
      <span className="project-play-summary-count">
        {t('projects.globalVarSummary', { count: Object.keys(playbookData.globalVars).length })}
      </span>
      <span aria-hidden="true">·</span>
      <span className="project-play-summary-count">
        {t('projects.playVarSummary', { count: Object.keys(playbookData.vars).length })}
      </span>
      <span aria-hidden="true">·</span>
      <span className="project-play-summary-count">
        {t(playbookData.gatherFacts ? 'projects.playFactsOn' : 'projects.playFactsOff')}
      </span>
    </span>
  );

  const fileControls = (
    <FileSwitchBar
      items={projectFileSwitchItems}
      activeId={activeProjectFile ?? '__playbook__'}
      onSelect={(item) => void handleSelectProjectFileItem(item)}
      onCreateFile={handleCreateProjectTaskFile}
      onRenameFile={handleRenameProjectTaskFile}
      onDeleteFile={handleDeleteProjectTaskFile}
      defaultPrefix="tasks/"
      defaultExtension=".yml"
      allowedExtensions={['.yml', '.yaml']}
      createButtonLabel={t('projects.newTaskFile')}
      createModalTitle={t('projects.createTaskFileTitle')}
      fileGroupLabel={t('fileSwitch.taskFiles')}
      disabled={isSavingYaml || savingTaskFile || loadingTaskFile}
    />
  );

  const expandListButton = listCollapsed && (
    <div className="workspace-detail-expand">
      <IconButton
        icon="hosts"
        label={t('layout.expand', { panel: t('projects.title') })}
        aria-controls="project-list-content"
        aria-expanded={false}
        onClick={toggleList}
      />
    </div>
  );

  return (
    <div className="main-content" style={{ display: 'flex', flexDirection: 'column', height: '100vh', overflow: 'hidden' }}>
      {/* 现代极简双栏布局容器 */}
      <div style={{ display: 'flex', flex: 1, height: '100%', overflow: 'hidden' }}>
        <ProjectList
          projects={projects}
          selectedProjectId={currentSelectedProject?.id}
          loading={loading}
          importing={importing}
          importDisabled={loading || importing || isSavingYaml}
          searchQuery={searchQuery}
          setSearchQuery={setSearchQuery}
          categoryFilter={categoryFilter}
          setCategoryFilter={setCategoryFilter}
          listCollapsed={listCollapsed}
          toggleList={toggleList}
          activity={activity}
          actionsDisabled={isSavingYaml || savingTaskFile || loadingTaskFile || deletingProject || copying || importing}
          onCopy={copyProject}
          onPin={pinProject}
          onEdit={project => {
            if (hasAnyProjectDraft) showToast(t('projects.runSaveFirst'), 'warning');
            else handleOpenEdit(project);
          }}
          onRun={project => handleOpenRun(project)}
          onDelete={project => {
            if (hasAnyProjectDraft && currentSelectedProject?.id === project.id) showToast(t('projects.runSaveFirst'), 'warning');
            else openDeleteConfirm(project);
          }}
          onSchedule={(project, scheduled) => scheduled ? onOpenSchedules?.(project.id, false) : openSchedule(project)}
          onSelect={handleSelectProject}
          onCreate={handleOpenCreate}
          onImport={handleImportProject}
          onOpenWizard={onNavigate ? () => onNavigate('wizard') : undefined}
        />

        {/* =========================================================================
            右侧：项目详情与核心看板 (Detail Column，自适应全屏)
           ========================================================================= */}
        <div
          style={{
            flex: 1,
            minWidth: 0,
            height: '100%',
            overflowY: 'auto',
            background: '#f6f8fb',
            padding: listCollapsed ? '20px clamp(16px, 2.5vw, 32px)' : '20px clamp(16px, 2.5vw, 32px) 20px 16px',
          }}
        >
          {currentSelectedProject ? (
            <div>
              {missingPlugins.length > 0 && <div className="card" role="status" style={{ marginBottom: 16, padding: 16 }}>
                <strong>{language === 'zh' ? '插件依赖待处理' : 'Plugin dependencies need attention'}</strong>
                <ul>{missingPlugins.map(issue => <li key={issue} style={{ overflowWrap: 'anywhere' }}>{issue}</li>)}</ul>
              </div>}
              {/* 项目标题卡片头 (截图同款) */}
              <div
                style={{
                  background: '#ffffff',
                  borderRadius: '12px',
                  padding: '20px 24px',
                  border: '1px solid #eef2f6',
                  boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
                  marginBottom: '20px',
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '16px', flexWrap: 'wrap' }}>
                  <div style={{ display: 'flex', gap: '16px', alignItems: 'center', minWidth: '240px', flex: '1 1 260px' }}>
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minWidth: 0, maxWidth: '100%' }}>
                          {expandListButton}
                          <h1 style={{ fontSize: '20px', fontWeight: 700, color: '#0f172a', margin: 0, minWidth: 0, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                            {currentSelectedProject.name}
                          </h1>
                        </div>
                      </div>
                      <div className="playbook-badges" aria-live="polite">
                        <ProjectRunStatus status={activity.get(currentSelectedProject.id)?.last_status} />
                        <button className="playbook-preflight" type="button" data-status={checkStatus}
                          disabled={isSavingYaml || savingTaskFile || loadingTaskFile} onClick={openCheck}>
                          {language === 'zh' ? '剧本体检 · ' : 'Playbook preflight · '}{checkLabel}
                        </button>
                      </div>
                      <div style={{ fontSize: '12px', color: '#94a3b8', marginTop: '4px', display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                        <span>{t('projects.projectId')}: #{currentSelectedProject.id}</span>
                        <span>•</span>
                        <span>Playbook YAML</span>
                        <span>•</span>
                        <span>{getPlaybookCounts(currentSelectedProject.config).tasks} {t('projects.tasksUnit')}</span>
                      </div>
                    </div>
                  </div>

                  {/* 操作按钮组 (常显立即执行与差异预检，其余动作收敛至更多操作菜单) */}
                  <div style={{ display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap', marginLeft: 'auto' }}>
                    <button
                      type="button"
                      className="btn btn-primary"
                      onClick={() => handleOpenRun(currentSelectedProject, false)}
                      style={{
                        whiteSpace: 'nowrap',
                        height: '36px',
                        padding: '0 16px',
                        fontSize: '13px',
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: '6px',
                        borderRadius: '8px',
                        fontWeight: 600,
                      }}
                    >
                      <span>▶</span> {t('projects.btnRun')}
                    </button>
                    <button
                      type="button"
                      className="btn btn-secondary"
                      onClick={() => handleOpenRun(currentSelectedProject, true)}
                      style={{
                        whiteSpace: 'nowrap',
                        height: '36px',
                        padding: '0 14px',
                        fontSize: '13px',
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: '6px',
                        borderRadius: '8px',
                        fontWeight: 500,
                      }}
                    >
                      <span>🔍</span> {t('projects.btnDryRun')}
                    </button>
                    <div className="project-more-actions" ref={moreActionsRef}>
                      <button
                        ref={moreActionsBtnRef}
                        type="button"
                        className="btn btn-secondary project-more-trigger"
                        aria-haspopup="menu"
                        aria-expanded={moreActionsOpen}
                        onClick={() => setMoreActionsOpen(open => !open)}
                      >
                        <Icon name="more" />
                        <span>{t('projects.moreActions')}</span>
                        <Icon name="chevronDown" />
                      </button>
                      {moreActionsOpen && (
                        <div className="project-more-menu" role="menu" aria-label={t('projects.moreActions')}>
                          <button type="button" role="menuitem" className="project-more-item"
                            disabled={isSavingYaml || savingTaskFile || loadingTaskFile}
                            onClick={openCheck}>
                            {language === 'zh' ? '剧本体检' : 'Playbook preflight'}
                          </button>
                          <button type="button" role="menuitem" className="project-more-item"
                            onClick={() => openSchedule(currentSelectedProject)}>
                            {t('automation.title')}
                          </button>
                          <button
                            type="button"
                            role="menuitem"
                            className="project-more-item"
                            onClick={() => {
                              setMoreActionsOpen(false);
                              setCreateSchedule(false);
                              setAutomationProject(currentSelectedProject);
                            }}
                          >
                            {language === 'zh' ? '管理定时任务与 Webhook' : 'Schedules and webhooks'}
                          </button>
                          <button
                            type="button"
                            role="menuitem"
                            className="project-more-item"
                            onClick={() => {
                              setMoreActionsOpen(false);
                              void openMainYaml();
                            }}
                          >
                            {t('projects.btnEdit')}
                          </button>
                          <button type="button" role="menuitem" className="project-more-item"
                            onClick={() => { setMoreActionsOpen(false); setProjectInformationOpen(true); }}>
                            {t('projects.information')}
                          </button>
                          <button
                            type="button"
                            role="menuitem"
                            className="project-more-item"
                            onClick={() => {
                              setMoreActionsOpen(false);
                              openExport(currentSelectedProject);
                            }}
                          >
                            {t('projects.exportCLI')}
                          </button>
                          <div className="project-more-divider" role="separator" />
                          <button
                            type="button"
                            role="menuitem"
                            className="project-more-item project-more-item-danger"
                            disabled={deletingProject}
                            onClick={() => {
                              setMoreActionsOpen(false);
                              openDeleteConfirm(currentSelectedProject);
                            }}
                          >
                            {t('projects.btnDelete')}
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>

                {/* 概览与任务编排 */}
                <div
                  style={{
                    display: 'flex',
                    gap: '24px',
                    borderBottom: '1px solid #f1f5f9',
                    marginTop: '20px',
                    paddingBottom: '2px',
                    fontSize: '13px',
                  }}
                >
                  <button
                    onClick={() => setDetailTab('overview')}
                    style={{
                      background: 'transparent',
                      border: 'none',
                      padding: '8px 0',
                      color: detailTab === 'overview' ? '#2563eb' : '#64748b',
                      fontWeight: detailTab === 'overview' ? 600 : 500,
                      cursor: 'pointer',
                      position: 'relative',
                    }}
                  >
                    {t('projects.tabOverview')}
                    {detailTab === 'overview' && (
                      <span style={{ position: 'absolute', bottom: '-2px', left: 0, right: 0, height: '2px', background: '#2563eb', borderRadius: '2px' }} />
                    )}
                  </button>
                  <button
                    onClick={() => setDetailTab('tasks')}
                    style={{
                      background: 'transparent',
                      border: 'none',
                      padding: '8px 0',
                      color: detailTab === 'tasks' ? '#2563eb' : '#64748b',
                      fontWeight: detailTab === 'tasks' ? 600 : 500,
                      cursor: 'pointer',
                      position: 'relative',
                    }}
                  >
                    {t('projects.tabTasks')} ({getPlaybookCounts(currentSelectedProject.config).tasks})
                    {detailTab === 'tasks' && (
                      <span style={{ position: 'absolute', bottom: '-2px', left: 0, right: 0, height: '2px', background: '#2563eb', borderRadius: '2px' }} />
                    )}
                  </button>
                </div>
              </div>

              {detailTab === 'overview' && (
                <ProjectExecutionOverview key={currentSelectedProject.id} project={currentSelectedProject}
                  submittedId={submittedExecution?.projectId === currentSelectedProject.id ? submittedExecution.id : undefined}
                  targetDetails={previewPlaybookData.parseError ? <p role="alert">{previewPlaybookData.parseError}</p>
                    : <ProjectTargetsOverview pattern={previewPlaybookData.hosts} preview={targetPreview}
                        error={previewResult?.error} playSelector={renderPlaySelector(previewPlaybookData)}
                        creatingGroup={creatingBundleGroup} onCreateGroup={handleCreateBundleGroup}
                        onOpenInventory={onNavigate ? () => onNavigate('inventory') : undefined} />}
                  onOpenTerminal={onOpenTerminal ? openAssetTerminal : undefined} />
              )}

              {detailTab !== 'overview' && activeProjectFile !== null && (
                <ProjectTaskFileEditor
                  key={`${currentSelectedProject.id}:${activeProjectFile}`}
                  filePath={activeProjectFile}
                  fileControls={fileControls}
                  entry={projectTaskFiles.find((entry) => entry.path === activeProjectFile)}
                  content={taskFileDraft}
                  savedContent={taskFileSavedContent}
                  draftPins={taskFileDraftPins}
                  mode={taskFileMode}
                  onModeChange={setTaskFileMode}
                  onDraftChange={setTaskFileDraft}
                  onSave={handleSaveProjectTaskFile}
                  onDiscard={discardTaskFileDraft}
                  onJumpIncludeTask={(includeFile) => void handleJumpProjectIncludeTask(activeProjectFile, includeFile)}
                  projectPlugins={projectPlugins}
                  pluginVersions={pluginVersions}
                  saving={savingTaskFile}
                  loading={loadingTaskFile}
                />
              )}

              {detailTab === 'tasks' && activeProjectFile === null && (
                <div className="card project-file-editor">
                  <ProjectEditorToolbar title="playbook.yml" fileControls={fileControls} badge={t('projects.mainPlaybookBadge')}
                    mode={activePlaybookMode} dirty={isYamlDirty} valid={yamlValidation.valid}
                    errorLine={yamlValidation.line} busy={isSavingYaml}
                    onModeChange={mode => {
                      if (mode === 'visual' && playbookData.visualError) return showToast(playbookData.visualError, 'warning');
                      if (mode === 'visual' && !yamlValidation.valid) {
                        showToast(t('projects.playbookYamlInvalidSwitch'), 'warning');
                        return;
                      }
                      setPlaybookMode(mode);
                    }}
                    onDiscard={discardYamlDraft} onSave={() => void handleSaveYamlInline()}>
                    <button type="button" className="btn btn-secondary btn-sm" disabled={isSavingYaml || !yamlValidation.valid || !!playbookData.visualError}
                      onClick={() => setVariablesOpen(true)}>{t('projects.variables')}</button>
                    {activePlaybookMode === 'visual' ? (
                      <button type="button" className="btn btn-primary btn-sm" disabled={isSavingYaml}
                        onClick={() => { setEditingTask(null); setIsDrawerOpen(true); }}>➕ {t('projects.addTaskStep')}</button>
                    ) : <>
                      <button type="button" className="btn btn-secondary btn-sm" disabled={isSavingYaml || !yamlValidation.valid || !!playbookData.visualError}
                        onClick={formatYamlDraft}>{t('projects.yamlFormat')}</button>
                      <button type="button" className="btn btn-secondary btn-sm" disabled={isSavingYaml}
                        onClick={checkYamlDraft}>{t('projects.yamlCheck')}</button>
                    </>}
                  </ProjectEditorToolbar>
                  {activePlaybookMode === 'yaml' && <>
                    {playbookData.visualError && <p role="alert">{playbookData.visualError}</p>}
                    {/* 语法错误警示条 */}
                    {!yamlValidation.valid && (
                      <div
                        style={{
                          padding: '10px 20px',
                          background: '#fef2f2',
                          borderBottom: '1px solid #fee2e2',
                          color: '#991b1b',
                          fontSize: '12px',
                          display: 'flex',
                          alignItems: 'center',
                          gap: '8px',
                        }}
                      >
                        <span style={{ fontSize: '14px' }}>❌</span>
                        <span>
                          <strong>{t('projects.yamlError')}{yamlValidation.line && ` (${yamlValidation.line}, col ${yamlValidation.column})`}:</strong>{' '}
                          {yamlValidation.message}
                        </span>
                      </div>
                    )}

                    <div style={{ padding: '16px', background: '#f8fafc' }}>
                      <textarea
                        className="form-input project-yaml-editor"
                        aria-label={t('roles.modeYaml')}
                        style={{
                          width: '100%',
                          fontFamily: "'JetBrains Mono', Menlo, Consolas, monospace",
                          fontSize: '13px',
                          lineHeight: '1.6',
                          minHeight: '440px',
                          background: '#1e293b',
                          color: '#f8fafc',
                          padding: '16px',
                          borderRadius: '8px',
                          border: yamlValidation.valid ? '1px solid #334155' : '1px solid #ef4444',
                          outline: 'none',
                          resize: 'vertical',
                          boxShadow: 'inset 0 1px 2px rgba(0, 0, 0, 0.25)',
                        }}
                        value={yamlDraft}
                        readOnly={isSavingYaml}
                        onChange={event => {
                          setPlaybookMode('yaml');
                          handleYamlChange(event.target.value);
                        }}
                        placeholder="---
- name: 自动化运维任务
  hosts: all
  tasks:
    - name: 收集系统信息
      type: setup"
                      />
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: '8px', fontSize: '12px', color: '#64748b' }}>
                        <span>{t('projects.yamlSupport')}</span>
                        <span>{t('projects.yamlLines', { lines: yamlDraft.split('\n').length, tasks: getPlaybookCounts(yamlDraft).tasks })}</span>
                      </div>
                    </div>
                  </>}
                </div>
              )}

              {detailTab === 'tasks' && activeProjectFile === null && activePlaybookMode === 'visual' && (
                <fieldset disabled={isSavingYaml} style={{ border: 0, margin: 0, padding: 0, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 16 }}>
                  <div className="card project-play-toolbar">
                    {renderPlaySelector(playbookData)}
                    <small>{t('projects.currentPlayHint')}</small>
                  </div>

                  <details key={`${currentSelectedProject.id}:${playIndex}`} className="card project-play-configuration">
                    <summary title={t('projects.playConfiguration')}>{playSummary}</summary>
                    <div className="project-play-configuration-body">
                      <div
                        className="card"
                        style={{
                          padding: '14px 18px',
                          background: '#ffffff',
                          borderRadius: '10px',
                          border: '1px solid #e2e8f0',
                          marginBottom: '12px',
                        }}
                      >
                        <label style={{ display: 'flex', alignItems: 'center', gap: '8px', cursor: 'pointer', fontSize: '13px', fontWeight: 600, color: '#0f172a' }}>
                          <input
                            type="checkbox"
                            checked={playbookData.gatherFacts}
                            onChange={(e) => handleToggleGatherFacts(e.target.checked)}
                          />
                          <span>{t('projects.gatherFactsLabel')}</span>
                        </label>
                        <p style={{ fontSize: '12px', color: '#64748b', margin: '4px 0 0 22px' }}>
                          {t('projects.gatherFactsHint')}
                        </p>
                      </div>
                      <ProjectTargetPicker key={`${currentSelectedProject.id}:${playIndex}`}
                        preview={targetPreview} error={previewResult?.error}
                        pattern={targetPreview?.pattern ?? playbookData.hosts} onChange={handleUpdateHosts} />

                      <details key={currentSelectedProject.id} className="card project-inventory-maintenance">
                        <summary>{t('projects.manageTargetInventory')}</summary>
                        <div className="project-inventory-actions">
                          {targetPreview?.source === 'assets' && onNavigate && (
                            <button type="button" className="btn btn-secondary btn-sm" onClick={() => onNavigate('inventory')}>
                              {t('projects.openBundleInventory')}
                            </button>
                          )}
                          {targetPreview?.source === 'servers' && (
                            <button type="button" className="btn btn-secondary btn-sm" onClick={() => void openMainYaml()}>
                              {t('projects.openMainYaml')}
                            </button>
                          )}
                          <button type="button" className="btn btn-secondary btn-sm" onClick={() => openInventoryGroupEditor(null)}>
                            {t('projects.addEmbeddedGroup')}
                          </button>
                          <button type="button" className="btn btn-secondary btn-sm" aria-expanded={showAllVars}
                            onClick={() => setShowAllVars(!showAllVars)}>
                            {t('projects.inventoryDefaultVars')} ({Object.keys(playbookData.allVars).length})
                          </button>
                        </div>

                        {Object.keys(playbookData.inventory).length > 0 && (
                          <ul className="project-inventory-groups">
                            {Object.entries(playbookData.inventory).map(([name, group]) => <li key={name}>
                              <div><strong>{name}</strong><span> · {t('projects.inventoryHostEntries', { count: group.hosts.length })}</span></div>
                              <div className="project-inventory-actions">
                                <button type="button" className="btn btn-secondary btn-sm" onClick={() => openInventoryGroupEditor(name)}>
                                  {t('inventory.edit')}
                                </button>
                                <button type="button" className="btn btn-secondary btn-sm" onClick={() => setEditingGroupForVars(name)}>
                                  {t('projects.groupVarsTitle')} ({Object.keys(group.vars ?? {}).length})
                                </button>
                                <button type="button" className="btn btn-danger btn-sm" onClick={() => handleDeleteInventoryGroup(name)}>
                                  {t('projects.removeGroup')}
                                </button>
                              </div>
                            </li>)}
                          </ul>
                        )}

                        {showAllVars && (
                          <div className="project-inventory-form">
                            <p className="project-target-source">{t('projects.allVarsDesc')}</p>
                            <KeyValueEditor vars={playbookData.allVars} onChange={handleUpdateAllVars} emptyHint={t('projects.noInventoryVars')} />
                          </div>
                        )}

                        {showAddGroup && (
                          <div className="project-inventory-form">
                            {targetPreview?.source !== 'inventory' && <p className="project-target-warning">{t('projects.embeddedSourceHint')}</p>}
                            <div className="project-inventory-form-fields">
                              <div>
                                <label className="form-label" htmlFor="project-inventory-group-name">{t('projects.groupName')}</label>
                                <input id="project-inventory-group-name" className="form-input" value={newGroupName}
                                  readOnly={editingInventoryGroup !== null} onChange={event => setNewGroupName(event.target.value)} />
                              </div>
                              <div>
                                <label className="form-label" htmlFor="project-inventory-group-hosts">{t('projects.groupHosts')}</label>
                                <input id="project-inventory-group-hosts" className="form-input" value={newGroupHosts}
                                  placeholder="192.0.2.10 192.0.2.11" onChange={event => setNewGroupHosts(event.target.value)} />
                              </div>
                            </div>
                            <div className="project-inventory-actions">
                              <button type="button" className="btn btn-secondary btn-sm" onClick={() => setShowAddGroup(false)}>
                                {t('common.cancel')}
                              </button>
                              <button type="button" className="btn btn-primary btn-sm" disabled={!newGroupName.trim()} onClick={handleSaveInventoryGroup}>
                                {t('common.save')}
                              </button>
                            </div>
                          </div>
                        )}
                      </details>

                      {/* 2. 剧本角色体系 (Roles) */}
                      <div className="card" style={{ padding: '18px 20px', background: '#ffffff', borderRadius: '12px', border: '1px solid #e2e8f0' }}>
                        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px' }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                            <h3 style={{ fontSize: '15px', fontWeight: 700, color: '#0f172a', margin: 0 }}>
                              {t('projects.rolesTitle')}
                            </h3>
                            <span
                              style={{
                                fontSize: '11px',
                                padding: '2px 8px',
                                borderRadius: '10px',
                                background: '#f3e8ff',
                                color: '#7e22ce',
                                fontWeight: 600,
                              }}
                            >
                              {playbookData.roles?.length || 0}
                            </span>
                          </div>
                          {onOpenProjectRoles && <button type="button" className="btn btn-secondary btn-sm"
                            onClick={() => onOpenProjectRoles({ projectId: currentSelectedProject.id, create: true })}>
                            {t('projects.createProjectRole')}
                          </button>}
                        </div>

                        {/* 已绑定角色列表 */}
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '8px', alignItems: 'center', marginBottom: '14px' }}>
                          {playbookData.roles && playbookData.roles.length > 0 ? (
                            playbookData.roles.map((r, idx) => (
                              <div
                                key={idx}
                                style={{
                                  display: 'inline-flex',
                                  alignItems: 'center',
                                  gap: '8px',
                                  padding: '6px 12px',
                                  borderRadius: '8px',
                                  background: '#faf5ff',
                                  border: '1px solid #e9d5ff',
                                  fontSize: '12px',
                                  color: '#6b21a8',
                                  fontWeight: 600,
                                }}
                              >
                                {onOpenProjectRoles && Object.prototype.hasOwnProperty.call(projectRoles ?? {}, r)
                                  ? <button type="button" className="role-file-link"
                                    onClick={() => onOpenProjectRoles({ projectId: currentSelectedProject.id, roleName: r })}>{r}</button>
                                  : <span>{r}</span>}
                                <button
                                  type="button"
                                  onClick={() => handleRemoveRole(idx)}
                                  style={{
                                    border: 'none',
                                    background: 'transparent',
                                    color: '#a855f7',
                                    cursor: 'pointer',
                                    padding: '0 2px',
                                    fontSize: '12px',
                                  }}
                                  title={t('common.delete')}
                                >
                                  ✕
                                </button>
                              </div>
                            ))
                          ) : (
                            <div style={{ fontSize: '12px', color: '#94a3b8', fontStyle: 'italic', padding: '6px 0' }}>
                              {t('projects.noRolesBound')}
                            </div>
                          )}
                        </div>

                        {/* 快速绑定角色操作条 */}
                        <div style={{ display: 'flex', gap: '8px', alignItems: 'center', maxWidth: '640px' }}>
                          <select
                            className="form-input"
                            value={selectedRoleToAdd}
                            onChange={(e) => {
                              const val = e.target.value;
                              setSelectedRoleToAdd(val);
                              if (val && val !== '__custom__') {
                                handleAddRole(val);
                              }
                            }}
                            style={{ fontSize: '12px', height: '32px' }}
                          >
                            <option value="">-- {t('projects.selectRolePlaceholder')} --</option>
                            {assignableRoles.map(([name, path]) => (
                              <option key={name} value={name}>
                                📦 {name} ({path})
                              </option>
                            ))}
                            <option value="__custom__">➕ {t('projects.customRole')}</option>
                          </select>

                          {selectedRoleToAdd === '__custom__' && (
                            <div style={{ display: 'flex', gap: '6px', flex: 1 }}>
                              <input
                                type="text"
                                className="form-input"
                                placeholder="输入角色名 (如 common)"
                                value={customRoleInput}
                                onChange={(e) => setCustomRoleInput(e.target.value)}
                                onKeyDown={(e) => {
                                  if (e.key === 'Enter') {
                                    e.preventDefault();
                                    handleAddRole(customRoleInput);
                                  }
                                }}
                                style={{ fontSize: '12px', height: '32px', flex: 1 }}
                              />
                              <button
                                type="button"
                                className="btn btn-primary btn-sm"
                                onClick={() => handleAddRole(customRoleInput)}
                                disabled={!customRoleInput.trim()}
                                style={{ height: '32px', whiteSpace: 'nowrap' }}
                              >
                                {t('projects.bindRoleBtn')}
                              </button>
                            </div>
                          )}
                        </div>
                      </div>

                    </div>
                  </details>

                  {/* 2. 紧凑任务表格 (Compact Tasks Table) */}
                  <div className="card" style={{ padding: '0', overflow: 'hidden', borderRadius: '12px', border: '1px solid #e2e8f0' }}>
                    {/* 表格头部控制栏 */}
                    <div
                      style={{
                        display: 'flex',
                        justifyContent: 'space-between',
                        alignItems: 'center',
                        padding: '14px 20px',
                        background: '#ffffff',
                        borderBottom: '1px solid #f1f5f9',
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                        <h3 style={{ fontSize: '15px', fontWeight: 700, color: '#0f172a', margin: 0 }}>
                          {t('projects.pipelineTitle')}
                        </h3>
                        <span
                          style={{
                            fontSize: '11px',
                            padding: '2px 8px',
                            borderRadius: '10px',
                            background: '#eff6ff',
                            color: '#2563eb',
                            fontWeight: 600,
                          }}
                        >
                          {t('projects.stepsCount', { count: playbookData.tasks?.length || 0 })}
                        </span>
                        <span style={{ fontSize: '11px', color: '#94a3b8' }}>
                          • {t('projects.dragHint')}
                        </span>
                      </div>
                    </div>

                    {/* 紧凑任务列表表格 */}
                    {playbookData.tasks && playbookData.tasks.length > 0 ? (
                      <div style={{ overflowX: 'auto' }}>
                        <table
                          className="table"
                          style={{
                            width: '100%',
                            borderCollapse: 'collapse',
                            fontSize: '13px',
                            margin: 0,
                          }}
                        >
                          <thead>
                            <tr style={{ background: '#f8fafc', borderBottom: '1px solid #e2e8f0', color: '#475569' }}>
                              <th style={{ width: '60px', textAlign: 'center', padding: '10px 8px' }}>{t('projects.colOrder')}</th>
                              <th style={{ width: '40px', textAlign: 'center', padding: '10px 4px' }}>{t('projects.colIndex')}</th>
                              <th style={{ width: '220px', textAlign: 'left', padding: '10px 14px' }}>{t('projects.colName')}</th>
                              <th style={{ width: '150px', textAlign: 'left', padding: '10px 14px' }}>{t('projects.colType')}</th>
                              <th style={{ textAlign: 'left', padding: '10px 14px' }}>{t('projects.colParams')}</th>
                              <th style={{ width: '130px', textAlign: 'center', padding: '10px 8px' }}>{t('projects.colFlags')}</th>
                              <th style={{ width: '160px', textAlign: 'center', padding: '10px 14px' }}>{t('projects.colActions')}</th>
                            </tr>
                          </thead>
                          <tbody>
                            {playbookData.tasks.map((task, index) => {
                              const pluginDef = getPluginByType(task.type)
                                ?? projectPlugins.find(plugin => plugin.type === task.type)
                                ?? pluginVersions[task.type]?.find(plugin => plugin.sha256 === draftPins?.[task.type]);
                              const controls = taskControlLabels(task);
                              const summary = previewTaskArguments(task, pluginDef) || t('projects.noParams');

                              return (
                                <tr
                                  key={task.id || index}
                                  {...taskOrder.row(index)}
                                  style={{ borderBottom: '1px solid #f1f5f9', background: '#ffffff' }}
                                >
                                  <td style={{ textAlign: 'center', padding: '10px 4px' }}>
                                    <TaskDragHandle order={taskOrder} index={index}
                                      disabled={isSavingYaml || playbookData.tasks.length < 2} />
                                  </td>

                                  {/* 序号 */}
                                  <td style={{ textAlign: 'center', padding: '10px 4px' }}>
                                    <span
                                      style={{
                                        display: 'inline-block',
                                        width: '20px',
                                        height: '20px',
                                        lineHeight: '20px',
                                        borderRadius: '50%',
                                        background: '#f1f5f9',
                                        color: '#475569',
                                        fontSize: '11px',
                                        fontWeight: 600,
                                        textAlign: 'center',
                                      }}
                                    >
                                      {index + 1}
                                    </span>
                                  </td>

                                  {/* 任务名称 */}
                                  <td style={{ padding: '10px 14px' }}>
                                    <div style={{ fontWeight: 600, color: '#0f172a' }}>{task.name}</div>
                                  </td>

                                  {/* 插件类型 */}
                                  <td style={{ padding: '10px 14px' }}>
                                    <div
                                      style={{
                                        display: 'inline-flex',
                                        alignItems: 'center',
                                        gap: '6px',
                                        padding: '3px 8px',
                                        borderRadius: '6px',
                                        background: '#f8fafc',
                                        border: '1px solid #e2e8f0',
                                        fontSize: '12px',
                                        fontWeight: 500,
                                        color: '#334155',
                                      }}
                                    >
                                      <span>{pluginDef?.icon || '🔧'}</span>
                                      <span>{pluginDef?.name || task.type}</span>
                                    </div>
                                  </td>

                                  {/* 关键执行参数 */}
                                  <td style={{ padding: '10px 14px' }}>
                                    <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                                      <div
                                        style={{
                                          fontFamily: "'JetBrains Mono', monospace",
                                          fontSize: '11px',
                                          color: '#475569',
                                          maxWidth: '360px',
                                          whiteSpace: 'nowrap',
                                          overflow: 'hidden',
                                          textOverflow: 'ellipsis',
                                          background: '#f8fafc',
                                          padding: '4px 8px',
                                          borderRadius: '4px',
                                          border: '1px solid #f1f5f9',
                                        }}
                                        title={summary}
                                      >
                                        {summary}
                                      </div>
                                      {extractIncludeTaskPaths(task).length > 0 && (
                                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px' }}>
                                          {extractIncludeTaskPaths(task).map((targetPath) => (
                                            <button
                                              key={targetPath}
                                              type="button"
                                              className="role-file-link"
                                              style={{ fontSize: '12px' }}
                                              onClick={() => void handleJumpProjectIncludeTask(null, targetPath)}
                                              title={t('projects.openIncludeFileHint', { path: targetPath })}
                                            >
                                              ↪ {targetPath}
                                            </button>
                                          ))}
                                        </div>
                                      )}
                                    </div>
                                  </td>

                                  {/* 控制标志 (when / ignore_errors / register / tags / loop / become / delegate / notify / failed / changed) */}
                                  <td style={{ textAlign: 'center', padding: '10px 8px' }}>
                                    <div style={{ display: 'flex', gap: '4px', justifyContent: 'center', flexWrap: 'wrap' }}>
                                      {task.when && <TaskConditionButton condition={task.when}
                                        onEdit={() => { setEditingTask(task); setIsDrawerOpen(true); }} />}
                                      {task.tags && task.tags.length > 0 && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#eff6ff',
                                            color: '#2563eb',
                                            border: '1px solid #bfdbfe',
                                          }}
                                          title={`tags: ${task.tags.join(', ')}`}
                                        >
                                          🏷️ {task.tags.join(',')}
                                        </span>
                                      )}
                                      {task.loop && task.loop.length > 0 && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#f0fdfa',
                                            color: '#0d9488',
                                            border: '1px solid #99f6e4',
                                          }}
                                          title={`loop: ${task.loop.length} ${t('projects.tasksUnit')}`}
                                        >
                                          🔁 {task.loop.length}
                                        </span>
                                      )}
                                      {task.become && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#fef2f2',
                                            color: '#b91c1c',
                                            border: '1px solid #fecaca',
                                          }}
                                          title={`become: ${task.become_method || 'sudo'} (${task.become_user || 'root'})`}
                                        >
                                          🛡️ {task.become_user || 'root'}
                                        </span>
                                      )}
                                      {task.delegate_to && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#fdf4ff',
                                            color: '#c026d3',
                                            border: '1px solid #f5d0fe',
                                          }}
                                          title={`delegate_to: ${task.delegate_to}`}
                                        >
                                          🔀 {task.delegate_to}
                                        </span>
                                      )}
                                      {task.run_once && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#fefce8',
                                            color: '#a16207',
                                            border: '1px solid #fef08a',
                                          }}
                                          title={t('projects.flagRunOnce')}
                                        >
                                          ⚡ once
                                        </span>
                                      )}
                                      {task.notify && task.notify.length > 0 && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#fff7ed',
                                            color: '#c2410c',
                                            border: '1px solid #fed7aa',
                                          }}
                                          title={`notify: ${task.notify.join(', ')}`}
                                        >
                                          🔔 {task.notify.length}
                                        </span>
                                      )}
                                      {task.ignore_errors && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#fffbeb',
                                            color: '#b45309',
                                            border: '1px solid #fde68a',
                                          }}
                                          title="ignore_errors"
                                        >
                                          ignore
                                        </span>
                                      )}
                                      {task.register && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#ecfdf5',
                                            color: '#059669',
                                            border: '1px solid #a7f3d0',
                                          }}
                                          title={`register: ${task.register}`}
                                        >
                                          reg
                                        </span>
                                      )}
                                      {task.failed_when && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#fff1f2',
                                            color: '#e11d48',
                                            border: '1px solid #fecdd3',
                                          }}
                                          title={`failed_when: ${task.failed_when}`}
                                        >
                                          failed_when
                                        </span>
                                      )}
                                      {task.changed_when && (
                                        <span
                                          style={{
                                            fontSize: '10px',
                                            padding: '2px 5px',
                                            borderRadius: '4px',
                                            background: '#f8fafc',
                                            color: '#475569',
                                            border: '1px solid #cbd5e1',
                                          }}
                                          title={`changed_when: ${task.changed_when}`}
                                        >
                                          changed_when
                                        </span>
                                      )}
                                      {controls.map(label => <small key={label}>{label}</small>)}
                                      {!controls.length && !task.when &&
                                        !task.ignore_errors &&
                                        !task.register &&
                                        (!task.tags || task.tags.length === 0) &&
                                        (!task.loop || task.loop.length === 0) &&
                                        !task.become &&
                                        !task.delegate_to &&
                                        !task.run_once &&
                                        (!task.notify || task.notify.length === 0) &&
                                        !task.failed_when &&
                                        !task.changed_when && (
                                          <span style={{ color: '#cbd5e1', fontSize: '12px' }}>-</span>
                                        )}
                                    </div>
                                  </td>

                                  <td style={{ textAlign: 'center', padding: '10px 14px' }}>
                                    <TaskRowActions index={index} count={playbookData.tasks.length}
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
                      <div style={{ padding: '48px 24px', textAlign: 'center', color: '#64748b' }}>
                        <div style={{ fontSize: '32px', marginBottom: '8px' }}>📋</div>
                        <div style={{ fontSize: '14px', fontWeight: 600, color: '#1e293b', marginBottom: '4px' }}>
                          {t('projects.emptyTasks')}
                        </div>
                        <div style={{ fontSize: '12px', color: '#94a3b8', marginBottom: '16px' }}>
                          {t('projects.emptyTasksDesc')}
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
                    )}
                  </div>
                </fieldset>
              )}
            </div>
          ) : (
            <div>
              {expandListButton && <div style={{ marginBottom: '14px' }}>{expandListButton}</div>}
              <div className="card" style={{ textAlign: 'center', padding: '60px' }}>
                <div style={{ fontSize: '32px', marginBottom: '12px' }}>📜</div>
                <div style={{ fontSize: '16px', fontWeight: 600, color: '#0f172a' }}>{t('projects.selectProjectPrompt')}</div>
              </div>
            </div>
          )}
        </div>
      </div>

      {/* =========================================================================
          模态框 1：新建/编辑项目弹窗
         ========================================================================= */}
      {projectToDelete && (
        <div className="modal-overlay" onClick={closeDeleteConfirm}>
          <section
            className="modal"
            role="dialog"
            aria-modal="true"
            aria-labelledby="project-delete-title"
            style={{ maxWidth: '440px' }}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="modal-header">
              <h2 className="modal-title" id="project-delete-title">{t('projects.btnDelete')}</h2>
              <button
                type="button"
                className="modal-close"
                aria-label={t('common.cancel')}
                disabled={deletingProject}
                onClick={closeDeleteConfirm}
              >
                ✕
              </button>
            </div>
            <div className="modal-body">
              <p style={{ margin: 0, color: '#334155', fontSize: '14px', lineHeight: 1.6 }}>
                {t('projects.confirmDeleteProject', { name: projectToDelete.name })}
              </p>
              {deleteError && (
                <p role="alert" style={{ margin: '12px 0 0', color: '#b91c1c', fontSize: '13px', overflowWrap: 'anywhere' }}>
                  {deleteError}
                </p>
              )}
            </div>
            <div className="modal-footer form-actions">
              <button
                type="button"
                className="btn btn-secondary"
                disabled={deletingProject}
                onClick={closeDeleteConfirm}
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className="btn btn-danger"
                disabled={deletingProject}
                onClick={confirmDeleteProject}
              >
                {deletingProject ? t('projects.deleting') : t('projects.confirmDeleteAction')}
              </button>
            </div>
          </section>
        </div>
      )}
      {exportProject && <div className="modal-overlay">
        <section className="modal" role="dialog" aria-modal="true" aria-labelledby="project-export-title">
          <div className="modal-header"><h2 className="modal-title" id="project-export-title">{t('projects.exportCLI')}</h2></div>
          <div className="modal-body">
            <p>{t('projects.exportSummary')}</p>
            <label style={{ display: 'block' }}><input type="checkbox" checked={exportPasswords} disabled={exporting}
              onChange={event => setExportPasswords(event.target.checked)} /> {t('projects.exportPasswords')}</label>
            <label style={{ display: 'block', marginTop: 8 }}><input type="checkbox" checked={exportExternalTransfers} disabled={exporting}
              onChange={event => setExportExternalTransfers(event.target.checked)} /> {t('projects.exportExternalTransfers')}</label>
            <p className="form-hint">{t('projects.exportSensitive')}</p>
          </div>
          <div className="modal-footer">
            <button type="button" className="btn btn-secondary" disabled={exporting} onClick={() => setExportProject(null)}>{t('common.cancel')}</button>
            <button type="button" className="btn btn-primary" disabled={exporting} onClick={handleExport}>{t('projects.exportSave')}</button>
          </div>
        </section>
      </div>}
      {showEditor && (
        <div className="modal-overlay" onClick={() => setShowEditor(false)}>
          <div className="modal" style={{ maxWidth: '640px' }} onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h2 className="modal-title">{editingProject ? t('projects.modalEditTitle') : t('projects.modalCreateTitle')}</h2>
              <button className="modal-close" onClick={() => setShowEditor(false)}>✕</button>
            </div>
            <form onSubmit={handleSave}>
              <div className="form-group">
                <label className="form-label">{t('projects.projectName')}</label>
                <input
                  type="text"
                  className="form-input"
                  value={formName}
                  onChange={(e) => setFormName(e.target.value)}
                  placeholder={t('projects.projectNamePlaceholder')}
                  required
                />
              </div>

              <div className="form-group">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '6px' }}>
                  <label className="form-label" style={{ marginBottom: 0 }}>{t('projects.yamlContent')}</label>
                  <button
                    type="button"
                    className="btn btn-secondary btn-sm"
                    style={{ fontSize: '11px', padding: '2px 8px' }}
                    onClick={() => setFormConfig(DEFAULT_PLAYBOOK_TEMPLATE)}
                  >
                    {t('projects.fillTemplate')}
                  </button>
                </div>
                <textarea
                  className="form-input"
                  style={{ fontFamily: "'JetBrains Mono', monospace", fontSize: '12px', lineHeight: 1.4 }}
                  rows={11}
                  value={formConfig}
                  onChange={(e) => setFormConfig(e.target.value)}
                  placeholder="---&#10;- name: My Play&#10;  hosts: all&#10;  tasks:&#10;    - name: Gather host facts&#10;      type: setup"
                  required
                />
              </div>

              <div className="form-actions">
                <button type="button" className="btn btn-secondary" onClick={() => setShowEditor(false)}>
                  {t('common.cancel')}
                </button>
                <button type="submit" className="btn btn-primary">
                  {editingProject ? t('projects.saveUpdate') : t('projects.createNow')}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {variablesOpen && detailTab === 'tasks' && activeProjectFile === null && currentSelectedProject && (
        <ProjectVariablesPanel playName={playbookData.name} globalVars={playbookData.globalVars} playVars={playbookData.vars}
          onGlobalChange={handleUpdateGlobalVars} onPlayChange={handleUpdatePlayVars} onClose={() => setVariablesOpen(false)} />
      )}

      {projectInformationOpen && currentSelectedProject && (
        <ProjectSidePanel title={t('projects.information')} onClose={() => setProjectInformationOpen(false)}>
          <ProjectBundlePanel roles={projectRoles} roleLoadError={projectRoleResult?.error === true}
            bundleDirectory={currentSelectedProject.bundle_directory}
            onOpenRole={onOpenProjectRoles ? roleName => onOpenProjectRoles({ projectId: currentSelectedProject.id, roleName }) : undefined} />
        </ProjectSidePanel>
      )}

      {runRequest && (
        <ProjectRunDialog
          key={runRequest.project.id}
          project={runRequest.project}
          checkMode={runRequest.checkMode}
          onClose={() => setRunRequest(null)}
          onSubmitted={(projectId, id) => {
            setRunRequest(null);
            setSubmittedExecution({ projectId, id });
            setDetailTab('overview');
          }}
          onOpenPluginManager={onNavigate ? () => onNavigate('plugins') : undefined}
        />
      )}

      <ProjectEditConflictDialog
        open={Boolean(playbookConflict)} resourceLabel={t('projects.mainPlaybookChip')}
        currentContent={playbookConflict?.currentConfig ?? ''} draftContent={yamlDraft} busy={isSavingYaml}
        onReload={reloadPlaybookConflict} onOverwrite={overwritePlaybookConflict} onClose={dismissPlaybookConflict}
      />
      <ProjectEditConflictDialog
        open={Boolean(taskFileConflict)} resourceLabel={activeProjectFile ?? ''}
        currentContent={taskFileConflict?.currentContent ?? ''} draftContent={taskFileDraft} busy={savingTaskFile}
        onReload={reloadTaskFileConflict} onOverwrite={overwriteTaskFileConflict} onClose={dismissTaskFileConflict}
      />
      {checkProject && <ProjectCheckDialog key={checkProject.id} project={checkProject} report={preflight.report} onClose={() => setCheckProject(undefined)} />}
      {automationProject && <ProjectAutomationDialog projectID={automationProject.id} name={automationProject.name}
        createSchedule={createSchedule} onSchedulesChanged={refreshActivity}
        onClose={() => setAutomationProject(undefined)} />}

      {/* =========================================================================
          模态框 4：主机组私有变量配置模态框 (Group Vars)
         ========================================================================= */}
      {editingGroupForVars && playbookData.inventory[editingGroupForVars] && (
        <div
          style={{
            position: 'fixed',
            top: 0,
            left: 0,
            right: 0,
            bottom: 0,
            backgroundColor: 'rgba(15, 23, 42, 0.45)',
            backdropFilter: 'blur(3px)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            zIndex: 1000,
          }}
        >
          <div
            style={{
              background: '#ffffff',
              borderRadius: '12px',
              padding: '24px',
              width: '560px',
              maxWidth: '90vw',
              boxShadow: '0 20px 25px -5px rgba(0, 0, 0, 0.1)',
              display: 'flex',
              flexDirection: 'column',
              gap: '16px',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div>
                <h3 style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: 0 }}>
                  🖥️ {t('projects.groupVarsTitle')} -「{editingGroupForVars}」
                </h3>
                <p style={{ fontSize: '12px', color: '#64748b', margin: '4px 0 0 0' }}>
                  {t('projects.groupVarsDesc')} (inventory.{editingGroupForVars}.vars)
                </p>
              </div>
              <button
                type="button"
                onClick={() => setEditingGroupForVars(null)}
                style={{
                  border: 'none',
                  background: 'transparent',
                  cursor: 'pointer',
                  fontSize: '18px',
                  color: '#94a3b8',
                }}
              >
                ✕
              </button>
            </div>

            <div style={{ maxHeight: '350px', overflowY: 'auto' }}>
              <KeyValueEditor
                vars={playbookData.inventory[editingGroupForVars].vars || {}}
                onChange={(newGroupVars) => handleUpdateGroupVars(editingGroupForVars, newGroupVars)}
                emptyHint={`主机组「${editingGroupForVars}」暂无专属私有变量`}
              />
            </div>

            <div style={{ display: 'flex', justifyContent: 'flex-end', paddingTop: '10px', borderTop: '1px solid #f1f5f9' }}>
              <button
                type="button"
                className="btn btn-primary btn-sm"
                onClick={() => setEditingGroupForVars(null)}
                style={{ padding: '6px 18px' }}
              >
                {t('projects.close')}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* =========================================================================
          抽屉面板：添加/编辑任务步骤抽屉 (Task Drawer)
         ========================================================================= */}
      <TaskDrawer
        isOpen={isDrawerOpen}
        initialPins={draftPins}
        externalPlugins={projectPlugins}
        pluginVersions={pluginVersions}
        task={editingTask}
        onClose={() => {
          setIsDrawerOpen(false);
          setEditingTask(null);
        }}
        onSave={handleSaveDrawerTask}
      />

      {confirmation}
    </div>
  );
}
