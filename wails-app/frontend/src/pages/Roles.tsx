import { useCollapsedPanel } from '../components/Layout/PanelToggle';
import { Icon, IconButton } from '../components/common/ActionIcon';
import { ConfirmDialog } from '../components/common/ConfirmDialog';
import React, { useState, useEffect, useMemo } from 'react';
import { useI18n } from '../i18n';
import { api, Project, Role, RoleFiles, type RoleFileChange, type RoleFileEntry, type RoleFileSection } from '../services/api';
import { useToast } from '../components/common/Toast';
import { TaskDrawer } from '../components/Project/TaskDrawer';
import { FileSwitchBar, type FileSwitchItem } from '../components/Project/FileSwitchBar';
import { ProjectEditConflictDialog } from '../components/Project/ProjectEditConflictDialog';
import { formatRoleFilesForConflict, isProjectEditConflict, roleFilesEqual } from '../components/Project/projectEditConflict';
import { extractIncludeTaskPaths } from '../components/Project/ProjectTaskFileEditor';
import { useProjectPluginCatalogue } from '../components/Project/useProjectPluginCatalogue';
import { TaskItem, getPluginByType } from '../components/Project/pluginSchema';
import { reorderTasks, TaskDragHandle, TaskRowActions, useTaskRowOrder } from '../components/Project/TaskRowControls';
import {
  visualYamlError,
  parseTasksYaml,
  dumpTasksYaml,
  isMapping,
} from '../components/Project/playbookParser';
import {
  resolveRoleIncludeTaskPath,
  isProtectedRoleEntryFile,
} from '../components/Project/taskFilePaths';
import * as yaml from 'js-yaml';
import '../App.css';

// 默认 4 个配置文件模板
const DEFAULT_TASKS_TEMPLATE = `# tasks/main.yml
- name: 显示应用监听端口
  type: debug
  args:
    msg: 'Application port is {{app_port}}'
`;

const DEFAULT_VARS_TEMPLATE = `# 角色变量定义 (vars/main.yml)
app_port: 8080
app_user: deploy
app_env: production
log_level: info
`;

const DEFAULT_HANDLERS_TEMPLATE = `# handlers/main.yml
# 任务可通过 notify: [记录配置变更] 通知此处理器。
- name: 记录配置变更
  type: debug
  args:
    msg: Configuration changed
`;

const DEFAULT_TEMPLATES_TEMPLATE = `# 动态配置文件模板 (templates/main.j2)
# 支持使用角色变量（如 {{ app_port }}）进行插值

[server]
port = {{ app_port }}
user = {{ app_user }}
environment = {{ app_env }}
log_level = {{ log_level }}
host_ip = {{ fleetkite_default_ipv4.address | default('127.0.0.1') }}
`;

// 变量键值对紧凑编辑器组件
interface KeyValueEditorProps {
  title?: string;
  vars: Record<string, any>;
  onChange: (updatedVars: Record<string, any>) => void;
  emptyHint?: string;
}

function KeyValueEditor({ title, vars, onChange, emptyHint }: KeyValueEditorProps) {
  const [newKey, setNewKey] = useState('');
  const [newVal, setNewVal] = useState('');

  const parseVal = (v: string): any => {
    const trimmed = v.trim();
    if (trimmed === 'true') return true;
    if (trimmed === 'false') return false;
    if (!isNaN(Number(trimmed)) && trimmed !== '') return Number(trimmed);
    if (
      (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
      (trimmed.startsWith('[') && trimmed.endsWith(']'))
    ) {
      try {
        return JSON.parse(trimmed);
      } catch {
        return v;
      }
    }
    return v;
  };

  const handleAdd = () => {
    const k = newKey.trim();
    if (!k) return;
    const parsed = parseVal(newVal);
    const updated = { ...(vars || {}), [k]: parsed };
    onChange(updated);
    setNewKey('');
    setNewVal('');
  };

  const handleDelete = (k: string) => {
    const updated = { ...(vars || {}) };
    delete updated[k];
    onChange(updated);
  };

  const handleUpdate = (k: string, rawVal: string) => {
    const parsed = parseVal(rawVal);
    const updated = { ...(vars || {}), [k]: parsed };
    onChange(updated);
  };

  const entries = Object.entries(vars || {});

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
      {title && (
        <div style={{ fontSize: '13px', fontWeight: 600, color: '#334155' }}>
          {title}
        </div>
      )}

      {entries.length === 0 ? (
        <div
          style={{
            fontSize: '12px',
            color: '#94a3b8',
            padding: '16px 20px',
            background: '#f8fafc',
            borderRadius: '8px',
            border: '1px dashed #cbd5e1',
            textAlign: 'center',
          }}
        >
          {emptyHint || '暂无变量定义，请在下方快速添加键值对'}
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
          {entries.map(([k, val]) => {
            const displayVal = typeof val === 'object' ? JSON.stringify(val) : String(val);
            const valType = typeof val;
            const badgeColor =
              valType === 'number'
                ? '#059669'
                : valType === 'boolean'
                ? '#d97706'
                : valType === 'object'
                ? '#7c3aed'
                : '#2563eb';

            return (
              <div
                key={k}
                style={{
                  display: 'grid',
                  gridTemplateColumns: '180px 1fr auto auto',
                  gap: '8px',
                  alignItems: 'center',
                  background: '#f8fafc',
                  padding: '6px 12px',
                  borderRadius: '6px',
                  border: '1px solid #e2e8f0',
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                  <code style={{ fontSize: '12px', fontWeight: 600, color: '#0f172a' }}>{k}</code>
                  <span
                    style={{
                      fontSize: '10px',
                      color: badgeColor,
                      background: '#ffffff',
                      padding: '1px 5px',
                      borderRadius: '4px',
                      border: '1px solid #e2e8f0',
                    }}
                  >
                    {valType}
                  </span>
                </div>
                <input
                  type="text"
                  className="form-input"
                  defaultValue={displayVal}
                  onBlur={(e) => handleUpdate(k, e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      handleUpdate(k, (e.target as HTMLInputElement).value);
                    }
                  }}
                  style={{ fontSize: '12px', padding: '4px 8px', height: '30px', background: '#ffffff' }}
                />
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => handleDelete(k)}
                  style={{
                    color: '#ef4444',
                    padding: '2px 8px',
                    height: '28px',
                    borderColor: '#fee2e2',
                  }}
                  title="删除变量"
                >
                  ✕
                </button>
              </div>
            );
          })}
        </div>
      )}

      {/* 添加新变量行 */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: '180px 1fr auto',
          gap: '8px',
          alignItems: 'center',
          marginTop: '6px',
        }}
      >
        <input
          type="text"
          className="form-input"
          placeholder="变量键名 (如 app_port)"
          value={newKey}
          onChange={(e) => setNewKey(e.target.value)}
          style={{ fontSize: '12px', padding: '4px 8px', height: '32px' }}
        />
        <input
          type="text"
          className="form-input"
          placeholder="变量值 (支持数字、布尔、JSON)"
          value={newVal}
          onChange={(e) => setNewVal(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              handleAdd();
            }
          }}
          style={{ fontSize: '12px', padding: '4px 8px', height: '32px' }}
        />
        <button
          type="button"
          className="btn btn-secondary btn-sm"
          onClick={handleAdd}
          disabled={!newKey.trim()}
          style={{ fontSize: '12px', height: '32px', padding: '0 14px', whiteSpace: 'nowrap' }}
        >
          ➕ 添加变量
        </button>
      </div>
    </div>
  );
}

export interface RoleDestination {
  projectId: number;
  roleName?: string;
  create?: boolean;
}

type ManagedRole = Role & { projectId?: number };

const roleKey = (role: ManagedRole) => role.projectId
  ? `project:${role.projectId}:${role.name}`
  : `public:${role.id}`;

const ROLE_SECTIONS: RoleFileSection[] = ['tasks', 'vars', 'handlers', 'templates'];

const defaultEntryPathForSection = (section: RoleFileSection): string =>
  section === 'templates' ? 'main.j2' : 'main.yml';

const roleDraftKey = (section: RoleFileSection, relPath: string): string => `${section}:${relPath}`;

const defaultContentForNewRoleFile = (section: RoleFileSection, relPath: string): string => {
  if (section === 'tasks') {
    return `# ${relPath}\n- name: 示例任务\n  type: debug\n  args:\n    msg: "Task from ${relPath}"\n`;
  }
  if (section === 'handlers') {
    return `# ${relPath}\n- name: 示例处理器\n  type: debug\n  args:\n    msg: "Handler from ${relPath}"\n`;
  }
  if (section === 'vars') {
    return `# ${relPath}\n`;
  }
  return `# ${relPath}\n`;
};

const fallbackEntriesFromDetail = (): Record<RoleFileSection, RoleFileEntry[]> => ({
  tasks: [{ section: 'tasks', path: 'main.yml', is_entry: true }],
  vars: [{ section: 'vars', path: 'main.yml', is_entry: true }],
  handlers: [{ section: 'handlers', path: 'main.yml', is_entry: true }],
  templates: [{ section: 'templates', path: 'main.j2', is_entry: true }],
});

const validateSectionContent = (section: RoleFileSection, content: string): { valid: boolean; error: string } => {
  if (section === 'templates') return { valid: true, error: '' };
  if (section === 'vars') {
    try {
      const documents = yaml.loadAll(content);
      const [raw] = documents;
      if (documents.length > 1 || (raw !== undefined && !isMapping(raw))) {
        return { valid: false, error: '变量文件必须是 YAML 映射' };
      }
      return { valid: true, error: '' };
    } catch (error) {
      return { valid: false, error: error instanceof Error ? error.message : String(error) };
    }
  }
  try {
    parseTasksYaml(content);
    return { valid: true, error: '' };
  } catch (error) {
    return { valid: false, error: error instanceof Error ? error.message : String(error) };
  }
};

