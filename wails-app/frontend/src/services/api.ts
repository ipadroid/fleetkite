import type { AgentMode, ForwardRule, TerminalAgent, TerminalProxyState } from './terminal-proxy';
import type { QuickCommand, AutoRespondRule } from './terminal-library';
import type { TerminalMacro } from './terminal-macros';
import type { ExternalPluginInfo, ProjectPluginCatalogue } from '../components/Project/pluginSchema';
import type { TerminalPreset } from './terminal-presets';

/**
 * Wails 后端 API 统一交互层
 * 封装强类型接口，消除各页面中的 `(window as any).go` 散乱调用
 */

export interface Host {
  id: number;
  name?: string;
  notes?: string;
  profile_os?: string;
  ip: string;
  port: number;
  user: string;
  password?: string;
  keep_password?: boolean;
  has_password?: boolean;
  auth_mode?: HostAuthMode;
  credential_id?: number;
  ssh_user?: string;
  key_path?: string;
  root_password?: string;
  vars?: string;
  groups?: number[];
  created_at?: string;
  updated_at?: string;
}

export type HostAuthMode = '' | 'host' | 'global' | 'credential';
export type SSHCredentialMethod = 'password' | 'key' | 'both';

export interface SSHProxySettings {
  protocol: '' | 'socks5' | 'http' | 'https' | 'ssh_jump';
  jump_host_id?: number;
  address: string;
  username: string;
  has_password: boolean;
}

export interface SSHCredentialInput {
  name: string;
  user: string;
  method: SSHCredentialMethod;
  password: string;
  key_path: string;
  key_passphrase?: string;
  clear_key_passphrase?: boolean;
  use_ssh_agent?: boolean;
}

export interface SSHCredential extends Omit<SSHCredentialInput, 'password' | 'key_passphrase' | 'clear_key_passphrase'> {
  id: number;
  linked_hosts: number;
  has_key_passphrase?: boolean;
}

export interface HostProfile {
  collected_at: string;
  facts: {
    os: string;
    hostname: string;
    architecture: string;
    kernel: string;
    cpu_model: string;
    logical_cpus: number;
    memory_mib: number;
    disks: { name: string; size_bytes: number; type: string }[] | null;
    mounts: { device: string; path: string; size_mib: number; free_mib: number }[] | null;
    interfaces: { name: string; mac: string; state: string }[] | null;
  };
}

export interface DiscoveryCandidate { ip: string; port: number }
export interface DiscoveryResult { checked: number; candidates: DiscoveryCandidate[] }
export interface AssetHostKeyStatus {
  host_id: number;
  name?: string;
  ip: string;
  port: number;
  user: string;
  status: 'trusted' | 'unknown' | 'mismatch' | 'unreachable' | string;
  key_type?: string;
  fingerprint?: string;
  error?: string;
}
export interface AssetHostKeyTrustInput {
  host_id: number;
  fingerprint: string;
}

export type InventoryImportFormat = 'auto' | 'ansible_yaml' | 'ansible_ini' | 'ssh_config';

export interface InventoryImportIssue {
  severity: 'error' | 'warning';
  scope: 'file' | 'group' | 'host';
  target: string;
  line?: number;
  code: string;
  message: string;
}

export interface InventoryImportGroupPreview {
  name: string;
  host_count: number;
  direct_hosts: string[];
  inherited_hosts: string[];
  children: string[];
  parents: string[];
  already_exists: boolean;
  has_vars: boolean;
  vars?: string;
}

export interface InventoryImportHostPreview {
  entry_key: string;
  alias: string;
  ip: string;
  port: number;
  effective_port: number;
  user: string;
  key_path: string;
  auth_mode: string;
  groups: string[];
  status: 'new' | 'duplicate' | 'blocked';
  reason?: string;
  issue_code?: string;
  line?: number;
  password_ignored?: boolean;
}

export interface InventoryImportSummary {
  total_entries: number;
  importable: number;
  duplicates: number;
  blocked: number;
  groups_total: number;
  groups_new: number;
  groups_existing: number;
  warnings: number;
}

export interface InventoryImportPreview {
  source_path: string;
  source_name: string;
  source_hash: string;
  format: InventoryImportFormat;
  summary: InventoryImportSummary;
  groups: InventoryImportGroupPreview[];
  hosts: InventoryImportHostPreview[];
  issues: InventoryImportIssue[];
}

export interface InventoryImportConfirmRequest {
  source_path: string;
  source_hash: string;
  format?: InventoryImportFormat;
  selected_keys?: string[];
  has_selection?: boolean;
}

export interface InventoryImportResult {
  added_hosts: number;
  skipped_duplicates: number;
  blocked_entries: number;
  created_groups: number;
  reused_groups: number;
  created_group_names?: string[];
  issues?: InventoryImportIssue[];
}

export interface Group {
  id: number;
  name: string;
  vars?: string;
  created_at?: string;
  updated_at?: string;
}

export interface Project {
  id: number;
  name: string;
  config: string; // Playbook YAML 文本内容
  inventory_id: number;
  created_at?: string;
  updated_at?: string;
  bundle_directory?: string;
  missing_plugins?: string[];
}

export interface TargetPreview {
  source: 'assets' | 'inventory' | 'servers';
  pattern: string;
  total: number;
  matched: number;
  groups: string[];
  unmatched: string[];
}

export interface Role {
  id: number;
  name: string;
  tasks_path: string;
  vars_path: string;
  created_at?: string;
}

export interface RoleFiles {
  tasks_content: string;
  vars_content: string;
  handlers_content: string;
  templates_content: string;
}

export interface RoleDetail extends Role, Partial<RoleFiles> {}

export type RoleFileSection = 'tasks' | 'vars' | 'handlers' | 'templates';

export interface RoleFileChange {
  section: RoleFileSection;
  path: string;
  content: string;
  base: string;
  missing: boolean;
}

export interface RoleFileEntry {
  section: RoleFileSection;
  path: string;
  is_entry: boolean;
}

export interface ProjectTaskFileEntry {
  path: string;
  source: 'tasks_dir' | 'referenced';
  exists: boolean;
  referenced: boolean;
  location: 'bundle' | 'private' | 'workspace' | 'none';
}

export interface Execution {
  id: number;
  project_id: number;
  status: 'queued' | 'running' | 'success' | 'failed' | 'stopped' | 'interrupted';
  summary: string;
  log_path: string;
  started_at: string;
  ended_at?: string;
  created_at?: string;
  trigger_source?: 'manual' | 'schedule' | 'webhook' | 'adhoc' | string;
  scheduled_task_id?: number;
  scheduled_task_name?: string;
}

export interface ExecutionHistoryPage {
  records: Execution[];
  status_counts: Record<string, number>;
  page: number;
  page_size: number;
}

export interface GlobalConfig {
  default_port: number;
  default_user: string;
  default_password?: string;
  default_key_path?: string;
  default_root_password?: string;
  default_become?: boolean;
  default_become_method?: string;
  default_become_user?: string;
  log_level: string;
  log_file?: string;
  concurrency?: number;
  timeout_seconds?: number;
  workspace_dir?: string;
}

export interface PingResult {
  success: boolean;
  latency_ms: number;
  error?: string;
  ssh_stage?: string;
}

