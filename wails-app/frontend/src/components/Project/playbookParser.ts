import * as yaml from 'js-yaml';
import type { TaskItem } from './pluginSchema';

export interface ParsedPlaybook {
  name: string;
  hosts: string;
  gatherFacts: boolean;
  roles: string[];
  globalVars: Record<string, any>;
  vars: Record<string, any>;
  allVars: Record<string, any>;
  inventory: Record<string, { hosts: string[]; vars?: Record<string, any> }>;
  tasks: TaskItem[];
  rawObject?: any;
  parseError?: string;
  visualError?: string;
  playIndex?: number;
}

export interface YamlValidationResult {
  valid: boolean;
  line?: number;
  column?: number;
  message?: string;
}

const yamlOptions = { indent: 2, lineWidth: -1, noRefs: true };
const clone = <T,>(value: T): T => structuredClone(value);
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
export const isMapping = (value: any): value is Record<string, any> =>
  value !== null && typeof value === 'object' && !Array.isArray(value);

// Inspect source tokens before JS number conversion. Quoted scalars, comments
// and block text are safe. Keep the original YAML editor available on refusal.
export function visualYamlError(text: string): string | undefined {
  let events;
  try { events = yaml.parseEvents(text, {}); } catch { return; } // syntax errors handled by load
  for (const event of events) {
    if (event.type === yaml.EVENT_ALIAS || ('tagStart' in event && event.tagStart >= 0)) {
      return '请使用 YAML 编辑带标签或别名的文档 · Edit tagged or aliased values in YAML.';
    }
    if (event.type !== yaml.EVENT_SCALAR || event.style !== yaml.SCALAR_STYLE_PLAIN) continue;
    const token = yaml.getScalarValue(text, event);
    const ambiguous = /^[+-]?(?:0[0-9_]|0[xob][\da-f_]|\.inf$|\.nan$)/i.test(token)
      || /^[+-]?(?=[\d.])[\d_]*_[\d_]*(?:\.[\d_]*)?(?:e[+-]?[\d_]+)?$/i.test(token)
      || /^\d{4}-\d\d?-\d\d?(?:$|[Tt\s])/.test(token);
    const numeric = /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(token);
    if (ambiguous || (numeric && (!Number.isFinite(Number(token)) ||
        (Number.isInteger(Number(token)) && (!Number.isSafeInteger(Number(token)) || /[.e]/i.test(token)))))) {
      const line = text.slice(0, event.valueStart).split('\n').length;
      return '第 ' + line + ' 行的值可能改变类型或精度，请使用 YAML · Use YAML to preserve the value on line ' + line;
    }
  }
}

export function loadEditableYaml(text: string): unknown {
  const issue = visualYamlError(text);
  if (issue) throw new Error(issue);
  return yaml.load(text);
}

export function validateYaml(text: string): YamlValidationResult {
  try {
    yaml.load(text);
    return { valid: true };
  } catch (error: any) {
    return { valid: false, line: error.mark && error.mark.line + 1,
      column: error.mark && error.mark.column + 1, message: error.reason || error.message };
  }
}

export function editablePlays(doc: any): Record<string, any>[] {
  if (Array.isArray(doc)) return doc;
  if (!isMapping(doc)) return [];
  if (Array.isArray(doc.plays)) return doc.plays;
  return [doc];
}

export function getPlaybookCounts(text: string): { plays: number; tasks: number } {
  const plays = editablePlays(parsePlaybookYaml(text).rawObject);
  return { plays: plays.length, tasks: plays.reduce((total, play) => total + (play.tasks?.length || 0), 0) };
}