export function Roles({ destination }: { destination?: RoleDestination }) {
  const [listCollapsed, toggleList] = useCollapsedPanel('roleList');
  const { t } = useI18n();
  const { showToast } = useToast();
  const [roles, setRoles] = useState<ManagedRole[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [unreadableProjects, setUnreadableProjects] = useState<number[]>([]);
  const [loading, setLoading] = useState(true);
  const [searchQuery, setSearchQuery] = useState('');

  // 当前选中的角色
  const [selectedRoleKey, setSelectedRoleKey] = useState<string | null>(null);
  const [loadedRoleKey, setLoadedRoleKey] = useState<string | null>(null);
  const [roleNameDraft, setRoleNameDraft] = useState('');

  // 4 个配置文件 Tab ('tasks' | 'vars' | 'handlers' | 'templates')
  const [detailTab, setDetailTab] = useState<RoleFileSection>('tasks');

  // 双模式切换 ('visual' | 'yaml')
  const [preferredMode, setDetailMode] = useState<'visual' | 'yaml'>('visual');

  // 4 个目录的多文件列表、当前激活文件及各文件草稿状态
  const [roleFilesBySection, setRoleFilesBySection] = useState<Record<RoleFileSection, RoleFileEntry[]>>(fallbackEntriesFromDetail);
  const [activeFileBySection, setActiveFileBySection] = useState<Record<RoleFileSection, string>>({
    tasks: 'main.yml',
    vars: 'main.yml',
    handlers: 'main.yml',
    templates: 'main.j2',
  });
  const [fileDrafts, setFileDrafts] = useState<Record<string, { savedContent: string; draftContent: string; missing?: boolean }>>({});
  const [multiFileAvailable, setMultiFileAvailable] = useState(false);
  const [loadingSectionFile, setLoadingSectionFile] = useState(false);

  // 4 个配置文件的 YAML/文本草稿（当前活跃文件）
  const [tasksDraft, setTasksDraft] = useState('');
  const [varsDraft, setVarsDraft] = useState('');
  const [handlersDraft, setHandlersDraft] = useState('');
  const [templatesDraft, setTemplatesDraft] = useState('');

  // 结构化编排模型
  const [tasksList, setTasksList] = useState<TaskItem[]>([]);
  const [varsObject, setVarsObject] = useState<Record<string, any>>({});
  const [handlersList, setHandlersList] = useState<TaskItem[]>([]);

  // 语法合法性状态
  const [tasksValid, setTasksValid] = useState(true);
  const [varsValid, setVarsValid] = useState(true);
  const [handlersValid, setHandlersValid] = useState(true);
  const [tasksError, setTasksError] = useState('');
  const [varsError, setVarsError] = useState('');
  const [handlersError, setHandlersError] = useState('');

  // 任务抽屉状态
  const [isDrawerOpen, setIsDrawerOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<TaskItem | null>(null);
  const [drawerTarget, setDrawerTarget] = useState<'tasks' | 'handlers'>('tasks');

  // 新建角色模态框状态
  const [showCreateModal, setShowCreateModal] = useState(destination?.create ?? false);
  const [newRoleProject, setNewRoleProject] = useState<number | null>(destination?.projectId ?? null);
  const [copySource, setCopySource] = useState<Role | null>(null);
  const [newRoleName, setNewRoleName] = useState('');
  const [initPresetFiles, setInitPresetFiles] = useState(true);

  // 通用应用内确认弹窗状态
  const [confirmState, setConfirmState] = useState<{
    title: string;
    message: string;
    confirmLabel?: string;
    danger?: boolean;
    onConfirm: () => Promise<void> | void;
  } | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);

  // 保存中状态
  const [saving, setSaving] = useState(false);
  // 首次编辑基线（四项入口文件）与保存冲突状态
  const [roleBaseFiles, setRoleBaseFiles] = useState<{ roleKey: string; files: RoleFiles } | null>(null);
  const [batchConflict, setBatchConflict] = useState<{ key: string; changes: RoleFileChange[] } | null>(null);
  const [roleConflict, setRoleConflict] = useState<{ roleKey: string; current: RoleFiles } | null>(null);

  const loadRoles = async (select?: string) => {
    setLoading(true);
    try {
      const [shared, projectList] = await Promise.all([api.roles.list(), api.projects.list()]);
      const projects = projectList ?? [];
      const scanned = await Promise.allSettled(projects.map(project => api.projects.listProjectRoles(project.id)));
      const projectRoles: ManagedRole[] = [];
      const unreadable: number[] = [];
      scanned.forEach((result, index) => {
        const project = projects[index];
        if (result.status === 'rejected') {
          unreadable.push(project.id);
          return;
        }
        for (const [name, tasks_path] of Object.entries(result.value)) {
          projectRoles.push({ id: 0, projectId: project.id, name, tasks_path, vars_path: '' });
        }
      });
      const list = [...(shared ?? []), ...projectRoles];
      setProjects(projects);
      setRoles(list);
      setUnreadableProjects(unreadable);
      setSelectedRoleKey(previous => {
        const preferred = select ?? previous;
        return list.some(role => roleKey(role) === preferred) ? preferred : (list[0] ? roleKey(list[0]) : null);
      });
    } catch (error) {
      showToast(t('roles.listLoadFailed') + ' · ' + String(error), 'error');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadRoles(destination?.roleName ? `project:${destination.projectId}:${destination.roleName}` : undefined);
  }, []);

  const currentSelectedRole = roles.find(role => roleKey(role) === selectedRoleKey);
  const selectedProject = projects.find(project => project.id === currentSelectedRole?.projectId);
  const { plugins: projectPlugins } = useProjectPluginCatalogue(selectedProject?.id, isDrawerOpen);
  const activeYaml = detailTab === 'tasks' ? tasksDraft : detailTab === 'handlers' ? handlersDraft : detailTab === 'vars' ? varsDraft : '';
  const visualError = useMemo(() => visualYamlError(activeYaml), [activeYaml]);
  const activeValid = detailTab === 'tasks' ? tasksValid : detailTab === 'handlers' ? handlersValid : varsValid;
  const detailMode = visualError || !activeValid ? 'yaml' : preferredMode;
  const detailReady = selectedRoleKey !== null && selectedRoleKey === loadedRoleKey;

  const applySectionContentToState = (section: RoleFileSection, txt: string) => {
    if (section === 'tasks') {
      setTasksDraft(txt);
      try {
        setTasksList(parseTasksYaml(txt));
        setTasksValid(true);
        setTasksError('');
      } catch (error) {
        setTasksValid(false);
        setTasksError(error instanceof Error ? error.message : String(error));
      }
      return;
    }
    if (section === 'vars') {
      setVarsDraft(txt);
      try {
        const documents = yaml.loadAll(txt);
        const [raw] = documents;
        if (documents.length > 1 || (raw !== undefined && !isMapping(raw))) throw new Error('变量文件必须是 YAML 映射');
        setVarsObject(raw ?? {});
        setVarsValid(true);
        setVarsError('');
      } catch (error) {
        setVarsValid(false);
        setVarsError(error instanceof Error ? error.message : String(error));
      }
      return;
    }
    if (section === 'handlers') {
      setHandlersDraft(txt);
      try {
        setHandlersList(parseTasksYaml(txt));
        setHandlersValid(true);
        setHandlersError('');
      } catch (error) {
        setHandlersValid(false);
        setHandlersError(error instanceof Error ? error.message : String(error));
      }
      return;
    }
    setTemplatesDraft(txt);
  };

  const updateActiveFileDraft = (section: RoleFileSection, relPath: string, txt: string) => {
    const key = roleDraftKey(section, relPath);
    setFileDrafts((previous) => {
      const existing = previous[key];
      return {
        ...previous,
        [key]: {
          missing: existing?.missing,
          savedContent: existing ? existing.savedContent : txt,
          draftContent: txt,
        },
      };
    });
  };

  const readRoleFileContent = async (role: ManagedRole, section: RoleFileSection, relPath: string): Promise<string> => {
    if (role.projectId) {
      return await api.roles.readProjectFile(role.projectId, role.name, section, relPath);
    }
    return await api.roles.readPublicFile(role.id, section, relPath);
  };

  const saveRoleFileContent = async (
    role: ManagedRole,
    section: RoleFileSection,
    relPath: string,
    content: string,
    createOnly: boolean,
  ): Promise<void> => {
    if (role.projectId) {
      await api.roles.saveProjectFile(role.projectId, role.name, section, relPath, content, createOnly);
    } else {
      await api.roles.savePublicFile(role.id, section, relPath, content, createOnly);
    }
  };

  const refreshRoleFileEntries = async (role: ManagedRole): Promise<Record<RoleFileSection, RoleFileEntry[]>> => {
    const entries = await (role.projectId
      ? api.roles.listProjectFiles(role.projectId, role.name)
      : api.roles.listPublicFiles(role.id)
    ).catch(() => [] as RoleFileEntry[]);

    const grouped: Record<RoleFileSection, RoleFileEntry[]> = {
      tasks: [],
      vars: [],
      handlers: [],
      templates: [],
    };
    for (const entry of entries) {
      if (ROLE_SECTIONS.includes(entry.section)) {
        grouped[entry.section].push(entry);
      }
    }
    for (const section of ROLE_SECTIONS) {
      if (grouped[section].length === 0) {
        grouped[section] = [{ section, path: defaultEntryPathForSection(section), is_entry: true }];
      }
    }
    setRoleFilesBySection(grouped);
    return grouped;
  };

  useEffect(() => {
    if (!currentSelectedRole) return;
    const role = currentSelectedRole;
    let active = true;
    setLoadedRoleKey(null);

    const detailReq = role.projectId ? api.roles.getProjectRole(role.projectId, role.name) : api.roles.getDetail(role.id);
    const filesReq = (role.projectId
      ? api.roles.listProjectFiles(role.projectId, role.name)
      : api.roles.listPublicFiles(role.id)
    );

    Promise.all([detailReq, filesReq]).then(async ([detail, rawEntries]) => {
      if (!active || !detail) return;
      const hasMulti = rawEntries.length > 0;
      setMultiFileAvailable(hasMulti);

      const grouped: Record<RoleFileSection, RoleFileEntry[]> = {
        tasks: [],
        vars: [],
        handlers: [],
        templates: [],
      };
      for (const entry of rawEntries) {
        if (ROLE_SECTIONS.includes(entry.section)) {
          grouped[entry.section].push(entry);
        }
      }
      for (const section of ROLE_SECTIONS) {
        if (grouped[section].length === 0) {
          grouped[section] = [{ section, path: defaultEntryPathForSection(section), is_entry: true }];
        }
      }

      const initialActive: Record<RoleFileSection, string> = {
        tasks: (grouped.tasks.find((e) => e.is_entry) ?? grouped.tasks[0]).path,
        vars: (grouped.vars.find((e) => e.is_entry) ?? grouped.vars[0]).path,
        handlers: (grouped.handlers.find((e) => e.is_entry) ?? grouped.handlers[0]).path,
        templates: (grouped.templates.find((e) => e.is_entry) ?? grouped.templates[0]).path,
      };

      const fallbackContent: Record<RoleFileSection, string> = {
        tasks: detail.tasks_content || '',
        vars: detail.vars_content || '',
        handlers: detail.handlers_content || '',
        templates: detail.templates_content || '',
      };

      const loadedContent: Record<RoleFileSection, string> = { ...fallbackContent };
      if (hasMulti) {
        await Promise.all(
          ROLE_SECTIONS.map(async (section) => {
            if (rawEntries.some(e => e.section === section && e.path === initialActive[section])) {
              loadedContent[section] = await readRoleFileContent(role, section, initialActive[section]);
            } else {
              loadedContent[section] = '';
            }
          }),
        );
      }

      if (!active) return;
      setRoleFilesBySection(grouped);
      setActiveFileBySection(initialActive);
      setBatchConflict(null);
      setFileDrafts(Object.fromEntries(ROLE_SECTIONS.map(section => [
        roleDraftKey(section, initialActive[section]),
        {
          savedContent: loadedContent[section], draftContent: loadedContent[section],
          missing: !rawEntries.some(e => e.section === section && e.path === initialActive[section]),
        },
      ])));
      setRoleNameDraft(role.name);
      setRoleBaseFiles({
        roleKey: roleKey(role),
        files: {
          tasks_content: loadedContent.tasks,
          vars_content: loadedContent.vars,
          handlers_content: loadedContent.handlers,
          templates_content: loadedContent.templates,
        },
      });
      setRoleConflict(null);
      for (const section of ROLE_SECTIONS) {
        applySectionContentToState(section, loadedContent[section]);
      }
      setLoadedRoleKey(roleKey(role));
    }).catch(error => {
      if (active) showToast(t('roles.detailLoadFailed') + ' · ' + String(error), 'error');
    });
    return () => { active = false; };
  }, [currentSelectedRole?.id, currentSelectedRole?.projectId, currentSelectedRole?.name]);

  const filteredRoles = useMemo(() => {
    const search = searchQuery.trim().toLowerCase();
    if (!search) return roles;
    return roles.filter(role => role.name.toLowerCase().includes(search) ||
      projects.some(project => project.id === role.projectId && project.name.toLowerCase().includes(search)));
  }, [roles, projects, searchQuery]);

  const startCreate = () => {
    setCopySource(null);
    setNewRoleName('');
    setNewRoleProject(null);
    setShowCreateModal(true);
  };

  const startCopy = (role: Role) => {
    setCopySource(role);
    setNewRoleProject(projects[0]?.id ?? null);
    setShowCreateModal(true);
  };

  // ==================== 双模式实时同步操作处理器 ====================

  // A. 任务编辑处理 (Tasks)
  const handleUpdateTasksVisual = (newTasks: TaskItem[]) => {
    setTasksList(newTasks);
    const yamlStr = dumpTasksYaml(newTasks);
    setTasksDraft(yamlStr);
    setTasksValid(true);
    setTasksError('');
    updateActiveFileDraft('tasks', activeFileBySection.tasks, yamlStr);
  };

  const handleTasksYamlChange = (txt: string) => {
    applySectionContentToState('tasks', txt);
    updateActiveFileDraft('tasks', activeFileBySection.tasks, txt);
  };

  // B. 变量编辑处理 (Vars)
  const handleUpdateVarsVisual = (newVars: Record<string, any>) => {
    setVarsObject(newVars);
    try {
      const yamlStr = yaml.dump(newVars, { indent: 2, lineWidth: -1 });
      setVarsDraft(yamlStr);
      setVarsValid(true);
      setVarsError('');
      updateActiveFileDraft('vars', activeFileBySection.vars, yamlStr);
    } catch {
      // 忽略序列化轻微异常
    }
  };

  const handleVarsYamlChange = (txt: string) => {
    applySectionContentToState('vars', txt);
    updateActiveFileDraft('vars', activeFileBySection.vars, txt);
  };

  // C. 事件处理器编辑处理 (Handlers)
  const handleUpdateHandlersVisual = (newHandlers: TaskItem[]) => {
    setHandlersList(newHandlers);
    const yamlStr = dumpTasksYaml(newHandlers);
    setHandlersDraft(yamlStr);
    setHandlersValid(true);
    setHandlersError('');
    updateActiveFileDraft('handlers', activeFileBySection.handlers, yamlStr);
  };

  const handleHandlersYamlChange = (txt: string) => {
    applySectionContentToState('handlers', txt);
    updateActiveFileDraft('handlers', activeFileBySection.handlers, txt);
  };

  // D. 模板编辑处理 (Templates)
  const handleTemplatesChange = (txt: string) => {
    setTemplatesDraft(txt);
    updateActiveFileDraft('templates', activeFileBySection.templates, txt);
  };

  const handleInsertTemplateVar = (varName: string) => {
    const placeholder = `{{ ${varName} }}`;
    const next = templatesDraft ? templatesDraft + ' ' + placeholder : placeholder;
    setTemplatesDraft(next);
    updateActiveFileDraft('templates', activeFileBySection.templates, next);
    showToast(`已插入模板变量占位符: ${placeholder}`, 'info');
  };

  // 模式切换
  const handleToggleMode = (targetMode: 'visual' | 'yaml') => {
    if (targetMode === 'visual' && visualError) return showToast(visualError, 'warning');
    if (targetMode === 'visual') {
      // 从 YAML 切换到 可视化前检查语法
      if (detailTab === 'tasks' && !tasksValid) {
        showToast('当前 Tasks YAML 存在语法错误，请修复后再切换到可视化模式', 'warning');
        return;
      }
      if (detailTab === 'vars' && !varsValid) {
        showToast('当前 Vars YAML 存在语法错误，请修复后再切换到可视化模式', 'warning');
        return;
      }
      if (detailTab === 'handlers' && !handlersValid) {
        showToast('当前 Handlers YAML 存在语法错误，请修复后再切换到可视化模式', 'warning');
        return;
      }
    }
    setDetailMode(targetMode);
    showToast(`已切换至【${targetMode === 'visual' ? '🎨 任务编排模式' : '📝 YAML 配置模式'}】，数据已保持实时同步`, 'info');
  };

  // 任务抽屉打开与保存
  const handleOpenTaskDrawer = (task: TaskItem | null, target: 'tasks' | 'handlers') => {
    setDrawerTarget(target);
    setEditingTask(task);
    setIsDrawerOpen(true);
  };

  const handleSaveDrawerTask = (task: TaskItem) => {
    if (drawerTarget === 'tasks') {
      let updated: TaskItem[];
      if (editingTask) {
        updated = tasksList.map((t) => (t.id === editingTask.id ? task : t));
        showToast('任务草稿已更新，请保存角色', 'info');
      } else {
        updated = [...tasksList, task];
        showToast('任务已加入草稿，请保存角色', 'info');
      }
      handleUpdateTasksVisual(updated);
    } else {
      let updated: TaskItem[];
      if (editingTask) {
        updated = handlersList.map((t) => (t.id === editingTask.id ? task : t));
        showToast('处理器草稿已更新，请保存角色', 'info');
      } else {
        updated = [...handlersList, task];
        showToast('处理器已加入草稿，请保存角色', 'info');
      }
      handleUpdateHandlersVisual(updated);
    }
    setIsDrawerOpen(false);
    setEditingTask(null);
  };

  const handleMoveTask = (from: number, to: number) => {
    if (detailTab === 'tasks') {
      const next = reorderTasks(tasksList, from, to);
      if (next !== tasksList) handleUpdateTasksVisual(next);
    } else if (detailTab === 'handlers') {
      const next = reorderTasks(handlersList, from, to);
      if (next !== handlersList) handleUpdateHandlersVisual(next);
    }
  };
  const taskOrder = useTaskRowOrder(
    `${selectedRoleKey}:${detailTab}:${activeFileBySection[detailTab]}:${detailMode}`, handleMoveTask,
  );

  const handleDeleteTask = (index: number, target: 'tasks' | 'handlers') => {
    const list = target === 'tasks' ? [...tasksList] : [...handlersList];
    const removed = list.splice(index, 1);
    if (target === 'tasks') {
      handleUpdateTasksVisual(list);
      showToast(`已移除任务「${removed[0]?.name || ''}」`, 'info');
    } else {
      handleUpdateHandlersVisual(list);
      showToast(`已移除事件处理器「${removed[0]?.name || ''}」`, 'info');
    }
  };

  const isFileDirty = (section: RoleFileSection, relPath: string): boolean => {
    const entry = fileDrafts[roleDraftKey(section, relPath)];
    return Boolean(entry && entry.draftContent !== entry.savedContent);
  };

  const hasAnyDirtyRoleDraft = (): boolean => {
    if (currentSelectedRole && !currentSelectedRole.projectId && roleNameDraft.trim() !== currentSelectedRole.name) {
      return true;
    }
    return Object.values(fileDrafts).some((entry) => entry.draftContent !== entry.savedContent);
  };

  const performSwitchSectionFile = async (section: RoleFileSection, targetPath: string, discardCurrent: boolean) => {
    if (!currentSelectedRole) return;
    const currentKey = roleDraftKey(section, activeFileBySection[section]);
    const targetKey = roleDraftKey(section, targetPath);
    const openFile = (target: { savedContent: string; draftContent: string }) => {
      setFileDrafts((previous) => {
        const next = { ...previous, [targetKey]: target };
        const current = previous[currentKey];
        if (discardCurrent && current) {
          next[currentKey] = { ...current, draftContent: current.savedContent };
        }
        return next;
      });
      setActiveFileBySection((previous) => ({ ...previous, [section]: targetPath }));
      applySectionContentToState(section, target.draftContent);
    };

    const cached = fileDrafts[targetKey];
    if (cached) {
      openFile(cached);
      return;
    }

    setLoadingSectionFile(true);
    try {
      const content = await readRoleFileContent(currentSelectedRole, section, targetPath);
      openFile({ savedContent: content, draftContent: content });
    } catch (error) {
      showToast(t('roles.fileOperationFailed', { error: String(error) }), 'error');
    } finally {
      setLoadingSectionFile(false);
    }
  };

  const handleSelectSectionFile = (section: RoleFileSection, item: FileSwitchItem) => {
    const currentPath = activeFileBySection[section];
    if (item.path === currentPath) return;
    if (isFileDirty(section, currentPath)) {
      setConfirmState({
        title: t('fileSwitch.unsavedSwitchTitle'),
        message: t('fileSwitch.unsavedSwitchMessage'),
        confirmLabel: t('fileSwitch.discardAndSwitch'),
        danger: true,
        onConfirm: async () => {
          setConfirmState(null);
          await performSwitchSectionFile(section, item.path, true);
        },
      });
      return;
    }
    void performSwitchSectionFile(section, item.path, false);
  };

  const handleCreateRoleFile = async (section: RoleFileSection, relPath: string) => {
    if (!currentSelectedRole) return;
    const initialContent = defaultContentForNewRoleFile(section, relPath);
    await saveRoleFileContent(currentSelectedRole, section, relPath, initialContent, true);
    setMultiFileAvailable(true);
    await refreshRoleFileEntries(currentSelectedRole);
    const key = roleDraftKey(section, relPath);
    setFileDrafts((previous) => ({
      ...previous,
      [key]: { savedContent: initialContent, draftContent: initialContent },
    }));
    setActiveFileBySection((previous) => ({ ...previous, [section]: relPath }));
    applySectionContentToState(section, initialContent);
    showToast(t('roles.fileCreated', { path: relPath }), 'success');
  };

  const handleRenameRoleFile = async (section: RoleFileSection, item: FileSwitchItem, newPath: string) => {
    if (!currentSelectedRole || isProtectedRoleEntryFile(section, item.path, item.isEntry)) return;
    if (currentSelectedRole.projectId) {
      await api.roles.renameProjectFile(currentSelectedRole.projectId, currentSelectedRole.name, section, item.path, newPath);
    } else {
      await api.roles.renamePublicFile(currentSelectedRole.id, section, item.path, newPath);
    }
    await refreshRoleFileEntries(currentSelectedRole);
    const oldKey = roleDraftKey(section, item.path);
    const newKey = roleDraftKey(section, newPath);
    setFileDrafts((previous) => {
      const next = { ...previous };
      if (next[oldKey]) {
        next[newKey] = next[oldKey];
        delete next[oldKey];
      }
      return next;
    });
    if (activeFileBySection[section] === item.path) {
      setActiveFileBySection((previous) => ({ ...previous, [section]: newPath }));
    }
    showToast(t('roles.fileRenamed', { path: newPath }), 'success');
  };

  const handleDeleteRoleFile = async (section: RoleFileSection, item: FileSwitchItem) => {
    if (!currentSelectedRole || isProtectedRoleEntryFile(section, item.path, item.isEntry)) return;
    if (currentSelectedRole.projectId) {
      await api.roles.deleteProjectFile(currentSelectedRole.projectId, currentSelectedRole.name, section, item.path);
    } else {
      await api.roles.deletePublicFile(currentSelectedRole.id, section, item.path);
    }
    const deletedKey = roleDraftKey(section, item.path);
    setFileDrafts((previous) => {
      const next = { ...previous };
      delete next[deletedKey];
      return next;
    });
    const grouped = await refreshRoleFileEntries(currentSelectedRole);
    const fallbackEntry = grouped[section].find((e) => e.is_entry) ?? grouped[section][0];
    if (fallbackEntry) {
      await performSwitchSectionFile(section, fallbackEntry.path, false);
    }
    showToast(t('roles.fileDeleted', { path: item.path }), 'info');
  };

  const handleJumpRoleIncludeTask = (rawIncludeFile: string) => {
    const resolved = resolveRoleIncludeTaskPath(activeFileBySection.tasks, rawIncludeFile);
    if (!resolved) {
      showToast(t('projects.includePathInvalid'), 'warning');
      return;
    }
    const existing = roleFilesBySection.tasks.find((entry) => entry.path === resolved);
    if (existing) {
      handleSelectSectionFile('tasks', {
        id: existing.path,
        label: existing.path,
        path: existing.path,
        isEntry: isProtectedRoleEntryFile('tasks', existing.path, existing.is_entry),
      });
      return;
    }
    setConfirmState({
      title: t('fileSwitch.createMissingTitle'),
      message: t('fileSwitch.createMissingMessage', { path: resolved }),
      confirmLabel: t('fileSwitch.createAndOpen'),
      onConfirm: async () => {
        try {
          await handleCreateRoleFile('tasks', resolved);
          setConfirmState(null);
        } catch (error) {
          showToast(t('roles.fileOperationFailed', { error: String(error) }), 'error');
          setConfirmState(null);
        }
      },
    });
  };

  const collectEntryRoleFiles = (): RoleFiles => ({
    tasks_content: tasksDraft,
    vars_content: varsDraft,
    handlers_content: handlersDraft,
    templates_content: templatesDraft,
  });

  const showRoleConflict = async (role: ManagedRole) => {
    if (!role.projectId) return;
    try {
      const current = await api.roles.getProjectRole(role.projectId, role.name);
      setRoleConflict({ roleKey: roleKey(role), current });
      showToast(t('editConflict.detected'), 'warning');
    } catch (error) {
      showToast(t('editConflict.readFailed', { error: String(error) }), 'error');
    }
  };

  const reloadRoleConflict = async () => {
    if (!currentSelectedRole?.projectId || !roleConflict || saving) return;
    const role = currentSelectedRole;
    const projectId = role.projectId;
    if (!projectId || roleConflict.roleKey !== roleKey(role)) return;
    setSaving(true);
    try {
      const current = await api.roles.getProjectRole(projectId, role.name);
      const contents: Record<RoleFileSection, string> = {
        tasks: current.tasks_content || '',
        vars: current.vars_content || '',
        handlers: current.handlers_content || '',
        templates: current.templates_content || '',
      };
      setFileDrafts(previous => {
        const next = { ...previous };
        for (const section of ROLE_SECTIONS) {
          const key = roleDraftKey(section, activeFileBySection[section]);
          next[key] = { savedContent: contents[section], draftContent: contents[section] };
        }
        return next;
      });
      for (const section of ROLE_SECTIONS) {
        applySectionContentToState(section, contents[section]);
      }
      setRoleNameDraft(role.name);
      setRoleBaseFiles({ roleKey: roleKey(role), files: current });
      setRoleConflict(null);
      showToast(t('editConflict.reloaded'), 'success');
    } catch (error) {
      showToast(t('editConflict.readFailed', { error: String(error) }), 'error');
    } finally {
      setSaving(false);
    }
  };

  const overwriteRoleConflict = async () => {
    if (!currentSelectedRole?.projectId || !roleConflict || saving) return;
    const role = currentSelectedRole;
    const conflict = roleConflict;
    if (conflict.roleKey !== roleKey(role)) return;
    if (!tasksValid || !varsValid || !handlersValid) {
      showToast('当前有配置文件存在 YAML 语法错误，请修正后再保存', 'error');
      return;
    }
    const files = collectEntryRoleFiles();
    const checks: Array<[string, RoleFileSection, string]> = [
      ['tasks/main.yml', 'tasks', files.tasks_content],
      ['vars/main.yml', 'vars', files.vars_content],
      ['handlers/main.yml', 'handlers', files.handlers_content],
    ];
    for (const [label, section, content] of checks) {
      const check = validateSectionContent(section, content);
      if (!check.valid) {
        showToast(`${label}: ${check.error}`, 'error');
        return;
      }
    }
    setSaving(true);
    try {
      try { await api.projects.validateDraft('tasks', files.tasks_content); }
      catch (error) { throw new Error('tasks/main.yml: ' + String(error)); }
      try { await api.projects.validateDraft('tasks', files.handlers_content); }
      catch (error) { throw new Error('handlers/main.yml: ' + String(error)); }
      // Re-read first; overwrite only against the baseline the user just reviewed.
      const latest = await api.roles.getProjectRole(role.projectId!, role.name);
      if (!roleFilesEqual(latest, conflict.current)) {
        setRoleConflict({ roleKey: roleKey(role), current: latest });
        showToast(t('editConflict.changedAgain'), 'warning');
        return;
      }
      await api.roles.saveProjectRoleIfCurrent(role.projectId!, role.name, files, latest);
      setFileDrafts(previous => {
        const next = { ...previous };
        for (const key of Object.keys(next)) {
          next[key] = { savedContent: next[key].draftContent, draftContent: next[key].draftContent };
        }
        return next;
      });
      setRoleBaseFiles({ roleKey: roleKey(role), files });
      setRoleConflict(null);
      showToast(t('roles.saveRoleSuccess'), 'success');
    } catch (error) {
      if (isProjectEditConflict(error)) {
        try {
          const latest = await api.roles.getProjectRole(role.projectId!, role.name);
          setRoleConflict({ roleKey: roleKey(role), current: latest });
          showToast(t('editConflict.changedAgain'), 'warning');
        } catch (readError) {
          showToast(t('editConflict.readFailed', { error: String(readError) }), 'error');
        }
        return;
      }
      showToast(t('roles.saveFailed') + (error instanceof Error ? error.message : String(error)), 'error');
    } finally {
      setSaving(false);
    }
  };

  // Only refresh files in the conflicting batch. Unrelated drafts keep their own baselines.
  const readBatch = async (role: ManagedRole, changes: RoleFileChange[]) => {
    const entries = role.projectId
      ? await api.roles.listProjectFiles(role.projectId, role.name)
      : await api.roles.listPublicFiles(role.id);
    return Promise.all(changes.map(async change => {
      const missing = !entries.some(e => e.section === change.section && e.path === change.path);
      const base = missing ? '' : await readRoleFileContent(role, change.section, change.path);
      return { ...change, base, missing };
    }));
  };

  const reloadBatch = async () => {
    if (!currentSelectedRole || !batchConflict || saving || roleKey(currentSelectedRole) !== batchConflict.key) return;
    setSaving(true);
    try {
      const current = await readBatch(currentSelectedRole, batchConflict.changes);
      const next = { ...fileDrafts };
      for (const { section, path, base, missing } of current) {
        next[roleDraftKey(section, path)] = { savedContent: base, draftContent: base, missing };
        if (activeFileBySection[section] === path) applySectionContentToState(section, base);
      }
      setFileDrafts(next);
      setBatchConflict(null);
      showToast(t('editConflict.reloaded'), 'success');
    } catch (error) {
      showToast(t('editConflict.readFailed', { error: String(error) }), 'error');
    } finally {
      setSaving(false);
    }
  };

  const handleSaveAll = async (confirmed?: RoleFileChange[]) => {
    if (!currentSelectedRole || !detailReady) return;
    const name = roleNameDraft.trim();
    if (!name) {
      showToast('角色名称不能为空', 'error');
      return;
    }

    if (!tasksValid || !varsValid || !handlersValid) {
      showToast('当前有配置文件存在 YAML 语法错误，请修正后再保存', 'error');
      return;
    }

    const dirtyEntries = Object.entries(fileDrafts)
      .filter(([, draft]) => draft.draftContent !== draft.savedContent)
      .map(([key, draft]) => {
        const sep = key.indexOf(':');
        return {
          key,
          section: key.slice(0, sep) as RoleFileSection,
          relPath: key.slice(sep + 1),
          draftContent: draft.draftContent,
        };
      });

    for (const item of dirtyEntries) {
      const check = validateSectionContent(item.section, item.draftContent);
      if (!check.valid) {
        showToast(`${item.section}/${item.relPath}: ${check.error}`, 'error');
        return;
      }
    }

    setSaving(true);
    try {
      // Preflight the complete batch before writing its first file.
      const checkTasks = async (path: string, source: string) => {
        try { await api.projects.validateDraft('tasks', source); }
        catch (error) { throw new Error(path + ': ' + String(error)); }
      };
      if (multiFileAvailable) {
        for (const item of dirtyEntries) {
          if (item.section === 'tasks' || item.section === 'handlers') {
            await checkTasks(item.section + '/' + item.relPath, item.draftContent);
          }
        }
      } else {
        await checkTasks('tasks', tasksDraft);
        await checkTasks('handlers', handlersDraft);
      }
      const nameChanged = !currentSelectedRole.projectId && name !== currentSelectedRole.name;
      if (multiFileAvailable) {
        if (dirtyEntries.length) {
          const changes = dirtyEntries.map(({ key, section, relPath, draftContent }) => ({
            section, path: relPath, content: draftContent,
            base: fileDrafts[key].savedContent, missing: Boolean(fileDrafts[key].missing),
          }));
          const role = currentSelectedRole;
          if (confirmed && (confirmed.length !== changes.length || changes.some((item, i) =>
            item.path !== confirmed[i].path || item.section !== confirmed[i].section || item.content !== confirmed[i].content
          ))) {
            setBatchConflict(null);
            showToast(t('editConflict.changedAgain'), 'warning');
            return;
          }
          try {
            // The backend compares the exact versions displayed in the dialog again under lock.
            await api.roles.saveRoleChanges(role.id, role.projectId, role.name, confirmed ?? changes);
            setBatchConflict(null);
          } catch (error) {
            if (!isProjectEditConflict(error)) throw error;
            const current = await readBatch(role, changes);
            setBatchConflict({ key: roleKey(role), changes: current });
            showToast(t(confirmed ? 'editConflict.changedAgain' : 'editConflict.detected'), 'warning');
            return;
          }
        }
        if (nameChanged) {
          await api.roles.update(currentSelectedRole.id, { id: currentSelectedRole.id, name });
        }
        if (dirtyEntries.length > 0) {
          setFileDrafts((previous) => {
            const next = { ...previous };
            for (const item of dirtyEntries) {
              if (next[item.key]) {
                next[item.key] = { savedContent: item.draftContent, draftContent: item.draftContent };
              }
            }
            return next;
          });
        }
        if (nameChanged) {
          await loadRoles(roleKey(currentSelectedRole));
        }
        showToast(
          dirtyEntries.length > 1
            ? t('roles.saveMultiSuccess', { count: dirtyEntries.length })
            : t('roles.saveRoleSuccess'),
          'success',
        );
      } else {
        const role = currentSelectedRole;
        const key = roleKey(role);
        const files = collectEntryRoleFiles();
        if (role.projectId) {
          const baseFiles = roleBaseFiles?.roleKey === key ? roleBaseFiles.files : files;
          try {
            await api.roles.saveProjectRoleIfCurrent(role.projectId, role.name, files, baseFiles);
            setRoleBaseFiles({ roleKey: key, files });
            setRoleConflict(null);
          } catch (error) {
            if (isProjectEditConflict(error)) {
              await showRoleConflict(role);
              return;
            }
            throw error;
          }
        } else {
          await api.roles.saveWithFiles({ id: role.id, name }, tasksDraft, varsDraft, handlersDraft, templatesDraft);
          await loadRoles(key);
        }
        setFileDrafts((previous) => {
          const next = { ...previous };
          for (const key of Object.keys(next)) {
            next[key] = { savedContent: next[key].draftContent, draftContent: next[key].draftContent };
          }
          return next;
        });
        showToast(t('roles.saveRoleSuccess'), 'success');
      }
    } catch (err: any) {
      showToast(t('roles.saveFailed') + (err?.message || err), 'error');
    } finally {
      setSaving(false);
    }
  };

  // 删除角色（使用应用内确认弹窗替代 window.confirm）
  const handleDeleteRole = () => {
    if (!currentSelectedRole || currentSelectedRole.projectId) return;
    const targetRole = currentSelectedRole;
    setConfirmState({
      title: t('roles.deleteConfirmTitle'),
      message: t('roles.confirmDelete', { name: targetRole.name }),
      confirmLabel: t('roles.delete'),
      danger: true,
      onConfirm: async () => {
        try {
          await api.roles.delete(targetRole.id);
          setConfirmState(null);
          showToast(t('roles.deletedSuccess'), 'success');
          await loadRoles();
        } catch (err: any) {
          setConfirmState(null);
          showToast('删除角色失败: ' + (err?.message || err), 'error');
        }
      },
    });
  };

  const handleCreateRoleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = (copySource?.name ?? newRoleName).trim();
    if (!name || (copySource && newRoleProject === null)) return;

    setSaving(true);
    try {
      const files: RoleFiles = {
        tasks_content: initPresetFiles ? DEFAULT_TASKS_TEMPLATE : '# tasks/main.yml\n',
        vars_content: initPresetFiles ? DEFAULT_VARS_TEMPLATE : '# vars/main.yml\n',
        handlers_content: initPresetFiles ? DEFAULT_HANDLERS_TEMPLATE : '# handlers/main.yml\n',
        templates_content: initPresetFiles ? DEFAULT_TEMPLATES_TEMPLATE : '# templates/main.j2\n',
      };
      let selection: string;
      if (newRoleProject !== null) {
        const project = newRoleProject;
        if (copySource) {
          await api.roles.copyToProject(project, copySource.id);
        } else {
          await api.roles.saveProjectRole(project, name, true, files);
        }
        selection = `project:${project}:${name}`;
      } else {
        const id = await api.roles.saveWithFiles({ name }, files.tasks_content, files.vars_content, files.handlers_content, files.templates_content);
        selection = `public:${id}`;
      }
      showToast(t(copySource ? 'roles.copyDone' : 'roles.createDone', { name }), 'success');
      setShowCreateModal(false);
      setNewRoleName('');
      await loadRoles(selection);
    } catch (error) {
      showToast(t(copySource ? 'roles.copyFailed' : 'roles.createFailed') + ' · ' + String(error), 'error');
    } finally {
      setSaving(false);
    }
  };

  const handleSelectRoleFromList = (targetKey: string) => {
    if (targetKey === selectedRoleKey || saving) return;
    if (hasAnyDirtyRoleDraft()) {
      setConfirmState({
        title: t('fileSwitch.unsavedSwitchTitle'),
        message: t('roles.switchRoleDiscardMsg'),
        confirmLabel: t('fileSwitch.discardAndSwitch'),
        danger: true,
        onConfirm: () => {
          setConfirmState(null);
          setSelectedRoleKey(targetKey);
        },
      });
      return;
    }
    setSelectedRoleKey(targetKey);
  };

  const renderRole = (role: ManagedRole) => {
    const key = roleKey(role);
    const selected = key === selectedRoleKey;
    return (
      <button key={key} type="button" className="role-list-item" aria-pressed={selected}
        disabled={saving} onClick={() => handleSelectRoleFromList(key)} title={role.tasks_path}>
        {role.name}
      </button>
    );
  };

  // 填入当前 Tab 的默认规范模板
  const handleFillTabTemplate = () => {
    if (detailTab === 'tasks') {
      handleTasksYamlChange(DEFAULT_TASKS_TEMPLATE);
      showToast('已填入任务定义 (Tasks) 规范模板', 'info');
    } else if (detailTab === 'vars') {
      handleVarsYamlChange(DEFAULT_VARS_TEMPLATE);
      showToast('已填入角色变量 (Vars) 规范模板', 'info');
    } else if (detailTab === 'handlers') {
      handleHandlersYamlChange(DEFAULT_HANDLERS_TEMPLATE);
      showToast('已填入事件处理器 (Handlers) 规范模板', 'info');
    } else if (detailTab === 'templates') {
      handleTemplatesChange(DEFAULT_TEMPLATES_TEMPLATE);
      showToast('已填入渲染模板 (Templates) 规范模板', 'info');
    }
  };

  const renderSectionFileBar = (section: RoleFileSection) => {
    const entries = roleFilesBySection[section] || [];
    const items: FileSwitchItem[] = entries.map((entry) => {
      const protectedEntry = isProtectedRoleEntryFile(section, entry.path, entry.is_entry);
      return {
        id: entry.path,
        label: entry.path,
        path: entry.path,
        title: `${section}/${entry.path}`,
        isEntry: protectedEntry,
        dirty: isFileDirty(section, entry.path),
        canRename: !protectedEntry,
        canDelete: !protectedEntry,
      };
    });

    const createTitleMap: Record<RoleFileSection, string> = {
      tasks: t('roles.createTaskFileTitle'),
      vars: t('roles.createVarsFileTitle'),
      handlers: t('roles.createHandlersFileTitle'),
      templates: t('roles.createTemplateFileTitle'),
    };

    return (
      <FileSwitchBar
        items={items}
        activeId={activeFileBySection[section]}
        onSelect={(item) => handleSelectSectionFile(section, item)}
        onCreateFile={(relPath) => handleCreateRoleFile(section, relPath)}
        onRenameFile={(item, newPath) => handleRenameRoleFile(section, item, newPath)}
        onDeleteFile={(item) => handleDeleteRoleFile(section, item)}
        defaultExtension={section === 'templates' ? '.j2' : '.yml'}
        allowedExtensions={section === 'templates' ? undefined : ['.yml', '.yaml']}
        createButtonLabel={t('fileSwitch.newFile')}
        createModalTitle={createTitleMap[section]}
        protectedEntryHint={t('roles.entryProtectedHint')}
        disabled={saving || loadingSectionFile}
      />
    );
  };

  const sectionHasDirty = (section: RoleFileSection): boolean =>
    Object.entries(fileDrafts).some(
      ([key, draft]) => key.startsWith(`${section}:`) && draft.draftContent !== draft.savedContent,
    );

  const expandListButton = listCollapsed && (
    <div className="workspace-detail-expand">
      <IconButton
        icon="hosts"
        label={t('layout.expand', { panel: t('roles.title') })}
        aria-controls="role-list-content"
        aria-expanded={false}
        onClick={toggleList}
      />
    </div>
  );

  const activeRoleConflict = roleConflict && selectedRoleKey === roleConflict.roleKey ? roleConflict : null;
  const roleConflictDraftContent = formatRoleFilesForConflict(collectEntryRoleFiles());

  return (
    <div className="main-content">
      <div className="page-container" style={{ maxWidth: '1600px', padding: '20px' }}>
        {/* 外层 Master-Detail 双栏容器 */}
        <div style={{ display: 'flex', gap: '16px', minHeight: 'calc(100vh - 40px)' }}>
          {/* ==================== 1. 中间/左栏：角色列表栏 ==================== */}
        <aside className="workspace-list workspace-role-list" aria-label={t('roles.title')} data-collapsed={listCollapsed} hidden={listCollapsed}>
          <div className="workspace-list-content" id="role-list-content">
            {/* 顶栏操作区：搜索与新建角色按钮 */}
            <div
              style={{
                padding: '16px',
                borderBottom: '1px solid #f1f5f9',
                display: 'flex',
                flexDirection: 'column',
                gap: '12px',
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '8px' }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                  <span style={{ fontSize: '18px', flexShrink: 0 }}>🎭</span>
                  <span
                    title={t('roles.title')}
                    style={{
                      fontSize: '15px',
                      fontWeight: 700,
                      color: '#0f172a',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                    }}
                  >
                    {t('roles.title')}
                  </span>
                  <span
                    style={{
                      background: '#f1f5f9',
                      color: '#475569',
                      fontSize: '11px',
                      padding: '1px 7px',
                      borderRadius: '10px',
                      fontWeight: 600,
                      flexShrink: 0,
                    }}
                  >
                    {roles.length}
                  </span>
                </div>
                <div style={{ display: 'flex', alignItems: 'center', gap: '4px', flexShrink: 0 }}>
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    onClick={startCreate}
                    aria-label={t('roles.newRole')}
                    title={t('roles.newRole')}
                    style={{
                      width: '28px',
                      height: '28px',
                      padding: 0,
                      display: 'inline-flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      borderRadius: '6px',
                    }}
                  >
                    <Icon name="plus" />
                  </button>
                  <IconButton
                    icon="hosts"
                    label={t('layout.collapse', { panel: t('roles.title') })}
                    aria-controls="role-list-content"
                    aria-expanded={!listCollapsed}
                    onClick={toggleList}
                  />
                </div>
              </div>

              {/* 搜索框 */}
              <div style={{ position: 'relative' }}>
                <input
                  type="text"
                  className="form-input"
                  placeholder={t('roles.searchPlaceholder')}
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  style={{
                    fontSize: '12px',
                    height: '34px',
                    paddingLeft: '32px',
                    borderRadius: '8px',
                    background: '#f8fafc',
                    borderColor: '#e2e8f0',
                  }}
                />
                <span
                  style={{
                    position: 'absolute',
                    left: '10px',
                    top: '50%',
                    transform: 'translateY(-50%)',
                    fontSize: '13px',
                    color: '#94a3b8',
                  }}
                >
                  🔍
                </span>
              </div>
            </div>

            {/* 角色卡片列表 */}
            <div
              className="custom-scrollbar"
              style={{
                flex: 1,
                minHeight: 0,
                overflowY: 'auto',
                display: 'flex',
                flexDirection: 'column',
                gap: '8px',
                padding: '12px 12px 16px 12px',
              }}
            >
              {loading && roles.length === 0 ? (
                <div style={{ padding: 12 }}>{t('common.loading')}</div>
              ) : (
                <>
                  <section aria-label={t('roles.publicRoles')}>
                    <h3 className="role-group-heading">{t('roles.publicRoles')}</h3>
                    {filteredRoles.filter(role => !role.projectId).map(renderRole)}
                  </section>
                  <section aria-label={t('roles.projectRoles')}>
                    <h3 className="role-group-heading">{t('roles.projectRoles')}</h3>
                    {projects.filter(project => filteredRoles.some(role => role.projectId === project.id) ||
                      (unreadableProjects.includes(project.id) && !searchQuery.trim())).map((project, index) => {
                      const entries = filteredRoles.filter(role => role.projectId === project.id);
                      const failed = unreadableProjects.includes(project.id);
                      return (
                        <details key={project.id} className="role-project-group"
                          open={index === 0 || selectedProject?.id === project.id || destination?.projectId === project.id || Boolean(searchQuery.trim())}>
                          <summary>{project.name}</summary>
                          {failed && <p role="alert">{t('roles.projectScanFailed')}</p>}
                          {entries.map(renderRole)}
                        </details>
                      );
                    })}
                  </section>
                  {filteredRoles.length === 0 && <div style={{ padding: 12 }}>{t(searchQuery.trim() ? 'roles.noMatches' : 'roles.noRoles')}</div>}
                </>
              )}
            </div>
            </div>
          </aside>

          {/* ==================== 2. 最右侧：角色详情与编排工作区 ==================== */}
          <div
            style={{
              flex: 1,
              minWidth: 0,
              display: 'flex',
              flexDirection: 'column',
              gap: '16px',
            }}
          >
            {currentSelectedRole && detailReady ? (
              <>
                {/* 头部概览卡片 (自适应换行，包含角色标题、双模式切换控制器与保存/删除按钮) */}
                <div
                  style={{
                    background: '#ffffff',
                    borderRadius: '12px',
                    padding: '20px 24px',
                    border: '1px solid #eef2f6',
                    boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      gap: '16px',
                      flexWrap: 'wrap',
                    }}
                  >
                    {/* 左侧：角色信息与重命名 */}
                    <div style={{ display: 'flex', gap: '12px', alignItems: 'center', minWidth: '180px', flex: '1 1 200px' }}>
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minWidth: 0, maxWidth: '100%' }}>
                            {expandListButton}
                            <input
                              type="text"
                              value={roleNameDraft}
                              readOnly={Boolean(currentSelectedRole.projectId)}
                              onChange={(e) => setRoleNameDraft(e.target.value)}
                              title={selectedProject ? selectedProject.name : t('roles.renameTitle')}
                              style={{
                                fontSize: '17px',
                                fontWeight: 700,
                                color: '#0f172a',
                                border: '1px solid transparent',
                                borderRadius: '6px',
                                padding: '2px 6px',
                                background: 'transparent',
                                outline: 'none',
                                minWidth: 0,
                                maxWidth: '220px',
                              }}
                              onFocus={(e) => (e.target.style.borderColor = '#cbd5e1')}
                              onBlur={(e) => (e.target.style.borderColor = 'transparent')}
                            />
                          </div>
                          <span
                            style={{
                              fontSize: '11px',
                              fontWeight: 600,
                              padding: '2px 8px',
                              borderRadius: '4px',
                              background: '#ecfdf5',
                              color: '#059669',
                              flexShrink: 0,
                            }}
                          >
                            {t('roles.statusReady')}
                          </span>
                        </div>
                        <div style={{ fontSize: '11px', color: '#94a3b8', marginTop: '3px', display: 'flex', gap: '6px', flexWrap: 'wrap', alignItems: 'center' }}>
                          <span>{selectedProject?.name ?? t('roles.publicRoles')}</span>
                          <span>•</span>
                          <span>{tasksList.length} {t('roles.tasksUnit')}</span>
                          <span>•</span>
                          <span>{Object.keys(varsObject).length} {t('roles.varsUnit')}</span>
                          <span>•</span>
                          <span>{handlersList.length} {t('roles.handlersUnit')}</span>
                        </div>
                      </div>
                    </div>

                    {/* 中间/右侧：双模式切换控制器 + 保存/删除操作组 (自适应换行，确保缩小窗口下完全可见) */}
                    <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap', flexShrink: 0 }}>
                      {/* 模式切换 Segmented Control (单一图标，已彻底去除重复) */}
                      <div
                        style={{
                          display: 'inline-flex',
                          background: '#f1f5f9',
                          padding: '2px',
                          borderRadius: '8px',
                          border: '1px solid #e2e8f0',
                          flexShrink: 0,
                        }}
                      >
                        <button
                          type="button"
                          onClick={() => handleToggleMode('visual')}
                          style={{
                            border: 'none',
                            background: detailMode === 'visual' ? '#ffffff' : 'transparent',
                            color: detailMode === 'visual' ? '#2563eb' : '#64748b',
                            boxShadow: detailMode === 'visual' ? '0 1px 3px rgba(0,0,0,0.08)' : 'none',
                            fontWeight: detailMode === 'visual' ? 600 : 500,
                            fontSize: '12px',
                            padding: '5px 10px',
                            borderRadius: '6px',
                            cursor: 'pointer',
                            display: 'flex',
                            alignItems: 'center',
                            gap: '4px',
                            transition: 'all 0.15s ease',
                            whiteSpace: 'nowrap',
                          }}
                        >
                          <span>🎨</span>
                          <span>{t('roles.modeVisual')}</span>
                        </button>
                        <button
                          type="button"
                          onClick={() => handleToggleMode('yaml')}
                          style={{
                            border: 'none',
                            background: detailMode === 'yaml' ? '#ffffff' : 'transparent',
                            color: detailMode === 'yaml' ? '#2563eb' : '#64748b',
                            boxShadow: detailMode === 'yaml' ? '0 1px 3px rgba(0,0,0,0.08)' : 'none',
                            fontWeight: detailMode === 'yaml' ? 600 : 500,
                            fontSize: '12px',
                            padding: '5px 10px',
                            borderRadius: '6px',
                            cursor: 'pointer',
                            display: 'flex',
                            alignItems: 'center',
                            gap: '4px',
                            transition: 'all 0.15s ease',
                            whiteSpace: 'nowrap',
                          }}
                        >
                          <span>📝</span>
                          <span>{t('roles.modeYaml')}</span>
                        </button>
                      </div>

                      {/* 保存与删除操作按钮组 */}
                      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexShrink: 0 }}>
                        <button
                          type="button"
                          className="btn btn-primary"
                          onClick={() => void handleSaveAll()}
                          disabled={saving}
                          style={{
                            height: '32px',
                            padding: '0 12px',
                            fontSize: '12px',
                            display: 'inline-flex',
                            alignItems: 'center',
                            gap: '5px',
                            borderRadius: '6px',
                            fontWeight: 600,
                            whiteSpace: 'nowrap',
                            flexShrink: 0,
                          }}
                        >
                          <span>💾</span>
                          <span>{saving ? t('roles.saving') : t('common.save')}</span>
                        </button>

                        {!currentSelectedRole.projectId && projects.length > 0 && (
                          <button type="button" className="btn btn-secondary btn-sm" disabled={saving}
                            onClick={() => startCopy(currentSelectedRole)}>{t('roles.copyToProject')}</button>
                        )}
                        {!currentSelectedRole.projectId && <button
                          type="button"
                          className="btn btn-secondary"
                          onClick={handleDeleteRole}
                          disabled={saving}
                          style={{
                            height: '32px',
                            padding: '0 10px',
                            fontSize: '13px',
                            color: '#ef4444',
                            borderColor: '#fee2e2',
                            borderRadius: '6px',
                            display: 'inline-flex',
                            alignItems: 'center',
                            justifyContent: 'center',
                            whiteSpace: 'nowrap',
                            flexShrink: 0,
                          }}
                          title={t('roles.delete')}
                        >
                          🗑
                        </button>}
                      </div>
                    </div>
                  </div>

                  {/* 4 个配置文件 Tab 导航条 */}
                  <div
                    style={{
                      display: 'flex',
                      gap: '24px',
                      borderBottom: '1px solid #f1f5f9',
                      marginTop: '20px',
                      paddingBottom: '2px',
                      fontSize: '13px',
                      overflowX: 'auto',
                    }}
                  >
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
                        whiteSpace: 'nowrap',
                      }}
                    >
                      ⚡ {t('roles.tabTasks')} ({tasksList.length}){sectionHasDirty('tasks') ? ' ●' : ''}
                      {detailTab === 'tasks' && (
                        <span
                          style={{
                            position: 'absolute',
                            bottom: '-2px',
                            left: 0,
                            right: 0,
                            height: '2px',
                            background: '#2563eb',
                            borderRadius: '2px',
                          }}
                        />
                      )}
                    </button>

                    <button
                      onClick={() => setDetailTab('vars')}
                      style={{
                        background: 'transparent',
                        border: 'none',
                        padding: '8px 0',
                        color: detailTab === 'vars' ? '#2563eb' : '#64748b',
                        fontWeight: detailTab === 'vars' ? 600 : 500,
                        cursor: 'pointer',
                        position: 'relative',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      📦 {t('roles.tabVars')} ({Object.keys(varsObject).length}){sectionHasDirty('vars') ? ' ●' : ''}
                      {detailTab === 'vars' && (
                        <span
                          style={{
                            position: 'absolute',
                            bottom: '-2px',
                            left: 0,
                            right: 0,
                            height: '2px',
                            background: '#2563eb',
                            borderRadius: '2px',
                          }}
                        />
                      )}
                    </button>

                    <button
                      onClick={() => setDetailTab('handlers')}
                      style={{
                        background: 'transparent',
                        border: 'none',
                        padding: '8px 0',
                        color: detailTab === 'handlers' ? '#2563eb' : '#64748b',
                        fontWeight: detailTab === 'handlers' ? 600 : 500,
                        cursor: 'pointer',
                        position: 'relative',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      🔔 {t('roles.tabHandlers')} ({handlersList.length}){sectionHasDirty('handlers') ? ' ●' : ''}
                      {detailTab === 'handlers' && (
                        <span
                          style={{
                            position: 'absolute',
                            bottom: '-2px',
                            left: 0,
                            right: 0,
                            height: '2px',
                            background: '#2563eb',
                            borderRadius: '2px',
                          }}
                        />
                      )}
                    </button>

                    <button
                      onClick={() => setDetailTab('templates')}
                      style={{
                        background: 'transparent',
                        border: 'none',
                        padding: '8px 0',
                        color: detailTab === 'templates' ? '#2563eb' : '#64748b',
                        fontWeight: detailTab === 'templates' ? 600 : 500,
                        cursor: 'pointer',
                        position: 'relative',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      📑 {t('roles.tabTemplates')}{sectionHasDirty('templates') ? ' ●' : ''}
                      {detailTab === 'templates' && (
                        <span
                          style={{
                            position: 'absolute',
                            bottom: '-2px',
                            left: 0,
                            right: 0,
                            height: '2px',
                            background: '#2563eb',
                            borderRadius: '2px',
                          }}
                        />
                      )}
                    </button>
                  </div>
                </div>

                {/* 详情内容容器 */}
                <div
                  style={{
                    background: '#ffffff',
                    borderRadius: '12px',
                    padding: '24px',
                    border: '1px solid #eef2f6',
                    boxShadow: '0 1px 3px rgba(0,0,0,0.03)',
                    flex: 1,
                  }}
                >
                  {/* ==================== TAB 1: 任务定义 (Tasks) ==================== */}
                  {detailTab === 'tasks' && (
                    <div>
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          marginBottom: '16px',
                          flexWrap: 'wrap',
                          gap: '12px',
                        }}
                      >
                        <div>
                          {renderSectionFileBar('tasks')}
                          <p style={{ fontSize: '12px', color: '#64748b', margin: '3px 0 0 0' }}>
                            {detailMode === 'visual'
                              ? t('roles.tasksVisualDesc')
                              : t('roles.tasksYamlDesc')}
                          </p>
                        </div>
                        <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            onClick={handleFillTabTemplate}
                            style={{ height: '32px', fontSize: '12px' }}
                            title={t('roles.fillExample')}
                          >
                            📋 {t('roles.fillExample')}
                          </button>
                          {detailMode === 'visual' && (
                            <button
                              type="button"
                              className="btn btn-primary btn-sm"
                              onClick={() => handleOpenTaskDrawer(null, 'tasks')}
                              style={{ height: '32px', fontSize: '12px', padding: '0 14px' }}
                            >
                              ➕ {t('roles.addTask')}
                            </button>
                          )}
                        </div>
                      </div>

                      {detailMode === 'visual' ? (
                        /* 可视化流水线 */
                        <div>
                          {tasksList.length === 0 ? (
                            <div
                              style={{
                                padding: '40px 20px',
                                textAlign: 'center',
                                background: '#f8fafc',
                                borderRadius: '8px',
                                border: '1px dashed #cbd5e1',
                                color: '#94a3b8',
                              }}
                            >
                              <div style={{ fontSize: '28px', marginBottom: '8px' }}>⚡</div>
                              <div style={{ fontSize: '13px', fontWeight: 600, color: '#475569' }}>
                                {t('roles.noTasksContent')}
                              </div>
                              <p style={{ fontSize: '12px', color: '#94a3b8', margin: '4px 0 16px 0' }}>
                                角色任务是自动化的核心执行序列，您可以填入默认模板或添加自定义任务步骤
                              </p>
                              <div style={{ display: 'flex', gap: '10px', justifyContent: 'center' }}>
                                <button
                                  type="button"
                                  className="btn btn-secondary btn-sm"
                                  onClick={handleFillTabTemplate}
                                  style={{ fontSize: '12px' }}
                                >
                                  📋 {t('roles.fillExample')}
                                </button>
                                <button
                                  type="button"
                                  className="btn btn-primary btn-sm"
                                  onClick={() => handleOpenTaskDrawer(null, 'tasks')}
                                  style={{ fontSize: '12px' }}
                                >
                                  ➕ {t('roles.addTask')}
                                </button>
                              </div>
                            </div>
                          ) : (
                            <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                              {tasksList.map((task, idx) => {
                                const plugin = getPluginByType(task.type);
                                return (
                                  <div
                                    key={task.id || idx}
                                    {...taskOrder.row(idx)}
                                    style={{
                                      display: 'flex',
                                      alignItems: 'center',
                                      gap: '12px',
                                      padding: '12px 16px',
                                      background: '#ffffff',
                                      borderRadius: '8px',
                                      border: '1px solid #e2e8f0',
                                    }}
                                  >
                                    <TaskDragHandle order={taskOrder} index={idx} disabled={saving || tasksList.length < 2} />
                                    <div
                                      style={{
                                        width: '24px',
                                        height: '24px',
                                        borderRadius: '50%',
                                        background: '#f1f5f9',
                                        color: '#475569',
                                        fontSize: '11px',
                                        fontWeight: 700,
                                        display: 'flex',
                                        alignItems: 'center',
                                        justifyContent: 'center',
                                        flexShrink: 0,
                                      }}
                                    >
                                      {idx + 1}
                                    </div>
                                    <span
                                      style={{
                                        fontSize: '11px',
                                        fontWeight: 600,
                                        padding: '2px 8px',
                                        borderRadius: '4px',
                                        background: '#eff6ff',
                                        color: '#2563eb',
                                        border: '1px solid #bfdbfe',
                                        flexShrink: 0,
                                      }}
                                    >
                                      {plugin ? plugin.name : task.type}
                                    </span>
                                    <div style={{ flex: 1, minWidth: 0 }}>
                                      <div style={{ fontSize: '13px', fontWeight: 600, color: '#0f172a' }}>
                                        {task.name}
                                      </div>
                                      {extractIncludeTaskPaths(task).length > 0 && (
                                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px', marginTop: '4px' }}>
                                          {extractIncludeTaskPaths(task).map((targetPath) => (
                                            <button
                                              key={targetPath}
                                              type="button"
                                              className="role-file-link"
                                              style={{ fontSize: '12px' }}
                                              onClick={() => handleJumpRoleIncludeTask(targetPath)}
                                              title={t('roles.openIncludeTaskHint', { path: targetPath })}
                                            >
                                              ↪ {targetPath}
                                            </button>
                                          ))}
                                        </div>
                                      )}
                                      {task.when && (
                                        <span style={{ fontSize: '11px', color: '#d97706', marginTop: '2px', display: 'block' }}>
                                          when: <code>{task.when}</code>
                                        </span>
                                      )}
                                      {task.notify && task.notify.length > 0 && (
                                        <span style={{ fontSize: '11px', color: '#7c3aed', marginTop: '2px', display: 'block' }}>
                                          notify: {task.notify.join(', ')}
                                        </span>
                                      )}
                                    </div>
                                    <TaskRowActions index={idx} count={tasksList.length} disabled={saving}
                                      onMove={handleMoveTask} onEdit={() => handleOpenTaskDrawer(task, 'tasks')}
                                      onDelete={() => handleDeleteTask(idx, 'tasks')} />
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      ) : (
                        /* YAML 代码编辑器 */
                        <div>
                          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
                            <span
                              style={{
                                fontSize: '12px',
                                color: tasksValid ? '#059669' : '#dc2626',
                                fontWeight: 500,
                                display: 'flex',
                                alignItems: 'center',
                                gap: '6px',
                              }}
                            >
                              <span>{tasksValid ? '✓' : '⚠️'}</span>
                              <span>{tasksValid ? visualError || t('roles.yamlValid') : tasksError}</span>
                            </span>
                            <span style={{ fontSize: '11px', color: '#94a3b8' }}>支持实时双向同步</span>
                          </div>
                          <textarea
                            className="form-input"
                            value={tasksDraft}
                            onChange={(e) => handleTasksYamlChange(e.target.value)}
                            placeholder="在此输入 tasks/main.yml 内容..."
                            rows={16}
                            style={{
                              width: '100%',
                              fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
                              fontSize: '13px',
                              lineHeight: '1.5',
                              padding: '12px',
                              background: '#1e293b',
                              color: '#f8fafc',
                              borderRadius: '8px',
                              resize: 'vertical',
                            }}
                          />
                        </div>
                      )}
                    </div>
                  )}

                  {/* ==================== TAB 2: 角色变量 (Vars) ==================== */}
                  {detailTab === 'vars' && (
                    <div>
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          marginBottom: '16px',
                          flexWrap: 'wrap',
                          gap: '12px',
                        }}
                      >
                        <div>
                          {renderSectionFileBar('vars')}
                          <p style={{ fontSize: '12px', color: '#64748b', margin: '3px 0 0 0' }}>
                            {detailMode === 'visual'
                              ? '以键值对形式管理角色运行所需的配置参数与默认变量'
                              : '编辑 roles/<name>/vars/main.yml 源代码，支持字典与列表结构'}
                          </p>
                        </div>
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          onClick={handleFillTabTemplate}
                          style={{ height: '32px', fontSize: '12px' }}
                          title={t('roles.fillExample')}
                        >
                          📋 {t('roles.fillExample')}
                        </button>
                      </div>

                      {detailMode === 'visual' ? (
                        <KeyValueEditor
                          vars={varsObject}
                          onChange={handleUpdateVarsVisual}
                          emptyHint="暂无变量定义，请在下方添加角色变量"
                        />
                      ) : (
                        <div>
                          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
                            <span
                              style={{
                                fontSize: '12px',
                                color: varsValid ? '#059669' : '#dc2626',
                                fontWeight: 500,
                                display: 'flex',
                                alignItems: 'center',
                                gap: '6px',
                              }}
                            >
                              <span>{varsValid ? '✓' : '⚠️'}</span>
                              <span>{varsValid ? visualError || t('roles.yamlValid') : varsError}</span>
                            </span>
                            <span style={{ fontSize: '11px', color: '#94a3b8' }}>支持实时双向同步</span>
                          </div>
                          <textarea
                            className="form-input"
                            value={varsDraft}
                            onChange={(e) => handleVarsYamlChange(e.target.value)}
                            placeholder="在此输入 vars/main.yml 内容..."
                            rows={16}
                            style={{
                              width: '100%',
                              fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
                              fontSize: '13px',
                              lineHeight: '1.5',
                              padding: '12px',
                              background: '#1e293b',
                              color: '#f8fafc',
                              borderRadius: '8px',
                              resize: 'vertical',
                            }}
                          />
                        </div>
                      )}
                    </div>
                  )}

                  {/* ==================== TAB 3: 事件处理器 (Handlers) ==================== */}
                  {detailTab === 'handlers' && (
                    <div>
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          marginBottom: '16px',
                          flexWrap: 'wrap',
                          gap: '12px',
                        }}
                      >
                        <div>
                          {renderSectionFileBar('handlers')}
                          <p style={{ fontSize: '12px', color: '#64748b', margin: '3px 0 0 0' }}>
                            {t('roles.handlersDesc')}
                          </p>
                        </div>
                        <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            onClick={handleFillTabTemplate}
                            style={{ height: '32px', fontSize: '12px' }}
                            title={t('roles.fillExample')}
                          >
                            📋 {t('roles.fillExample')}
                          </button>
                          {detailMode === 'visual' && (
                            <button
                              type="button"
                              className="btn btn-primary btn-sm"
                              onClick={() => handleOpenTaskDrawer(null, 'handlers')}
                              style={{ height: '32px', fontSize: '12px', padding: '0 14px' }}
                            >
                              ➕ 添加 Handler 步骤
                            </button>
                          )}
                        </div>
                      </div>

                      {detailMode === 'visual' ? (
                        <div>
                          {handlersList.length === 0 ? (
                            <div
                              style={{
                                padding: '40px 20px',
                                textAlign: 'center',
                                background: '#f8fafc',
                                borderRadius: '8px',
                                border: '1px dashed #cbd5e1',
                                color: '#94a3b8',
                              }}
                            >
                              <div style={{ fontSize: '28px', marginBottom: '8px' }}>🔔</div>
                              <div style={{ fontSize: '13px', fontWeight: 600, color: '#475569' }}>
                                {t('roles.noHandlersContent')}
                              </div>
                              <p style={{ fontSize: '12px', color: '#94a3b8', margin: '4px 0 16px 0' }}>
                                当任务触发 notify 声明时，对应的 Handler 将在 Play 结束时统一触发执行
                              </p>
                              <div style={{ display: 'flex', gap: '10px', justifyContent: 'center' }}>
                                <button
                                  type="button"
                                  className="btn btn-secondary btn-sm"
                                  onClick={handleFillTabTemplate}
                                  style={{ fontSize: '12px' }}
                                >
                                  📋 {t('roles.fillExample')}
                                </button>
                                <button
                                  type="button"
                                  className="btn btn-primary btn-sm"
                                  onClick={() => handleOpenTaskDrawer(null, 'handlers')}
                                  style={{ fontSize: '12px' }}
                                >
                                  ➕ 添加 Handler 步骤
                                </button>
                              </div>
                            </div>
                          ) : (
                            <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                              {handlersList.map((handler, idx) => {
                                const plugin = getPluginByType(handler.type);
                                return (
                                  <div
                                    key={handler.id || idx}
                                    {...taskOrder.row(idx)}
                                    style={{
                                      display: 'flex',
                                      alignItems: 'center',
                                      gap: '12px',
                                      padding: '12px 16px',
                                      background: '#ffffff',
                                      borderRadius: '8px',
                                      border: '1px solid #e2e8f0',
                                    }}
                                  >
                                    <TaskDragHandle order={taskOrder} index={idx} disabled={saving || handlersList.length < 2} />
                                    <div
                                      style={{
                                        width: '24px',
                                        height: '24px',
                                        borderRadius: '50%',
                                        background: '#fffbeb',
                                        color: '#d97706',
                                        fontSize: '11px',
                                        fontWeight: 700,
                                        display: 'flex',
                                        alignItems: 'center',
                                        justifyContent: 'center',
                                        flexShrink: 0,
                                      }}
                                    >
                                      {idx + 1}
                                    </div>
                                    <span
                                      style={{
                                        fontSize: '11px',
                                        fontWeight: 600,
                                        padding: '2px 8px',
                                        borderRadius: '4px',
                                        background: '#fffbeb',
                                        color: '#d97706',
                                        border: '1px solid #fde68a',
                                        flexShrink: 0,
                                      }}
                                    >
                                      {plugin ? plugin.name : handler.type}
                                    </span>
                                    <div style={{ flex: 1, minWidth: 0 }}>
                                      <div style={{ fontSize: '13px', fontWeight: 600, color: '#0f172a' }}>
                                        {handler.name}
                                      </div>
                                      <div style={{ fontSize: '11px', color: '#64748b', marginTop: '2px' }}>
                                        触发标识: <code>notify: {handler.name}</code>
                                      </div>
                                    </div>
                                    <TaskRowActions index={idx} count={handlersList.length} disabled={saving}
                                      onMove={handleMoveTask} onEdit={() => handleOpenTaskDrawer(handler, 'handlers')}
                                      onDelete={() => handleDeleteTask(idx, 'handlers')} />
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      ) : (
                        <div>
                          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
                            <span
                              style={{
                                fontSize: '12px',
                                color: handlersValid ? '#059669' : '#dc2626',
                                fontWeight: 500,
                                display: 'flex',
                                alignItems: 'center',
                                gap: '6px',
                              }}
                            >
                              <span>{handlersValid ? '✓' : '⚠️'}</span>
                              <span>{handlersValid ? visualError || t('roles.yamlValid') : handlersError}</span>
                            </span>
                            <span style={{ fontSize: '11px', color: '#94a3b8' }}>支持实时双向同步</span>
                          </div>
                          <textarea
                            className="form-input"
                            value={handlersDraft}
                            onChange={(e) => handleHandlersYamlChange(e.target.value)}
                            placeholder="在此输入 handlers/main.yml 内容..."
                            rows={16}
                            style={{
                              width: '100%',
                              fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
                              fontSize: '13px',
                              lineHeight: '1.5',
                              padding: '12px',
                              background: '#1e293b',
                              color: '#f8fafc',
                              borderRadius: '8px',
                              resize: 'vertical',
                            }}
                          />
                        </div>
                      )}
                    </div>
                  )}

                  {/* ==================== TAB 4: 渲染模板 (Templates) ==================== */}
                  {detailTab === 'templates' && (
                    <div>
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          marginBottom: '16px',
                          flexWrap: 'wrap',
                          gap: '12px',
                        }}
                      >
                        <div>
                          {renderSectionFileBar('templates')}
                          <p style={{ fontSize: '12px', color: '#64748b', margin: '3px 0 0 0' }}>
                            {t('roles.templatesDesc')}
                          </p>
                        </div>
                        <button
                          className="btn btn-secondary btn-sm"
                          onClick={handleFillTabTemplate}
                          style={{ height: '32px', fontSize: '12px' }}
                        >
                          📋 {t('roles.fillExample')}
                        </button>
                      </div>

                      {/* 变量联动快捷插值面板 */}
                      <div
                        style={{
                          background: '#f8fafc',
                          padding: '12px 16px',
                          borderRadius: '8px',
                          border: '1px solid #e2e8f0',
                          marginBottom: '14px',
                        }}
                      >
                        <div style={{ fontSize: '12px', fontWeight: 600, color: '#475569', marginBottom: '8px' }}>
                          💡 点击快捷插入角色变量插值标签：
                        </div>
                        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                          {Object.keys(varsObject).length === 0 ? (
                            <span style={{ fontSize: '12px', color: '#94a3b8' }}>
                              （暂无已定义的角色变量，您可在 Vars Tab 中先添加变量）
                            </span>
                          ) : (
                            Object.keys(varsObject).map((vKey) => (
                              <button
                                key={vKey}
                                type="button"
                                onClick={() => handleInsertTemplateVar(vKey)}
                                style={{
                                  background: '#eff6ff',
                                  color: '#2563eb',
                                  border: '1px solid #bfdbfe',
                                  padding: '3px 8px',
                                  borderRadius: '6px',
                                  fontSize: '12px',
                                  cursor: 'pointer',
                                  fontFamily: 'monospace',
                                  fontWeight: 500,
                                }}
                                title={`插入 {{ ${vKey} }}`}
                              >
                                {`{{ ${vKey} }}`}
                              </button>
                            ))
                          )}
                          <button
                            type="button"
                            onClick={() => handleInsertTemplateVar('fleetkite_default_ipv4.address')}
                            style={{
                              background: '#f5f3ff',
                              color: '#7c3aed',
                              border: '1px solid #ddd6fe',
                              padding: '3px 8px',
                              borderRadius: '6px',
                              fontSize: '12px',
                              cursor: 'pointer',
                              fontFamily: 'monospace',
                              fontWeight: 500,
                            }}
                            title="插入系统主机 IP"
                          >
                            {'{{ fleetkite_default_ipv4.address }}'}
                          </button>
                        </div>
                      </div>

                      {/* 模板文本源码编辑区 */}
                      <textarea
                        className="form-input"
                        value={templatesDraft}
                        onChange={(e) => handleTemplatesChange(e.target.value)}
                        placeholder={t('roles.templatePlaceholder')}
                        rows={16}
                        style={{
                          width: '100%',
                          fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
                          fontSize: '13px',
                          lineHeight: '1.5',
                          padding: '12px',
                          background: '#1e293b',
                          color: '#f8fafc',
                          borderRadius: '8px',
                          resize: 'vertical',
                        }}
                      />
                    </div>
                  )}
                </div>
              </>
            ) : (
              <>
                {expandListButton}
                <div
                  style={{
                    background: '#ffffff',
                    borderRadius: '12px',
                    padding: '60px 20px',
                    textAlign: 'center',
                    border: '1px dashed #cbd5e1',
                    color: '#94a3b8',
                  }}
                >
                  <div style={{ fontSize: '40px', marginBottom: '12px' }}>👈</div>
                  <h3 style={{ fontSize: '16px', fontWeight: 600, color: '#334155', margin: 0 }}>
                    请在左侧选择一个角色以查看与配置详情
                  </h3>
                  <p style={{ fontSize: '13px', color: '#94a3b8', marginTop: '6px' }}>
                    也可以点击「新建角色」创建角色
                  </p>
                </div>
              </>
            )}
          </div>
        </div>
      </div>

      {/* 任务 / 事件处理器编辑抽屉组件 */}
      <TaskDrawer
        isOpen={isDrawerOpen}
        externalPlugins={projectPlugins}
        task={editingTask}
        onClose={() => {
          setIsDrawerOpen(false);
          setEditingTask(null);
        }}
        onSave={handleSaveDrawerTask}
      />

      {/* 新建角色模态框 */}
      {showCreateModal && (
        <div
          className="modal-overlay"
          style={{
            position: 'fixed',
            inset: 0,
            background: 'rgba(15, 23, 42, 0.45)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            zIndex: 1000,
            backdropFilter: 'blur(2px)',
          }}
        >
          <div
            className="modal-content"
            role="dialog"
            aria-modal="true"
            aria-labelledby="role-form-title"
            style={{
              background: '#ffffff',
              borderRadius: '14px',
              padding: '24px',
              width: '460px',
              maxWidth: '90%',
              boxShadow: '0 20px 25px -5px rgba(0,0,0,0.1)',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '16px' }}>
              <h3 id="role-form-title" style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: 0 }}>
                {copySource ? t('roles.copyTitle', { name: copySource.name }) : t('roles.newRole')}
              </h3>
              <button
                type="button"
                onClick={() => setShowCreateModal(false)}
                style={{ background: 'none', border: 'none', fontSize: '18px', cursor: 'pointer', color: '#94a3b8' }}
              >
                ✕
              </button>
            </div>

            <form onSubmit={handleCreateRoleSubmit}>
              {!copySource && <div style={{ marginBottom: '16px' }}>
                <label htmlFor="new-role-name" className="form-label" style={{ fontSize: '13px', fontWeight: 600, color: '#334155' }}>
                  {t('roles.name')} *
                </label>
                <input
                  id="new-role-name"
                  type="text"
                  className="form-input"
                  placeholder={t('roles.namePlaceholder')}
                  value={newRoleName}
                  onChange={(e) => setNewRoleName(e.target.value)}
                  autoFocus
                  required
                  style={{ fontSize: '13px', height: '36px' }}
                />
              </div>}

              <div style={{ marginBottom: 16 }}>
                <label className="form-label" htmlFor="role-owner">{t('roles.owner')}</label>
                <select id="role-owner" className="form-input" value={newRoleProject ?? ''} disabled={saving || loading}
                  onChange={event => setNewRoleProject(event.target.value ? Number(event.target.value) : null)}>
                  {!copySource && <option value="">{t('roles.publicRoles')}</option>}
                  {projects.length > 0 && <optgroup label={t('roles.projectRoles')}>
                    {projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
                  </optgroup>}
                </select>
                {newRoleProject !== null && <p className="role-owner-hint">{t(copySource ? 'roles.copyHint' : 'roles.projectOwnerHint')}</p>}
              </div>

              {!copySource && <div
                style={{
                  marginBottom: '20px',
                  background: '#f8fafc',
                  padding: '12px 14px',
                  borderRadius: '8px',
                  border: '1px solid #e2e8f0',
                }}
              >
                <label style={{ display: 'flex', alignItems: 'center', gap: '8px', cursor: 'pointer', fontSize: '13px', color: '#334155' }}>
                  <input
                    type="checkbox"
                    checked={initPresetFiles}
                    onChange={(e) => setInitPresetFiles(e.target.checked)}
                  />
                  <span>{t('roles.initializeFiles')}</span>
                </label>
                <p style={{ fontSize: '11px', color: '#64748b', margin: '4px 0 0 22px', lineHeight: 1.4 }}>
                  {t('roles.initializeFilesHint')}
                </p>
              </div>}

              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '10px' }}>
                <button
                  type="button"
                  className="btn btn-secondary"
                  onClick={() => setShowCreateModal(false)}
                  style={{ fontSize: '13px', height: '36px', padding: '0 16px' }}
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="submit"
                  className="btn btn-primary"
                  disabled={saving || loading || (copySource ? newRoleProject === null : !newRoleName.trim())}
                  style={{ fontSize: '13px', height: '36px', padding: '0 18px' }}
                >
                  {saving ? t('common.loading') : t('common.confirm')}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {batchConflict && batchConflict.key === selectedRoleKey && (
        <ProjectEditConflictDialog open resourceLabel={`roles/${currentSelectedRole?.name}`}
          busy={saving}
          currentContent={batchConflict.changes.map(c => `--- ${c.section}/${c.path} ---\n${c.missing ? t('editConflict.missing') : c.base}`).join('\n\n')}
          draftContent={batchConflict.changes.map(c => `--- ${c.section}/${c.path} ---\n${c.content}`).join('\n\n')}
          onReload={reloadBatch} onOverwrite={() => handleSaveAll(batchConflict.changes)}
          onClose={() => { if (!saving) setBatchConflict(null); }}
        />
      )}
      <ProjectEditConflictDialog
        open={Boolean(activeRoleConflict)}
        resourceLabel={`roles/${currentSelectedRole?.name ?? ''}`}
        currentContent={activeRoleConflict ? formatRoleFilesForConflict(activeRoleConflict.current) : ''}
        draftContent={roleConflictDraftContent}
        busy={saving}
        onReload={() => void reloadRoleConflict()}
        onOverwrite={() => void overwriteRoleConflict()}
        onClose={() => { if (!saving) setRoleConflict(null); }}
      />

      <ConfirmDialog
        open={Boolean(confirmState)}
        title={confirmState?.title || ''}
        message={confirmState?.message || ''}
        confirmLabel={confirmState?.confirmLabel}
        danger={confirmState?.danger}
        busy={confirmBusy}
        onCancel={() => {
          if (!confirmBusy) setConfirmState(null);
        }}
        onConfirm={async () => {
          if (!confirmState || confirmBusy) return;
          setConfirmBusy(true);
          try {
            await confirmState.onConfirm();
          } finally {
            setConfirmBusy(false);
          }
        }}
      />
    </div>
  );
}