export interface TerminalDirectory {
  path: string;
  entries: { name: string; kind: 'directory' | 'file' | 'link' | 'other'; size: number; modified: string }[];
}

export type TerminalTransferPhase =
  | 'queued'
  | 'scanning'
  | 'verifying'
  | 'transferring'
  | 'completed'
  | 'failed'
  | 'cancelled';

export interface TerminalTransfer {
  id: string;
  token: string;
  direction: 'download' | 'upload';
  name: string;
  remote_path: string;
  local_path: string;
  phase: TerminalTransferPhase;
  transferred_bytes: number;
  total_bytes: number;
  files_done: number;
  files_total: number;
  speed_bps: number;
  error?: string;
  started_at: string;
  updated_at: string;
}

export interface ExecutionOptions {
  check_mode?: boolean;
  diff_mode?: boolean;
  concurrency?: number;
  limit?: string;
  tags?: string;
  skip_tags?: string;
  extra_vars?: string;
  task_timeout?: string;
}

export interface Progress {
  execution_id?: number;
  phase?: string;
  task_id?: string;
  timestamp?: string;
  type: string; // 'task_start' | 'task_end' | 'play_start' | 'play_end' | 'host_end' | 'output' | 'error'
  play?: string;
  task?: string;
  host?: string;
  asset_id?: number;
  host_name?: string;
  host_port?: number;
  host_user?: string;
  status?: string; // 'ok' | 'changed' | 'failed' | 'running'
  line?: string;
  err?: string;
  diff?: string;
}

export interface ExecutionDetails {
  events: Progress[] | null;
  truncated: boolean;
  partial?: boolean;
  saved_at?: string;
  report?: ExecutionReport;
}

export interface TaskCounts {
  ok: number;
  changed: number;
  failed: number;
  skipped: number;
  stopped: number;
  compensation_ok: number;
  compensation_failed: number;
  compensation_skipped: number;
  compensation_stopped: number;
}

export interface ExecutionReport {
  total_servers: number;
  success_servers: number;
  failed_servers: number;
  unreachable_servers: number;
  stopped_servers?: number;
  tasks?: Partial<TaskCounts>;
}

// 内部获取 Wails 绑定实例
function getApp(): any {
  if (typeof window !== 'undefined' && (window as any).go?.main?.App) {
    return (window as any).go.main.App;
  }
  return null;
}

// 资产与主机管理 API
export const inventoryApi = {
  async discover(cidr: string, port: number): Promise<DiscoveryResult> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.DiscoverAssets(cidr, port);
  },

  async importDiscovered(candidates: DiscoveryCandidate[], user: string): Promise<{added: number; skipped: number}> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.ImportDiscoveredAssets(candidates, user);
  },

  async pickAndPreviewImport(format: InventoryImportFormat = 'auto'): Promise<InventoryImportPreview | null> {
    const app = getApp();
    if (!app?.PickAndPreviewInventoryImport) throw new Error('Inventory import requires the current desktop backend');
    return await app.PickAndPreviewInventoryImport(format);
  },

  async previewImportFile(filename: string, format: InventoryImportFormat = 'auto'): Promise<InventoryImportPreview> {
    const app = getApp();
    if (!app?.PreviewInventoryImportFile) throw new Error('Inventory import requires the current desktop backend');
    return await app.PreviewInventoryImportFile(filename, format);
  },

  async confirmImport(req: InventoryImportConfirmRequest): Promise<InventoryImportResult> {
    const app = getApp();
    if (!app?.ConfirmInventoryImport) throw new Error('Inventory import requires the current desktop backend');
    return await app.ConfirmInventoryImport(req);
  },

  async startAdHoc(ids: number[], command: string): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.StartAdHocCommand(ids, command);
  },

  async checkReadOnlyInspectionHostKeys(ids: number[]): Promise<AssetHostKeyStatus[]> {
    const app = getApp();
    if (!app?.CheckReadOnlyInspectionHostKeys) throw new Error('Read-only inspection requires the current desktop backend');
    return (await app.CheckReadOnlyInspectionHostKeys(ids)) ?? [];
  },

  async trustReadOnlyInspectionHostKeys(items: AssetHostKeyTrustInput[]): Promise<void> {
    const app = getApp();
    if (!app?.TrustReadOnlyInspectionHostKeys) throw new Error('Read-only inspection requires the current desktop backend');
    await app.TrustReadOnlyInspectionHostKeys(items);
  },

  async startReadOnlyInspection(ids: number[]): Promise<number> {
    const app = getApp();
    if (!app?.StartReadOnlyInspection) throw new Error('Read-only inspection requires the current desktop backend');
    return await app.StartReadOnlyInspection(ids);
  },

  async startTerminal(hostId: number, language: string): Promise<string> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.StartHostTerminal(hostId, language);
  },

  async closeTerminal(token: string): Promise<void> {
    const app = getApp();
    if (app) await app.CloseHostTerminal(token);
  },

  async listHosts(): Promise<Host[]> {
    const app = getApp();
    if (!app) return [];
    return await app.ListHosts();
  },

  async getHost(id: number): Promise<Host> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.GetHost(id);
  },

  async listSSHCredentials(): Promise<SSHCredential[]> {
    const app = getApp();
    return app ? await app.ListSSHCredentials() : [];
  },

  async createSSHCredential(input: SSHCredentialInput): Promise<number> {
    return await getApp().CreateSSHCredential(input);
  },

  async updateSSHCredential(id: number, input: SSHCredentialInput): Promise<void> {
    await getApp().UpdateSSHCredential(id, input);
  },

  async testSSHCredential(id: number, hostId: number, input: SSHCredentialInput): Promise<void> {
    await getApp().TestSSHCredential(id, hostId, input);
  },

  async deleteSSHCredential(id: number): Promise<void> {
    await getApp().DeleteSSHCredential(id);
  },

  async bindSSHCredential(hostIds: number[], id: number): Promise<void> {
    await getApp().BindSSHCredential(hostIds, id);
  },

  async saveHostAsSSHCredential(hostId: number, name: string): Promise<number> {
    return await getApp().SaveHostAsSSHCredential(hostId, name);
  },

  async getHostProfile(id: number): Promise<HostProfile | null> {
    const app = getApp();
    if (!app) throw new Error('Desktop backend unavailable');
    return await app.GetHostProfile(id);
  },

  async collectHostProfile(id: number): Promise<HostProfile> {
    const app = getApp();
    if (!app) throw new Error('Desktop backend unavailable');
    return await app.CollectHostProfile(id);
  },

  async createHost(host: Partial<Host>): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.CreateHost(host);
  },

  async updateHost(id: number, host: Partial<Host>): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.UpdateHost(id, host);
  },

  async deleteHost(id: number): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.DeleteHost(id);
  },

  async removeHostFromGroup(hostId: number, groupId: number): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    await app.RemoveHostFromGroup(hostId, groupId);
  },

  async probeSSH(id: number): Promise<PingResult> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    if (typeof app.PingHost === 'function') {
      return await app.PingHost(id);
    }
    return { success: false, latency_ms: 0, error: 'PingHost not implemented on backend' };
  },

  async probeICMP(id: number): Promise<PingResult> {
    const app = getApp();
    if (!app?.PingHostICMP) throw new Error('ICMP probe requires the current desktop backend');
    return await app.PingHostICMP(id);
  },

  async listGroups(): Promise<Group[]> {
    const app = getApp();
    if (!app) return [];
    return await app.ListGroups();
  },

  async createGroup(group: Partial<Group>): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.CreateGroup(group);
  },

  async updateGroup(id: number, group: Partial<Group>): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.UpdateGroup(id, group);
  },

  async deleteGroup(id: number): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.DeleteGroup(id);
  },
};