export function parsePlaybookYaml(text: string, playIndex = 0): ParsedPlaybook {
  const result: ParsedPlaybook = {
    name: 'Play', hosts: 'all', gatherFacts: true, roles: [], globalVars: {}, vars: {}, allVars: {}, inventory: {}, tasks: [], playIndex,
  };
  try {
    const doc: any = yaml.load(text);
    if (!isMapping(doc) && !Array.isArray(doc)) throw new Error('Playbook 必须是 YAML 映射或 Play 数组');
    if (isMapping(doc) && 'plays' in doc && !Array.isArray(doc.plays)) throw new Error('plays 必须是数组');
    const plays = editablePlays(doc);
    if (plays.length === 0 || plays.some((play) => !isMapping(play))) throw new Error('至少需要一个有效的 Play');
    for (const play of plays) {
      if (play.gather_facts !== undefined && typeof play.gather_facts !== 'boolean') throw new Error('gather_facts must be a boolean');
      if (play.hosts !== undefined && typeof play.hosts !== 'string') throw new Error('hosts must be a string');
      if (play.roles !== undefined && (!Array.isArray(play.roles) || play.roles.some((r: unknown) => typeof r !== 'string'))) {
        throw new Error('roles must be a list of names');
      }
      for (const key of ['tasks', 'handlers']) {
        if (play[key] !== undefined && (!Array.isArray(play[key]) || play[key].some((task: unknown) => !isMapping(task)))) {
          throw new Error(key + ' 必须是任务映射的数组');
        }
      }
    }
    const index = Math.max(0, Math.min(playIndex, plays.length - 1));
    const play = plays[index];
    const flat = doc === play;
    const { groups, allVars } = normalizeInventory(doc.inventory);
    return {
      ...result,
      name: String(play.name ?? 'Play ' + (index + 1)),
      hosts: String(play.hosts ?? 'all'),
      gatherFacts: play.gather_facts === false ? false : true,
      roles: Array.isArray(play.roles) ? play.roles.map(String) : [],
      globalVars: isMapping(doc.vars) ? { ...doc.vars } : {},
      vars: !flat && isMapping(play.vars) ? { ...play.vars } : {},
      inventory: groups,
      allVars,
      tasks: (play.tasks || []).map(normalizeTask),
      rawObject: doc,
      visualError: visualYamlError(text),
      playIndex: index,
    };
  } catch (error) {
    result.parseError = error instanceof Error ? error.message : String(error);
    return result;
  }
}

export function validatePlaybookYaml(text: string): YamlValidationResult {
  const syntax = validateYaml(text);
  if (!syntax.valid) return syntax;
  const parsed = parsePlaybookYaml(text);
  return parsed.parseError ? { valid: false, message: parsed.parseError } : syntax;
}

function inventoryHostNames(hosts: any): string[] {
  if (Array.isArray(hosts)) return hosts.flatMap((host) => isMapping(host) ? Object.keys(host) : [String(host)]);
  return isMapping(hosts) ? Object.keys(hosts) : [];
}

function normalizeInventory(raw: any) {
  const entries = Object.entries(isMapping(raw) ? raw : {});
  return {
    groups: Object.fromEntries(entries.flatMap(([name, group]) => name === 'all' || !isMapping(group) ? [] : [[name, {
      hosts: inventoryHostNames(group.hosts),
      vars: isMapping(group.vars) ? group.vars : {},
    }]])) as ParsedPlaybook['inventory'],
    allVars: isMapping(raw?.all?.vars) ? raw.all.vars : {},
  };
}

function conditionText(value: unknown): string {
  if (!Array.isArray(value)) return String(value);
  return value.map(part => '(' + conditionText(part) + ')').join(' && ') || 'true';
}

export function normalizeTask(raw: any, index = 0): TaskItem {
  if (!isMapping(raw)) throw new Error('任务必须是 YAML 映射');
  return {
    rawTask: clone(raw),
    id: 'task_' + index + '_' + Math.random().toString(36).slice(2),
    name: String(raw.name ?? ''),
    type: typeof raw.type === 'string' ? raw.type : Array.isArray(raw.block) ? 'block' : '',
    action_args: isMapping(raw.args) ? { ...raw.args } : {},
    when: raw.when === undefined ? undefined : conditionText(raw.when),
    register: raw.register,
    ignore_errors: raw.ignore_errors,
    retries: raw.retries,
    delay: raw.delay,
    tags: Array.isArray(raw.tags) ? raw.tags : undefined,
    loop: Array.isArray(raw.loop) ? raw.loop : undefined,
    notify: Array.isArray(raw.notify) ? raw.notify : undefined,
    delegate_to: raw.delegate_to,
    connection: raw.connection,
    run_once: raw.run_once,
    timeout: raw.timeout,
    become: raw.become,
    become_method: raw.become_method,
    become_user: raw.become_user,
    failed_when: raw.failed_when === undefined ? undefined : String(raw.failed_when),
    changed_when: raw.changed_when === undefined ? undefined : String(raw.changed_when),
  };
}

export function taskObject(task: TaskItem): Record<string, any> {
  const raw = clone(task.rawTask || {});
  const baseline = task.rawTask && normalizeTask(task.rawTask);
  const keys = ['when', 'tags', 'loop', 'delegate_to', 'connection', 'run_once', 'timeout', 'become', 'become_method',
    'become_user', 'notify', 'failed_when', 'changed_when', 'ignore_errors', 'register', 'retries', 'delay'] as const;
  for (const key of keys) {
    if (baseline && same(task[key], baseline[key])) continue;
    if (task[key] === undefined || task[key] === '') delete raw[key];
    else raw[key] = clone(task[key]);
  }
  if (!baseline || task.name !== baseline.name) {
    if (task.name) raw.name = task.name;
    else delete raw.name;
  }
  if (!baseline || task.type !== baseline.type) {
    if (task.type && task.type !== 'block') raw.type = task.type;
    else delete raw.type;
  }
  if (!baseline || !same(task.action_args, baseline.action_args)) {
    if (Object.keys(task.action_args).length) raw.args = clone(task.action_args);
    else delete raw.args;
  }
  return raw;
}

export const blockSections = ['block', 'rescue', 'always'] as const;
export type BlockSection = typeof blockSections[number];
export type BlockTasks = Partial<Record<BlockSection, TaskItem[]>>;

export function readBlockTasks(task: TaskItem | null): BlockTasks {
  const sections: BlockTasks = {};
  for (const key of blockSections) {
    const raw = task?.rawTask?.[key];
    if (raw === undefined) continue;
    if (!Array.isArray(raw) || raw.some(item => !isMapping(item))) {
      throw new Error(key + ' must be a list of task mappings');
    }
    sections[key] = raw.map(normalizeTask);
  }
  return sections;
}

export function writeBlockTask(task: TaskItem, name: string, sections: BlockTasks): TaskItem {
  const document = taskObject({ ...task, name, type: 'block', action_args: {} });
  delete document.type;
  delete document.args;
  for (const key of blockSections) {
    const tasks = sections[key];
    if (tasks) document[key] = tasks.map(taskObject);
    else delete document[key];
  }
  document.block ??= [];
  return { ...normalizeTask(document), id: task.id };
}

export function dumpPlaybookYaml(data: ParsedPlaybook): string {
  if (data.parseError) throw new Error(data.parseError);
  if (data.visualError) throw new Error(data.visualError);
  const original = clone(data.rawObject || {});
  const root: any = Array.isArray(original) ? { plays: original } : original;
  // Flat roles and tasks share a single implicit play. Only introduce an
  // explicit play when the edit requires a play-specific scope.
  if (!Array.isArray(root.plays) && (Object.keys(data.vars).length || data.hosts !== (root.hosts ?? 'all'))) {
    const play: any = {};
    for (const key of ['name', 'hosts', 'gather_facts', 'roles', 'tasks', 'serial']) {
      if (root[key] !== undefined) { play[key] = root[key]; delete root[key]; }
    }
    root.plays = [play];
  }
  const index = data.playIndex ?? 0;
  const play = root.plays?.[index] ?? root;
  const rawPlay = editablePlays(data.rawObject)[index] || {};
  if (play.name !== undefined || data.name !== 'Play ' + (index + 1)) play.name = data.name || 'Play ' + (index + 1);
  if (play !== root || play.hosts !== undefined) play.hosts = data.hosts || 'all';
  if (rawPlay.gather_facts !== undefined || !data.gatherFacts) {
    play.gather_facts = data.gatherFacts;
  }
  if (data.roles.length || play.roles) play.roles = clone(data.roles);
  if (Object.keys(data.globalVars).length || isMapping(root.vars)) root.vars = clone(data.globalVars);
  if (play !== root && (Object.keys(data.vars).length || play.vars)) play.vars = clone(data.vars);

  const before = normalizeInventory(root.inventory);
  if (!same(before.groups, data.inventory) || !same(before.allVars, data.allVars)) {
    const prior = isMapping(root.inventory) ? root.inventory : {};
    root.inventory = Object.fromEntries(Object.entries(data.inventory).map(([name, group]) => {
      const previous = prior[name] || {};
      const changed = !same(before.groups[name]?.hosts, group.hosts);
      const hosts = changed
        ? isMapping(previous.hosts)
          ? Object.fromEntries(group.hosts.map((host) => [host, previous.hosts[host] ?? {}]))
          : group.hosts.map((host) => Array.isArray(previous.hosts)
            ? previous.hosts.find((entry: any) => isMapping(entry) && entry[host] !== undefined) ?? host : host)
        : previous.hosts;
      return [name, { ...previous, hosts, vars: group.vars || {} }];
    }));
    if (prior.all || Object.keys(data.allVars).length) root.inventory.all = { ...prior.all, vars: data.allVars };
  }

  if (rawPlay.tasks !== undefined || data.tasks.length > 0) play.tasks = data.tasks.map(taskObject);
  return yaml.dump(root, yamlOptions);
}