// 剧本与项目管理 API
export interface ProjectAutomation {
  interval_seconds: number;
  next_run: number;
  check_mode: boolean;
  webhook_enabled: boolean;
  webhook_url: string;
  webhook_error?: string;
  last_error?: string;
}

// Only translate the parser's fixed diagnostic. The prefix, if present,
// is a field path such as plays[0].tasks[1].when[0], never the expression.
export function conditionSyntaxMessage(message: string, zh: boolean): string {
  if (!zh) return message;
  return message.replace(/invalid CEL syntax at line (\d+), column (\d+)(; use == for equality|; use variable names directly in CEL)?$/,
    (_, line, column, hint) => {
      const detail = hint?.includes('==') ? '判断相等请使用 ==。'
        : hint ? '请直接填写变量名，无需加 {{ }}。' : '';
      return `条件表达式第${line}行第${column}列有语法错误。${detail}`;
    });
}

export const projectApi = {
  async preflight(id: number): Promise<import('./pluginImpact').ProjectCheckReport> {
    return getApp().PreflightProject(id);
  },

  async validateDraft(kind: 'playbook' | 'tasks' | 'task', source: string): Promise<void> {
    try {
      await getApp().ValidateDesktopDraft(kind, source);
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      const localized = conditionSyntaxMessage(message, globalThis.localStorage?.getItem('fleetkite.language') !== 'en');
      if (message !== localized) throw new Error(localized);
      throw error;
    }
  },

  async localPlugins(): Promise<string[]> {
    return (await getApp().DesktopLocalPlugins()) ?? [];
  },

  async formatYaml(source: string): Promise<string> {
    const app = getApp();
    if (!app?.FormatProjectYAML) throw new Error('YAML formatting requires the current desktop backend');
    return await app.FormatProjectYAML(source);
  },
  async getAutomation(id: number): Promise<ProjectAutomation> {
    return await getApp().GetProjectAutomation(id);
  },
  async saveSchedule(id: number, interval: number, check: boolean): Promise<void> {
    await getApp().SaveProjectSchedule(id, interval, check);
  },
  async rotateWebhook(id: number): Promise<string> {
    return await getApp().RotateProjectWebhook(id);
  },
  async disableWebhook(id: number): Promise<void> {
    await getApp().DisableProjectWebhook(id);
  },
  async listProjectPlugins(id: number): Promise<ProjectPluginCatalogue> {
    const app = getApp();
    if (!app?.ListProjectPlugins) return { plugins: [], missing: [] };
    return await app.ListProjectPlugins(id);
  },

  async listExecutionTags(id: number): Promise<string[]> {
    const app = getApp();
    if (!app?.ListProjectExecutionTags) throw new Error('Tag discovery requires the current desktop backend');
    return await app.ListProjectExecutionTags(id);
  },

  async previewTargets(id: number, playIndex: number, draft = ''): Promise<TargetPreview> {
    const app = getApp();
    if (!app?.PreviewProjectTargets) throw new Error('Target preview requires the current desktop backend');
    return await app.PreviewProjectTargets(id, playIndex, draft);
  },

  async listProjectRoles(id: number): Promise<Record<string, string>> {
    const app = getApp();
    if (!app?.ListProjectRoles) throw new Error('Project roles require the current desktop backend');
    return await app.ListProjectRoles(id);
  },

  async importProject(): Promise<Project | null> {
    const app = getApp();
    if (!app?.ImportProject) throw new Error('Project import requires the current desktop backend');
    return await app.ImportProject();
  },

  async exportBundle(id: number, includePasswords: boolean, includeExternalTransfers = false): Promise<string> {
    const app = getApp();
    if (!app?.ExportProject) throw new Error('Wails bridge not available');
    if (includeExternalTransfers) {
      if (!app.ExportProjectWithOptions) throw new Error('External upload files require the current desktop backend');
      return await app.ExportProjectWithOptions(id, includePasswords, includeExternalTransfers);
    }
    return await app.ExportProject(id, includePasswords);
  },

  async listProjects(): Promise<Project[]> {
    const app = getApp();
    if (!app) return [];
    return await app.ListProjects();
  },

  async getProject(id: number): Promise<Project | null> {
    const app = getApp();
    if (!app) return null;
    return await app.GetProject(id);
  },

  async createProject(project: Partial<Project>): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    if (project.config !== undefined) await projectApi.validateDraft('playbook', project.config);
    return await app.CreateProject(project);
  },

  async updateProject(id: number, project: Partial<Project>): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    if (project.config !== undefined) await projectApi.validateDraft('playbook', project.config);
    return await app.UpdateProject(id, project);
  },

  async updateWithPluginPins(id: number, project: Partial<Project>, pins: Record<string, string>): Promise<void> {
    if (project.config !== undefined) await projectApi.validateDraft('playbook', project.config);
    await getApp().UpdateProjectWithPluginPins(id, project, pins);
  },

  async updateIfCurrent(
    id: number,
    project: Partial<Project>,
    choices: Record<string, string>,
    baseConfig: string,
  ): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    if (typeof app.UpdateProjectIfCurrent !== 'function') {
      throw new Error('Concurrent project editing requires the current desktop backend');
    }
    if (project.config !== undefined) await projectApi.validateDraft('playbook', project.config);
    await app.UpdateProjectIfCurrent(id, project, choices ?? {}, baseConfig);
  },

  async deleteProject(id: number): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.DeleteProject(id);
  },

  async listTaskFiles(projectId: number): Promise<ProjectTaskFileEntry[]> {
    const app = getApp();
    if (!app || typeof app.ListProjectTaskFiles !== 'function') return [];
    return (await app.ListProjectTaskFiles(projectId)) ?? [];
  },

  async readTaskFile(projectId: number, relPath: string): Promise<string> {
    const app = getApp();
    if (!app || typeof app.ReadProjectTaskFile !== 'function') {
      throw new Error('Project task files require the current desktop backend');
    }
    return await app.ReadProjectTaskFile(projectId, relPath);
  },

  async saveTaskFile(projectId: number, relPath: string, content: string, createOnly = false): Promise<void> {
    const app = getApp();
    if (!app || typeof app.SaveProjectTaskFile !== 'function') {
      throw new Error('Project task files require the current desktop backend');
    }
    await app.SaveProjectTaskFile(projectId, relPath, content, createOnly);
  },

  async saveTaskFileIfCurrent(
    projectId: number,
    relPath: string,
    content: string,
    choices: Record<string, string>,
    baseContent: string,
  ): Promise<void> {
    const app = getApp();
    if (!app || typeof app.SaveProjectTaskFileIfCurrent !== 'function') {
      throw new Error('Project task files require the current desktop backend');
    }
    await app.SaveProjectTaskFileIfCurrent(projectId, relPath, content, choices ?? {}, baseContent);
  },

  async saveTaskFileWithPluginPins(
    projectId: number,
    relPath: string,
    content: string,
    createOnly: boolean,
    pins: Record<string, string>,
  ): Promise<void> {
    const app = getApp() as {
      SaveProjectTaskFileWithPluginPins?: (
        projectId: number,
        relPath: string,
        content: string,
        createOnly: boolean,
        choices: Record<string, string>,
      ) => Promise<void>;
    } | null;
    if (!app || typeof app.SaveProjectTaskFileWithPluginPins !== 'function') {
      throw new Error('Project task file plugin pins require the current desktop backend');
    }
    await app.SaveProjectTaskFileWithPluginPins(projectId, relPath, content, createOnly, pins);
  },

  async renameTaskFile(projectId: number, oldPath: string, newPath: string): Promise<void> {
    const app = getApp();
    if (!app || typeof app.RenameProjectTaskFile !== 'function') {
      throw new Error('Project task files require the current desktop backend');
    }
    await app.RenameProjectTaskFile(projectId, oldPath, newPath);
  },

  async deleteTaskFile(projectId: number, relPath: string): Promise<void> {
    const app = getApp();
    if (!app || typeof app.DeleteProjectTaskFile !== 'function') {
      throw new Error('Project task files require the current desktop backend');
    }
    await app.DeleteProjectTaskFile(projectId, relPath);
  },

  list: () => projectApi.listProjects(),
  get: (id: number) => projectApi.getProject(id),
  create: (project: Partial<Project>) => projectApi.createProject(project),
  update: (id: number, project: Partial<Project>) => projectApi.updateProject(id, project),
  delete: (id: number) => projectApi.deleteProject(id),
  execute: (projectId: number, options?: ExecutionOptions) => executionApi.executeProject(projectId, options),
};