export function parseTasksYaml(text: string): TaskItem[] {
  const documents = yaml.loadAll(text);
  if (documents.length === 0) return [];
  const [raw] = documents;
  if (documents.length !== 1 || !Array.isArray(raw)) throw new Error('任务文件必须是 YAML 数组');
  return raw.map(normalizeTask);
}

export function dumpTasksYaml(tasks: TaskItem[]): string {
  return yaml.dump(tasks.map(taskObject), yamlOptions);
}

export function dumpTaskYaml(task: TaskItem): string {
  return yaml.dump(taskObject(task), yamlOptions);
}

export function argumentRequired(type: string, field: import('./pluginSchema').PluginArg, args: Record<string, unknown>): boolean {
  if (!field.required) return false;
  if (type === 'systemd' && field.key === 'name' && !args.state &&
      (args.enabled === undefined || args.enabled === '')) {
    const reload = String(args.daemon_reload);
    return !(/^(true|yes|1)$/i.test(reload) || reload.includes('{{'));
  }
  if (field.requiredState) return !args.state || args.state === field.requiredState;
  return true;
}

// Only rewrite edited fields. Imported arguments can include types or future
// fields the visual form does not know about.
export function parseTaskArguments(
  plugin: import('./pluginSchema').PluginDefinition,
  original: Record<string, any>,
  draft: Record<string, string>,
  validate: boolean,
): Record<string, any> {
  if (plugin.mappingArgs) {
    const args = draft.args === undefined ? original : loadEditableYaml(draft.args) ?? {};
    if (!isMapping(args)) throw new Error('args must be a YAML mapping');
    if (validate && !Object.keys(args).length) throw new Error('set_fact requires at least one variable');
    return args;
  }

  const args = { ...original };
  for (const field of plugin.args) {
    const input = draft[field.key];
    if (input === undefined) continue;
    const text = input.trim();
    if (!input && !(plugin.external && field.required && ['text', 'textarea', 'password'].includes(field.type))) {
      delete args[field.key];
      continue;
    }
    if (/^\{\{[\s\S]+\}\}$/.test(text)) {
      args[field.key] = input;
      continue;
    }
    let value: any = input;
    if (field.type === 'number') {
      if (!plugin.external && !/^\d+$/.test(input)) throw new Error(field.key + ' must be an unsigned integer');
      value = Number(text);
      if (field.decimal
        ? !/^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(text) || !Number.isFinite(value)
        : !/^[+-]?\d+$/.test(text) || !Number.isSafeInteger(value)) {
        throw new Error(field.key + (field.decimal ? ' must be a number' : ' must be an integer'));
      }
    }
    if (field.type === 'boolean') {
      if (text === 'true' || text === 'false') value = text === 'true';
      else if (plugin.external || !/^(yes|no|true|false|1|0)$/i.test(input)) throw new Error(field.key + ' must be a boolean');
    }
    if (field.type === 'yaml') {
      if (!text) throw new Error(field.key + ' requires a YAML value');
      value = loadEditableYaml(input);
    }
    if (field.type === 'headers') {
      // Keep a single header line as text. Explicit flow mappings and
      // multi-line YAML remain objects, including numeric-looking values.
      value = text.startsWith('{') || text.includes('\n') ? loadEditableYaml(input) : input;
    }
    if (field.type === 'mapping' || field.type === 'list' || field.type === 'expression') {
      if (field.type === 'expression' && !/^(\[|-(?:\s|$))/.test(text)) value = input;
      else if (field.type === 'expression' && text.startsWith('[') && !text.endsWith(']')) value = input;
      else value = loadEditableYaml(input);
      if (field.type === 'mapping' ? !isMapping(value) : field.type === 'list' ? !Array.isArray(value) :
        typeof value !== 'string' && (!Array.isArray(value) || value.some((item) => typeof item !== 'string'))) {
        throw new Error(field.key + ' has an invalid YAML value (' + field.type + ')');
      }
    }
    args[field.key] = value;
  }
  if (validate) {
    for (const field of plugin.args) {
      if (argumentRequired(plugin.type, field, args) &&
          (args[field.key] === undefined || args[field.key] === null ||
           (!plugin.external && args[field.key] === ''))) {
        throw new Error(field.key + ' is required');
      }
    }
    if (plugin.type === 'wait_for' && !args.path && !args.host && args.port === undefined) throw new Error('wait_for requires path, host or port');
    if (plugin.type === 'assert' && Array.isArray(args.that) && !args.that.length) throw new Error('that requires an expression');
  }
  return args;
}

/**
 * 递归提取任务列表（含 block/rescue/always/compensate）中实际引用到的插件版本钉选。
 * 兼容 TaskItem[]（读取 rawTask 以保留 compensate 等扩展字段）与 yaml.load 得到的原始对象。
 */
export function pinsUsedInTasks(tasks: unknown, choices: Record<string, string>): Record<string, string> {
  const pins: Record<string, string> = {};
  if (!choices || Object.keys(choices).length === 0) return pins;
  const visited = new WeakSet<object>();
  const nestedSections = [...blockSections, 'compensate'] as const;

  function visit(list: unknown) {
    if (!Array.isArray(list) || visited.has(list)) return;
    visited.add(list);
    for (const item of list) {
      if (!isMapping(item)) continue;
      const raw = isMapping(item.rawTask) ? item.rawTask : item;
      const taskType = typeof item.type === 'string'
        ? item.type
        : (typeof raw.type === 'string' ? raw.type : undefined);
      if (taskType && Object.prototype.hasOwnProperty.call(choices, taskType)) {
        pins[taskType] = choices[taskType];
      }
      for (const section of nestedSections) {
        visit(raw[section]);
        if (raw !== item) visit(item[section]);
      }
    }
  }

  visit(tasks);
  return pins;
}

export function pinsUsedInPlaybook(raw: unknown, choices?: Record<string, string>) {
  const pins: Record<string, string> = {};
  if (!choices || !Object.keys(choices).length) return pins;
  const scopes = [...editablePlays(raw)];
  if (isMapping(raw) && Array.isArray(raw.plays)) scopes.push(raw);
  for (const scope of scopes) {
    Object.assign(pins, pinsUsedInTasks(scope.tasks, choices), pinsUsedInTasks(scope.handlers, choices));
  }
  return pins;
}

/**
 * 解析任务文件 YAML 并过滤出实际仍被引用的插件版本钉选。
 */
export function filterPinsUsedInTaskYaml(content: string, choices: Record<string, string>): Record<string, string> {
  if (!choices || Object.keys(choices).length === 0) return {};
  try {
    const documents = yaml.loadAll(content);
    if (documents.length === 1 && Array.isArray(documents[0])) {
      return pinsUsedInTasks(documents[0], choices);
    }
    return {};
  } catch {
    return {};
  }
}