// 任务执行与历史记录 API
export const executionApi = {
  async history(projectId: number, status: string, page: number): Promise<ExecutionHistoryPage> {
    const app = getApp();
    if (!app?.PageExecutionHistory) throw new Error('Execution pagination requires the current desktop backend');
    return await app.PageExecutionHistory(projectId, status, page);
  },

  async exportReport(id: number): Promise<string> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.ExportExecutionReport(id);
  },

  async executeProject(projectId: number, options?: ExecutionOptions): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    if (options) {
      if (typeof app.ExecuteProjectWithOptions !== 'function') throw new Error('Execution options require the current desktop backend');
      return await app.ExecuteProjectWithOptions(projectId, options);
    }
    return await app.ExecuteProject(projectId);
  },

  async stopExecution(executionId: number): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.StopExecution(executionId);
  },

  async getExecution(executionId: number): Promise<Execution | null> {
    const app = getApp();
    if (!app) return null;
    return await app.GetExecution(executionId);
  },

  async readLog(executionId: number): Promise<string> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.ReadExecutionLog(executionId);
  },

  async readDetails(executionId: number): Promise<ExecutionDetails | null> {
    const app = getApp();
    if (!app?.GetExecutionDetails) return null;
    return await app.GetExecutionDetails(executionId);
  },

  async listExecutions(projectId: number, limit = 50): Promise<Execution[]> {
    const app = getApp();
    if (!app) return [];
    return await app.ListExecutions(projectId, limit);
  },

  async listAllExecutions(limit = 50): Promise<Execution[]> {
    const app = getApp();
    if (!app) return [];
    return await app.ListAllExecutions(limit);
  },

  listAll: (limit = 50) => executionApi.listAllExecutions(limit),
  list: (projectId: number, limit = 50) => executionApi.listExecutions(projectId, limit),
  get: (executionId: number) => executionApi.getExecution(executionId),
  stop: (executionId: number) => executionApi.stopExecution(executionId),
  execute: (projectId: number, options?: ExecutionOptions) => executionApi.executeProject(projectId, options),
};

// 全局配置 API
export type VaultPassSource = 'unset' | 'environment' | 'workspace';

export const configApi = {
  async getVaultPassSource(): Promise<VaultPassSource> {
    return await getApp().GetVaultPassSource();
  },

  async setVaultPassphrase(passphrase: string): Promise<VaultPassSource> {
    return await getApp().SetVaultPassphrase(passphrase);
  },

  async encryptVaultValue(plaintext: string): Promise<string> {
    return await getApp().EncryptVaultValue(plaintext);
  },

  async getGlobalConfig(): Promise<GlobalConfig | null> {
    const app = getApp();
    if (!app) return null;
    return await app.GetGlobalConfig();
  },

  async updateGlobalConfig(cfg: Partial<GlobalConfig>): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.UpdateGlobalConfig(cfg);
  },

  async getDefaultWorkspaceDir(): Promise<string> {
    const app = getApp();
    if (!app || typeof app.GetDefaultWorkspaceDir !== 'function') return '';
    return await app.GetDefaultWorkspaceDir();
  },

  async getActiveWorkspaceDir(): Promise<string> {
    return (await getApp()?.GetActiveWorkspaceDir?.()) || '';
  },

  async exportWorkspaceBackup(passphrase: string): Promise<string> {
    return await getApp().ExportWorkspaceBackup(passphrase);
  },

  async restoreWorkspaceBackup(passphrase: string): Promise<string> {
    return await getApp().RestoreWorkspaceBackup(passphrase);
  },

  async useWorkspaceOnNextStart(directory: string): Promise<void> {
    await getApp().UseWorkspaceOnNextStart(directory);
  },
};

// 角色管理 API
export const roleApi = {
  async getProjectRole(projectId: number, name: string): Promise<RoleFiles> {
    return await getApp().GetProjectRole(projectId, name);
  },
  async saveProjectRole(projectId: number, name: string, create: boolean, files: RoleFiles): Promise<void> {
    await getApp().SaveProjectRole(projectId, name, create, files);
  },
  async saveRoleChanges(roleId: number, projectId: number | undefined, name: string, changes: RoleFileChange[]): Promise<void> {
    if (projectId) await getApp().SaveProjectRoleChanges(projectId, name, changes);
    else await getApp().SavePublicRoleChanges(roleId, changes);
  },

  async saveProjectRoleIfCurrent(
    projectId: number,
    name: string,
    files: RoleFiles,
    base: RoleFiles,
  ): Promise<void> {
    const app = getApp();
    if (!app || typeof app.SaveProjectRoleIfCurrent !== 'function') {
      throw new Error('Project roles require the current desktop backend');
    }
    await app.SaveProjectRoleIfCurrent(projectId, name, files, base);
  },
  async copyToProject(projectId: number, roleId: number): Promise<string> {
    return await getApp().CopyPublicRoleToProject(projectId, roleId);
  },
  async list(): Promise<Role[]> {
    const app = getApp();
    if (!app) return [];
    return await app.ListRoles();
  },
  async getDetail(id: number): Promise<RoleDetail | null> {
    const app = getApp();
    if (!app) return null;
    if (typeof app.GetRoleDetail === 'function') {
      return await app.GetRoleDetail(id);
    }
    const list = await app.ListRoles();
    const r = list.find((x: Role) => x.id === id);
    return r
      ? {
          ...r,
          tasks_content: '',
          vars_content: '',
          handlers_content: '',
          templates_content: '',
        }
      : null;
  },
  async saveWithFiles(
    role: Partial<Role>,
    tasksYaml: string,
    varsYaml: string,
    handlersYaml = '',
    templatesContent = ''
  ): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    if (typeof app.SaveRoleWithFiles === 'function') {
      return await app.SaveRoleWithFiles(
        role,
        tasksYaml,
        varsYaml,
        handlersYaml,
        templatesContent
      );
    }
    if (role.id && role.id > 0) {
      await app.UpdateRole(role.id, role);
      return role.id;
    }
    return await app.CreateRole(role);
  },
  async create(role: Partial<Role>): Promise<number> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.CreateRole(role);
  },
  async update(id: number, role: Partial<Role>): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.UpdateRole(id, role);
  },
  async delete(id: number): Promise<void> {
    const app = getApp();
    if (!app) throw new Error('Wails bridge not available');
    return await app.DeleteRole(id);
  },

  async listPublicFiles(roleId: number): Promise<RoleFileEntry[]> {
    const app = getApp();
    if (!app || typeof app.ListPublicRoleFiles !== 'function') return [];
    return (await app.ListPublicRoleFiles(roleId)) ?? [];
  },

  async readPublicFile(roleId: number, section: RoleFileSection, relPath: string): Promise<string> {
    const app = getApp();
    if (!app || typeof app.ReadPublicRoleFile !== 'function') {
      throw new Error('Role multi-file editing requires the current desktop backend');
    }
    return await app.ReadPublicRoleFile(roleId, section, relPath);
  },

  async savePublicFile(roleId: number, section: RoleFileSection, relPath: string, content: string, createOnly = false): Promise<void> {
    const app = getApp();
    if (!app || typeof app.SavePublicRoleFile !== 'function') {
      throw new Error('Role multi-file editing requires the current desktop backend');
    }
    await app.SavePublicRoleFile(roleId, section, relPath, content, createOnly);
  },

  async renamePublicFile(roleId: number, section: RoleFileSection, oldPath: string, newPath: string): Promise<void> {
    const app = getApp();
    if (!app || typeof app.RenamePublicRoleFile !== 'function') {
      throw new Error('Role multi-file editing requires the current desktop backend');
    }
    await app.RenamePublicRoleFile(roleId, section, oldPath, newPath);
  },

  async deletePublicFile(roleId: number, section: RoleFileSection, relPath: string): Promise<void> {
    const app = getApp();
    if (!app || typeof app.DeletePublicRoleFile !== 'function') {
      throw new Error('Role multi-file editing requires the current desktop backend');
    }
    await app.DeletePublicRoleFile(roleId, section, relPath);
  },

  async listProjectFiles(projectId: number, roleName: string): Promise<RoleFileEntry[]> {
    const app = getApp();
    if (!app || typeof app.ListProjectRoleFiles !== 'function') return [];
    return (await app.ListProjectRoleFiles(projectId, roleName)) ?? [];
  },

  async readProjectFile(projectId: number, roleName: string, section: RoleFileSection, relPath: string): Promise<string> {
    const app = getApp();
    if (!app || typeof app.ReadProjectRoleFile !== 'function') {
      throw new Error('Project role multi-file editing requires the current desktop backend');
    }
    return await app.ReadProjectRoleFile(projectId, roleName, section, relPath);
  },

  async saveProjectFile(projectId: number, roleName: string, section: RoleFileSection, relPath: string, content: string, createOnly = false): Promise<void> {
    const app = getApp();
    if (!app || typeof app.SaveProjectRoleFile !== 'function') {
      throw new Error('Project role multi-file editing requires the current desktop backend');
    }
    await app.SaveProjectRoleFile(projectId, roleName, section, relPath, content, createOnly);
  },

  async renameProjectFile(projectId: number, roleName: string, section: RoleFileSection, oldPath: string, newPath: string): Promise<void> {
    const app = getApp();
    if (!app || typeof app.RenameProjectRoleFile !== 'function') {
      throw new Error('Project role multi-file editing requires the current desktop backend');
    }
    await app.RenameProjectRoleFile(projectId, roleName, section, oldPath, newPath);
  },

  async deleteProjectFile(projectId: number, roleName: string, section: RoleFileSection, relPath: string): Promise<void> {
    const app = getApp();
    if (!app || typeof app.DeleteProjectRoleFile !== 'function') {
      throw new Error('Project role multi-file editing requires the current desktop backend');
    }
    await app.DeleteProjectRoleFile(projectId, roleName, section, relPath);
  },
};

export interface PluginTextRoot {
  target: { address: string; port: number; user: string };
  roots: Record<string, string>;
  become?: { method: 'sudo' | 'su'; user: string };
}

export interface PluginHTTPEndpoint {
  method: 'GET' | 'HEAD' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  url?: string;
  location?: 'control' | 'target';
  allowAuthorization?: boolean;
  appendPathSegment?: boolean;
  queryKeys?: string[];
}

export interface PluginApprovalScopes {
  firewallPorts?: { port: number; protocol: 'tcp' | 'udp' }[];
  serviceUnits?: Record<string, string[]>;
  probeEndpoints?: Record<string, { host: string; port: number; location: 'control' | 'target'; tls?: boolean }>;
  packages?: string[];
  artifactSources?: Record<string, { url: string; sha256: string; format: 'zip' | 'tar.gz' | 'raw'; redirectHosts?: string[] }>;
  textRoots?: PluginTextRoot[];
  httpEndpoints?: Record<string, PluginHTTPEndpoint>;
  commandProfiles?: string[];
}

export interface PluginApprovalAsset {
  id: number;
  name: string;
  groups: number[] | null;
  target: PluginTextRoot['target'];
  issue?: string;
}

export interface PluginApprovalInventory {
  hosts: PluginApprovalAsset[];
  groups: { id: number; name: string }[];
}

export interface ManagedPlugin {
  info: ExternalPluginInfo & {
    version: string;
    sha256: string;
    manifest: {
      permissions: string[];
    };
  };
  upgradeProjects?: number[];
  approval?: PluginApprovalScopes & { grants: string[]; approvedAt: string };
}

interface PluginManagement {
  plugins: ManagedPlugin[];
  projects: { id: number; name: string; pins?: Record<string, { version: string; sha256: string }>; lockError?: string }[];
}

const pluginApi = {
  async approvalTargets(): Promise<PluginApprovalInventory> {
    return await getApp().GetPluginApprovalTargets();
  },
  async validateTask(id: string, digest: string, args: Record<string, unknown>): Promise<{ path: string; message: string }[]> {
    return (await getApp().ValidatePluginTask(id, digest, args)) ?? [];
  },
  async list(): Promise<PluginManagement> {
    return await getApp().GetPluginManagement();
  },
  async install(directory: boolean): Promise<ManagedPlugin | null> {
    return await getApp().InstallLocalPlugin(directory);
  },
  async suggestedScopes(id: string, digest: string): Promise<PluginApprovalScopes> {
    return await getApp().GetPluginSuggestedScopes(id, digest);
  },
  async approve(id: string, digest: string, scopes: PluginApprovalScopes): Promise<void> {
    await getApp().ApproveLocalPlugin(id, digest, scopes);
  },
  async revoke(id: string, digest: string): Promise<void> {
    await getApp().RevokeLocalPlugin(id, digest);
  },
  async upgradeProject(project: number, id: string, previous: string, digest: string): Promise<void> {
    await getApp().UpgradeProjectPlugin(project, id, previous, digest);
  },
  async changeProject(project: number, id: string, previous: string, digest: string): Promise<void> {
    await getApp().ChangeProjectPlugin(project, id, previous, digest);
  },
  async uninstall(id: string, digest: string): Promise<void> {
    await getApp().UninstallLocalPlugin(id, digest);
  },
};

export interface TerminalTextFile {
  path: string;
  content: string;
  size: number;
  modified: string;
  mode: number;
}

export interface QuickConnectInput {
  host: string;
  port: number;
  user: string;
  auth_type: 'password' | 'key' | 'credential' | 'agent';
  password?: string;
  key_path?: string;
  key_passphrase?: string;
  credential_id?: number;
  trust_host_key?: boolean;
  trusted_fingerprint?: string;
  save_to_inventory?: boolean;
  save_name?: string;
  language?: string;
}

export interface QuickConnectResult {
  url?: string;
  host_id: number;
  name: string;
  ip: string;
  port: number;
  user: string;
  requires_trust?: boolean;
  host_key_type?: string;
  fingerprint?: string;
}

export interface TerminalHostMetrics {
  supported: boolean;
  cpu_percent: number;
  mem_used_bytes: number;
  mem_total_bytes: number;
  mem_percent: number;
  load1: string;
  load5: string;
  load15: string;
  disk_used_bytes: number;
  disk_total_bytes: number;
  disk_percent: number;
  net_rx_bps: number;
  net_tx_bps: number;
  uptime_sec: number;
  sampled_at: string;
  reason?: string;
}

export interface LocalTerminalCapability {
  supported: boolean;
  platform: string;
  backend: string;
  shell?: string;
  reason?: string;
}

export type ScheduledTargetType = 'playbook' | 'security_audit';
export type MisfirePolicy = 'skip' | 'run_once';
export type NotifyPolicy = 'none' | 'on_failure' | 'on_change_or_failure' | 'always';
export type NotificationChannelKind = 'feishu' | 'dingtalk' | 'wecom' | 'telegram' | 'slack' | 'discord' | 'custom';

export interface CronPreviewResult {
  valid: boolean;
  error?: string;
  normalized?: string;
  next_runs: string[];
}

export interface ScheduledTaskInput {
  name: string;
  enabled: boolean;
  cron_expr: string;
  target_type: ScheduledTargetType;
  target_ref: string;
  check_mode: boolean;
  extra_vars: string;
  misfire_policy: MisfirePolicy;
  notify_policy: NotifyPolicy;
  notify_desktop: boolean;
  channel_ids: number[];
}

export interface ScheduledTask extends ScheduledTaskInput {
  id: number;
  target_name: string;
  next_run: number;
  last_run_at: number;
  last_execution_id: number;
  last_status: string;
  last_error: string;
}

export interface NotificationChannelInput {
  name: string;
  kind: NotificationChannelKind;
  enabled: boolean;
  url?: string;
  secret?: string;
  clear_secret?: boolean;
  bot_token?: string;
  chat_id?: string;
  base_url?: string;
  headers?: Record<string, string>;
}

export interface NotificationChannel {
  id: number;
  name: string;
  kind: NotificationChannelKind;
  enabled: boolean;
  has_url: boolean;
  url_preview: string;
  has_secret: boolean;
  has_token: boolean;
  chat_id?: string;
  header_keys?: string[];
}

export interface DesktopNotificationEvent {
  task_id: number;
  task_name: string;
  target_name: string;
  execution_id: number;
  status: string;
  check_mode: boolean;
  summary_text: string;
  error?: string;
  timestamp: string;
}

const scheduleApi = {
  async previewCron(expr: string, count = 5): Promise<CronPreviewResult> {
    const app = getApp();
    if (!app?.PreviewCronSchedule) {
      return { valid: false, error: 'Cron preview requires the current desktop backend', next_runs: [] };
    }
    return await app.PreviewCronSchedule(expr, count);
  },
  async listTasks(): Promise<ScheduledTask[]> {
    const app = getApp();
    if (!app?.ListScheduledTasks) return [];
    return (await app.ListScheduledTasks()) ?? [];
  },
  async listProjectTasks(projectId: number): Promise<ScheduledTask[]> {
    const app = getApp();
    if (!app?.ListProjectScheduledTasks) return [];
    return (await app.ListProjectScheduledTasks(projectId)) ?? [];
  },
  async createTask(input: ScheduledTaskInput): Promise<number> {
    const app = getApp();
    if (!app?.CreateScheduledTask) throw new Error('Scheduled tasks require the current desktop backend');
    return await app.CreateScheduledTask(input);
  },
  async updateTask(id: number, input: ScheduledTaskInput): Promise<void> {
    const app = getApp();
    if (!app?.UpdateScheduledTask) throw new Error('Scheduled tasks require the current desktop backend');
    await app.UpdateScheduledTask(id, input);
  },
  async toggleTask(id: number, enabled: boolean): Promise<void> {
    const app = getApp();
    if (!app?.ToggleScheduledTask) throw new Error('Scheduled tasks require the current desktop backend');
    await app.ToggleScheduledTask(id, enabled);
  },
  async deleteTask(id: number): Promise<void> {
    const app = getApp();
    if (!app?.DeleteScheduledTask) throw new Error('Scheduled tasks require the current desktop backend');
    await app.DeleteScheduledTask(id);
  },
  async runTaskNow(id: number): Promise<number> {
    const app = getApp();
    if (!app?.RunScheduledTaskNow) throw new Error('Scheduled tasks require the current desktop backend');
    return await app.RunScheduledTaskNow(id);
  },
  async listChannels(): Promise<NotificationChannel[]> {
    const app = getApp();
    if (!app?.ListNotificationChannels) return [];
    return (await app.ListNotificationChannels()) ?? [];
  },
  async createChannel(input: NotificationChannelInput): Promise<number> {
    const app = getApp();
    if (!app?.CreateNotificationChannel) throw new Error('Notification channels require the current desktop backend');
    return await app.CreateNotificationChannel(input);
  },
  async updateChannel(id: number, input: NotificationChannelInput): Promise<void> {
    const app = getApp();
    if (!app?.UpdateNotificationChannel) throw new Error('Notification channels require the current desktop backend');
    await app.UpdateNotificationChannel(id, input);
  },
  async deleteChannel(id: number): Promise<void> {
    const app = getApp();
    if (!app?.DeleteNotificationChannel) throw new Error('Notification channels require the current desktop backend');
    await app.DeleteNotificationChannel(id);
  },
  async testChannel(id: number): Promise<void> {
    const app = getApp();
    if (!app?.TestNotificationChannel) throw new Error('Notification channels require the current desktop backend');
    await app.TestNotificationChannel(id);
  },
};

import type {
  AuditPolicy,
  SecurityAuditReport,
  SecurityAuditReportSummary,
  SecurityAuditScope,
} from './security-audit-utils';

export type {
  AuditPolicy,
  SecurityAuditProgress,
  SecurityAuditReport,
  SecurityAuditReportSummary,
  SecurityAuditScope,
  SecurityAuditTargetRef,
  SecurityFinding,
  SecurityHostReport,
  SecuritySeverity,
} from './security-audit-utils';

export interface AuditPlanDocument {
  id: number;
  name: string;
  source: string;
  pins: Record<string, string>;
}

export interface AuditPlanRelease {
  id: number;
  plan_id: number;
  name: string;
  digest: string;
}

interface AuditPlanBridge {
  ListAuditPlans(): Promise<Pick<AuditPlanDocument, 'id' | 'name'>[]>;
  NewAuditBaseline(english: boolean, kind: 'quick' | 'standard' | 'production'): Promise<string>;
  NewAuditPlanTemplate(english: boolean): Promise<string>;
  GetAuditPlan(id: number): Promise<AuditPlanDocument>;
  SaveAuditPlan(base: AuditPlanDocument, source: string, choices: Record<string, string>): Promise<AuditPlanDocument>;
  DeleteAuditPlan(base: AuditPlanDocument): Promise<void>;
  RunAuditPlanTrial(base: AuditPlanDocument, hostId: number): Promise<SecurityAuditReport>;
  PublishAuditPlan(base: AuditPlanDocument): Promise<AuditPlanRelease>;
  ListAuditPlanReleases(): Promise<AuditPlanRelease[]>;
  GetAuditPlanRelease(id: number): Promise<AuditPlanDocument>;
  PreviewAuditMigration(projectID: number, english: boolean): Promise<{ source: string; mapped: number; pending: number }>;
}

function auditPlans(): AuditPlanBridge {
  const app = getApp();
  if (!app?.RunAuditPlanTrial) throw new Error('Read-only audit plans require the current desktop backend');
  const requireMethod = (name: string, message: string): void => {
    if (typeof app[name] !== 'function') throw new Error(message);
  };
  return {
    ListAuditPlans: () => app.ListAuditPlans(),
    NewAuditBaseline: (english, kind) => app.NewAuditBaseline(english, kind),
    NewAuditPlanTemplate: (english) => app.NewAuditPlanTemplate(english),
    GetAuditPlan: (id) => app.GetAuditPlan(id),
    SaveAuditPlan: (base, source, choices) => app.SaveAuditPlan(base, source, choices),
    DeleteAuditPlan: (base) => app.DeleteAuditPlan(base),
    RunAuditPlanTrial: (base, hostId) => app.RunAuditPlanTrial(base, hostId),
    PublishAuditPlan: async (base) => {
      requireMethod('PublishAuditPlan', 'Publishing audit plans requires the current desktop backend');
      return await app.PublishAuditPlan(base);
    },
    ListAuditPlanReleases: async () => {
      requireMethod('ListAuditPlanReleases', 'Published audit plans require the current desktop backend');
      return (await app.ListAuditPlanReleases()) ?? [];
    },
    GetAuditPlanRelease: async (id) => {
      requireMethod('GetAuditPlanRelease', 'Published audit plans require the current desktop backend');
      return await app.GetAuditPlanRelease(id);
    },
    PreviewAuditMigration: async (projectID, english) => {
      requireMethod('PreviewAuditMigration', 'Legacy project migration preview requires the current desktop backend');
      return await app.PreviewAuditMigration(projectID, english);
    },
  };
}

const securityApi = {
  auditPlans,
  async run(hostIds: number[]): Promise<SecurityAuditReport> {
    const app = getApp();
    if (!app?.RunSecurityAudit) throw new Error('Security audit requires the current desktop backend');
    return await app.RunSecurityAudit(hostIds);
  },
  async runByTarget(
    scope: SecurityAuditScope,
    groupIds: number[],
    hostIds: number[],
    playbookId = 0,
    releaseId = 0,
  ): Promise<SecurityAuditReport> {
    const app = getApp();
    if (playbookId > 0 && releaseId > 0) {
      throw new Error('playbook_id and release_id are mutually exclusive');
    }
    if (releaseId !== 0) {
      if (!Number.isSafeInteger(releaseId) || releaseId < 1) throw new Error('Invalid audit release ID');
      if (typeof app?.RunSecurityAuditRelease !== 'function') throw new Error('Published audit requires the current desktop backend');
      return await app.RunSecurityAuditRelease(scope, groupIds, hostIds, releaseId);
    }
    if (playbookId > 0) {
      if (!app?.RunSecurityAuditWithOptions) throw new Error('Security audit requires the current desktop backend');
      return await app.RunSecurityAuditWithOptions(scope, groupIds, hostIds, playbookId);
    }
    if (typeof app?.RunSecurityAuditWithOptions === 'function') {
      return await app.RunSecurityAuditWithOptions(scope, groupIds, hostIds, 0);
    }
    if (!app?.RunSecurityAuditByTarget) throw new Error('Security audit requires the current desktop backend');
    return await app.RunSecurityAuditByTarget(scope, groupIds, hostIds);
  },
  async getScript(): Promise<string> {
    const app = getApp();
    if (!app?.GetSecurityAuditScript) throw new Error('Security audit requires the current desktop backend');
    return await app.GetSecurityAuditScript();
  },
  async getPolicy(): Promise<AuditPolicy> {
    const app = getApp();
    if (!app?.GetSecurityAuditPolicy) throw new Error('Security audit requires the current desktop backend');
    return await app.GetSecurityAuditPolicy();
  },
  async savePolicy(policy: AuditPolicy): Promise<AuditPolicy> {
    const app = getApp();
    if (!app?.SaveSecurityAuditPolicy) throw new Error('Security audit requires the current desktop backend');
    return await app.SaveSecurityAuditPolicy(policy);
  },
  async resetPolicy(): Promise<AuditPolicy> {
    const app = getApp();
    if (!app?.ResetSecurityAuditPolicy) throw new Error('Security audit requires the current desktop backend');
    return await app.ResetSecurityAuditPolicy();
  },
  async createAuditPlaybook(hostIds: number[]): Promise<number> {
    const app = getApp();
    if (!app?.CreateAuditPlaybook) throw new Error('Security audit requires the current desktop backend');
    return await app.CreateAuditPlaybook(hostIds);
  },
  async listReports(limit = 50): Promise<SecurityAuditReportSummary[]> {
    const app = getApp();
    if (!app?.ListSecurityAuditReports) return [];
    return (await app.ListSecurityAuditReports(limit)) ?? [];
  },
  async getReport(id: number): Promise<SecurityAuditReport> {
    const app = getApp();
    if (!app?.GetSecurityAuditReport) throw new Error('Security audit requires the current desktop backend');
    return await app.GetSecurityAuditReport(id);
  },
  async deleteReport(id: number): Promise<void> {
    const app = getApp();
    if (!app?.DeleteSecurityAuditReport) throw new Error('Security audit requires the current desktop backend');
    await app.DeleteSecurityAuditReport(id);
  },
  async exportHtml(id: number): Promise<string> {
    const app = getApp();
    if (!app?.ExportSecurityAuditHTML) throw new Error('Security audit requires the current desktop backend');
    return await app.ExportSecurityAuditHTML(id);
  },
  async createRemediationPlaybook(templateId: string, hostIds: number[]): Promise<number> {
    const app = getApp();
    if (!app?.CreateRemediationPlaybook) throw new Error('Security audit requires the current desktop backend');
    return await app.CreateRemediationPlaybook(templateId, hostIds);
  },
  async checkHostKeys(ids: number[]): Promise<AssetHostKeyStatus[]> {
    return await inventoryApi.checkReadOnlyInspectionHostKeys(ids);
  },
  async trustHostKeys(items: AssetHostKeyTrustInput[]): Promise<void> {
    await inventoryApi.trustReadOnlyInspectionHostKeys(items);
  },
};

export const api = {
  inventory: inventoryApi,
  plugins: pluginApi,
  projects: projectApi,
  executions: executionApi,
  schedules: scheduleApi,
  security: securityApi,
  config: configApi,
  roles: roleApi,
  terminal: {
    async localCapability(): Promise<LocalTerminalCapability> {
      const app = getApp();
      if (!app || typeof app.GetLocalTerminalCapability !== 'function') {
        return {
          supported: false,
          platform: 'unknown',
          backend: 'unsupported',
          reason: 'Local terminal requires the current desktop backend',
        };
      }
      return await app.GetLocalTerminalCapability();
    },
    async startLocalTab(language: string): Promise<string> {
      const app = getApp();
      if (!app || typeof app.StartLocalTerminalTab !== 'function') {
        throw new Error('Local terminal requires the current desktop backend');
      }
      return await app.StartLocalTerminalTab(language);
    },
    async startTab(hostId: number, language: string): Promise<string> {
      return await getApp().StartTerminalTab(hostId, language);
    },
    async duplicateQuickConnectTab(token: string): Promise<string> {
      return await getApp().DuplicateQuickConnectTab(token);
    },
    async reconnectTab(token: string, agentMode?: AgentMode): Promise<string> {
      return await getApp().ReconnectTerminalTab(token, agentMode ?? '');
    },
    async proxyState(token: string): Promise<TerminalProxyState> {
      return await getApp().GetTerminalProxyState(token);
    },
    async agentStatus(): Promise<TerminalAgent> {
      return await getApp().GetTerminalAgent();
    },
    async saveForward(token: string, rule: ForwardRule): Promise<void> {
      await getApp().SaveTerminalForward(token, rule);
    },
    async changeForward(token: string, id: string, action: 'start' | 'stop' | 'delete'): Promise<void> {
      await getApp().ChangeTerminalForward(token, id, action);
    },
    async stopForwards(token: string): Promise<void> {
      await getApp().StopTerminalForwards(token);
    },

    async listCommands(): Promise<QuickCommand[]> {
      return (await getApp().GetQuickCommands()) ?? [];
    },
    async saveCommands(items: QuickCommand[]): Promise<void> {
      await getApp().SaveQuickCommands(items);
    },
    async importCommandFile(): Promise<QuickCommand[] | null> {
      return await getApp().ImportQuickCommandFile();
    },
    async exportCommandFile(): Promise<void> {
      await getApp().ExportQuickCommandFile();
    },
    async listResponses(): Promise<AutoRespondRule[]> {
      return (await getApp().GetAutoRespondRules()) ?? [];
    },
    async saveResponses(items: AutoRespondRule[]): Promise<void> {
      await getApp().SaveAutoRespondRules(items);
    },
    async listMacros(): Promise<TerminalMacro[]> {
      const app = getApp();
      if (!app || typeof app.GetTerminalMacros !== 'function') return [];
      return (await app.GetTerminalMacros()) ?? [];
    },
    async saveMacros(items: TerminalMacro[]): Promise<void> {
      await getApp().SaveTerminalMacros(items);
    },
    async dropFiles(token: string, directory: string, filenames: string[]): Promise<void> {
      await getApp().UploadDroppedTerminalFiles(token, directory, filenames);
    },
    async startUploadDroppedFiles(token: string, directory: string, filenames: string[]): Promise<TerminalTransfer[]> {
      return (await getApp().StartUploadDroppedTerminalFiles(token, directory, filenames)) ?? [];
    },
    async changeFile(token: string, directory: string, name: string, newName: string, operation: string): Promise<void> {
      await getApp().ChangeTerminalFile(token, directory, name, newName, operation);
    },
    async listFiles(token: string, directory: string): Promise<TerminalDirectory> {
      return await getApp().ListTerminalFiles(token, directory);
    },
    async uploadDirectory(token: string, directory: string): Promise<boolean> {
      return await getApp().UploadTerminalDirectory(token, directory);
    },
    async startUploadDirectory(token: string, directory: string): Promise<TerminalTransfer | null> {
      return (await getApp().StartUploadTerminalDirectory(token, directory)) ?? null;
    },
    async uploadFile(token: string, directory: string): Promise<boolean> {
      return await getApp().UploadTerminalFile(token, directory);
    },
    async startUploadFile(token: string, directory: string): Promise<TerminalTransfer | null> {
      return (await getApp().StartUploadTerminalFile(token, directory)) ?? null;
    },
    async downloadFile(token: string, path: string): Promise<boolean> {
      return await getApp().DownloadTerminalFile(token, path);
    },
    async startDownloadFile(token: string, path: string): Promise<TerminalTransfer | null> {
      return (await getApp().StartDownloadTerminalFile(token, path)) ?? null;
    },
    async listTransfers(token = ''): Promise<TerminalTransfer[]> {
      const app = getApp();
      if (!app || typeof app.ListTerminalTransfers !== 'function') return [];
      return (await app.ListTerminalTransfers(token)) ?? [];
    },
    async cancelTransfer(transferId: string): Promise<void> {
      await getApp().CancelTerminalTransfer(transferId);
    },
    async dismissTransfer(transferId: string): Promise<void> {
      await getApp().DismissTerminalTransfer(transferId);
    },
    async getProxy(hostId: number): Promise<SSHProxySettings> {
      return await getApp().GetHostSSHProxy(hostId);
    },
    async saveProxy(hostId: number, input: Omit<SSHProxySettings, 'has_password'> & { password: string; keep_password: boolean }): Promise<void> {
      await getApp().SaveHostSSHProxy(hostId, input);
    },
    async listPresets(): Promise<TerminalPreset[]> {
      return (await getApp().GetTerminalPresets()) ?? [];
    },
    async savePresets(presets: TerminalPreset[]): Promise<void> {
      await getApp().SaveTerminalPresets(presets);
    },
    async startSessionLog(token: string, hostName: string, withTimestamps: boolean): Promise<string> {
      return await getApp().StartTerminalSessionLog(token, hostName, withTimestamps);
    },
    async stopSessionLog(token: string): Promise<string> {
      return await getApp().StopTerminalSessionLog(token);
    },
    async sessionLogPath(token: string): Promise<string> {
      const app = getApp();
      if (!app || typeof app.GetTerminalSessionLogPath !== 'function') return '';
      return await app.GetTerminalSessionLogPath(token);
    },
    async exportLog(hostName: string, content: string): Promise<string> {
      return await getApp().ExportTerminalLog(hostName, content);
    },
    async readTextFile(token: string, remotePath: string): Promise<TerminalTextFile> {
      return await getApp().ReadTerminalTextFile(token, remotePath);
    },
    async writeTextFile(token: string, remotePath: string, content: string): Promise<void> {
      await getApp().WriteTerminalTextFile(token, remotePath, content);
    },
    async startQuickConnect(input: QuickConnectInput): Promise<QuickConnectResult> {
      return await getApp().StartQuickConnectTab(input);
    },
    async sampleHostMetrics(token: string): Promise<TerminalHostMetrics> {
      return await getApp().SampleTerminalHostMetrics(token);
    },
  },
};

export default api;
