export type PluginArgType = 'text' | 'textarea' | 'select' | 'boolean' | 'number' | 'mapping' | 'list' | 'expression' | 'password' | 'yaml' | 'headers';

export interface PluginArg {
  key: string;
  label: string;
  type: PluginArgType;
  required?: boolean;
  requiredState?: string;
  options?: string[];
  placeholder?: string;
  description?: string;
  decimal?: boolean;
  sensitive?: boolean;
  itemFields?: PluginArg[];
  maxItems?: number;
  defaultLabel?: string;
}

export interface PluginDefinition {
  type: string;
  name: string;
  icon: string;
  category: 'command' | 'package' | 'system' | 'file' | 'deploy';
  description: string;
  args: PluginArg[];
  mappingArgs?: boolean;
  special?: boolean;
  external?: boolean;
  yamlOnly?: boolean;
  schema?: SchemaField;
  version?: string;
  sha256?: string;
  examples?: PluginExample[];
}

export interface TaskItem {
  rawTask?: Record<string, any>;
  id: string;
  name: string;
  type: string;
  action_args: Record<string, any>;
  when?: string;
  register?: string;
  ignore_errors?: boolean;
  retries?: number;
  delay?: number;
  tags?: string[];
  loop?: any[];
  notify?: string[];
  delegate_to?: string;
  connection?: 'ssh' | 'local';
  run_once?: boolean;
  timeout?: string | number;
  become?: boolean;
  become_method?: string;
  become_user?: string;
  failed_when?: string;
  changed_when?: string;
}

const field = (key: string, type: PluginArgType = 'text', required = false, placeholder?: string): PluginArg =>
  ({ key, label: key, type, required, placeholder });
const state = (...options: string[]): PluginArg => ({ ...field('state', 'select'), options });
const attrs = [field('mode', 'text', false, '0644'), field('owner'), field('group')];
const services = ['started', 'stopped', 'restarted', 'reloaded'];
const container = [
  field('name', 'text', true),
  { ...field('image', 'text', true, 'redis:alpine'), requiredState: 'started' },
  state('started', 'stopped', 'absent'),
  field('ports', 'list', false, '["6379:6379"]'),
  field('env', 'mapping', false, '{APP_ENV: production}'),
];
const pkg = [field('name', 'text', true), state('present', 'absent'),
  { ...field('update_cache', 'select'), options: ['yes', 'no'] }];
const service = [field('name', 'text', true), state(...services), field('enabled', 'boolean')];

export const PLUGIN_DEFINITIONS: PluginDefinition[] = [
  { type: 'shell', name: 'Shell', icon: '⌘', category: 'command', description: 'Run a remote shell command.', args: [
    field('command', 'textarea', true, 'id -un'), field('expect_pairs', 'list', false, '- {prompt: "Continue?", answer: "yes"}'), field('end_prompt'),
  ] },
  { type: 'async_status', name: 'Async Status', icon: '◷', category: 'command', description: 'Query the status and output of a detached async task on the target.', args: [
    field('jid', 'text', true, '{{ job.fleetkite_job_id }}'),
  ] },
  { type: 'expect', name: 'Expect', icon: '↔', category: 'command', description: 'Respond to interactive prompts.', args: [
    field('command', 'textarea', true), field('responses', 'mapping', true, '{"Continue?": "yes"}'), field('end_prompt'), field('timeout', 'number'), field('chdir'), field('output_var'),
  ] },
  { type: 'assert', name: 'Assert', icon: '✓', category: 'command', description: 'Check a CEL expression or list of expressions.', args: [
    field('that', 'expression', true, 'result.rc == 0'), field('success_msg'), field('fail_msg'), field('quiet', 'boolean'),
  ] },
  { type: 'debug', name: 'Debug', icon: '◉', category: 'command', description: 'Show a message or variable.', args: [field('msg', 'textarea'), field('var'), field('verbosity', 'number')] },
  { type: 'fail', name: 'Fail', icon: '!', category: 'command', description: 'Fail the current task with a message.', args: [field('msg'), { ...field('when'), label: 'fail.args.when' }] },
  { type: 'set_fact', name: 'Set Fact', icon: '≔', category: 'command', description: 'Set one or more typed variables for the current play.', args: [], mappingArgs: true },
  { type: 'setup', name: 'Setup', icon: '⌕', category: 'system', description: 'Gather facts from a Linux host.', args: [] },
  { type: 'service', name: 'Service', icon: '⚙', category: 'system', description: 'Manage service state and boot settings.', args: service },
  { type: 'systemd', name: 'Systemd', icon: '⚙', category: 'system', description: 'Manage systemd units and reload the daemon.', args: [...service, field('daemon_reload', 'boolean')] },
  { type: 'user', name: 'User', icon: '♙', category: 'system', description: 'Create, update or remove a Linux account.', args: [
    field('name', 'text', true), state('present', 'absent'), field('uid', 'number'), field('group'), field('groups', 'list'), field('shell'),
    field('home'), field('comment'), field('create_home', 'boolean'), field('remove', 'boolean'), field('password', 'password'),
  ] },
  { type: 'cron', name: 'Cron', icon: '◷', category: 'system', description: 'Manage a named crontab entry.', args: [
    field('name', 'text', true), { ...field('job', 'text', true), requiredState: 'present' }, state('present', 'absent'), field('user'),
    ...['minute', 'hour', 'day', 'month', 'weekday'].map((key) => field(key, 'text', false, '*')), field('disabled', 'boolean'),
  ] },
  { type: 'wait_for', name: 'Wait For', icon: '◷', category: 'system', description: 'Wait for a path or a TCP port on the managed host.', args: [
    field('path'), field('host'), field('port', 'number'), state('started', 'stopped', 'present', 'absent'),
    field('timeout', 'number'), field('delay', 'number'), field('search_regex'), field('exclude_regex'),
  ] },
  { type: 'apt', name: 'APT', icon: '⬚', category: 'package', description: 'Manage Debian packages.', args: pkg },
  { type: 'dnf', name: 'DNF', icon: '⬚', category: 'package', description: 'Manage RPM packages with DNF, with YUM fallback.', args: pkg },
  { type: 'yum', name: 'YUM', icon: '⬚', category: 'package', description: 'Manage packages on hosts with yum.', args: pkg },
  { type: 'file', name: 'File', icon: '▤', category: 'file', description: 'Manage file and directory state and attributes.', args: [
    field('path', 'text', true), state('file', 'directory', 'touch', 'absent'), ...attrs,
  ] },
  { type: 'stat', name: 'Stat', icon: '⌕', category: 'file', description: 'Read file metadata and optional checksums.', args: [
    field('path', 'text', true), field('get_checksum', 'boolean'), field('get_md5', 'boolean'), field('follow', 'boolean'),
  ] },
  { type: 'lineinfile', name: 'Line In File', icon: '≡', category: 'file', description: 'Insert, replace or remove a configuration line.', args: [
    field('path', 'text', true), { ...field('line', 'text', true), requiredState: 'present' }, field('regexp'), state('present', 'absent'),
    field('create', 'boolean'), field('backup', 'boolean'), field('insertbefore'), field('insertafter'), ...attrs,
  ] },
  { type: 'transfer_file', name: 'SFTP Transfer', icon: '↕', category: 'file', description: 'Upload or download a file through SFTP.', args: [
    field('local_path', 'text', true), field('remote_path', 'text', true), { ...field('direction', 'select'), options: ['upload', 'download'] },
    field('recursive', 'boolean'), { ...field('compression', 'select'), options: ['none', 'gzip'], defaultLabel: 'none',
      description: 'Optional gzip stream for recursive uploads over bandwidth-limited links.' }, field('exclude', 'list'), ...attrs,
  ] },
  { type: 'template', name: 'Template', icon: '▤', category: 'file', description: 'Render a local FleetKite template on a managed host.', args: [
    field('src', 'text', true), field('dest', 'text', true), ...attrs,
    { ...field('engine', 'select'), options: ['default', 'gotmpl'] }, field('delimiters', 'list'),
  ] },
  { type: 'unarchive', name: 'Unarchive', icon: '▥', category: 'file', description: 'Extract a local or remote archive on the managed host.', args: [
    field('src', 'text', true), field('dest', 'text', true), field('remote_src', 'boolean'), field('creates'), field('extra_opts'), ...attrs,
  ] },
  { type: 'http', name: 'HTTP', icon: '↔', category: 'system', description: 'Probe an HTTP endpoint from the controller or through the target over SSH.', args: [
    field('url', 'text', true), { ...field('method', 'select'), options: ['GET', 'HEAD', 'OPTIONS', 'POST', 'PUT', 'PATCH', 'DELETE'] },
    { ...field('location', 'select'), options: ['control', 'target'] }, field('status_code', 'yaml', false, '[200, 204]'),
    field('timeout', 'number'), field('headers', 'mapping'), field('json_body', 'yaml'),
    { ...field('body_format', 'select'), options: ['text', 'json'] }, field('return_content', 'boolean'),
  ] },
  { type: 'get_url', name: 'Get URL', icon: '↓', category: 'file', description: 'Download an HTTP(S) resource on the managed host.', args: [
    field('url', 'text', true), field('dest', 'text', true), field('checksum', 'text', false, 'sha256:<digest>'),
    field('headers', 'headers', false, 'X-Name: value / {X-Name: value}'), field('force', 'boolean'), field('timeout', 'number'), ...attrs,
  ] },
  { type: 'git', name: 'Git', icon: '⑂', category: 'deploy', description: 'Clone or update a repository on the managed host.', args: [
    field('repo', 'text', true), field('dest', 'text', true), field('version'), field('force', 'boolean'),
  ] },
  { type: 'docker', name: 'Docker', icon: '▦', category: 'deploy', description: 'Manage a Docker container.', args: container },
  { type: 'podman', name: 'Podman', icon: '▦', category: 'deploy', description: 'Manage a Podman container.', args: container },
  { type: 'include_tasks', name: 'Include Tasks', icon: '↪', category: 'command', description: 'Load a YAML task list relative to the source directory.', args: [field('file', 'text', true)], special: true },
  { type: 'include_vars', name: 'Include Vars', icon: '↪', category: 'command', description: 'Load a YAML variable mapping relative to the source directory.', args: [field('file', 'text', true)], special: true },
  { type: 'include_role', name: 'Include Role', icon: '↪', category: 'command', description: 'Dynamically load and execute a role.', args: [
    field('name', 'text', true),
    field('tasks_from', 'text', false, 'main.yml'),
    field('vars_from', 'text', false, 'main.yml'),
    field('handlers_from', 'text', false, 'main.yml'),
  ], special: true },
];

interface SchemaField {
  type?: string | string[];
  title?: string;
  description?: string;
  default?: unknown;
  examples?: unknown[];
  items?: SchemaField | boolean | (SchemaField | boolean)[];
  properties?: Record<string, SchemaField | boolean>;
  required?: string[];
  maxItems?: number;
  enum?: unknown[];
  'x-ui'?: { widget?: string };
  'x-sensitive'?: boolean;
  [key: string]: unknown;
}

export interface PluginExample {
  name: string;
  args: Record<string, unknown>;
}

export interface ExternalPluginInfo {
  name: string;
  version?: string;
  sha256?: string;
  publisher?: string;
  description: string;
  manifest: {
    title: string;
    argsSchema: SchemaField;
    examples?: PluginExample[];
  };
}

export interface ProjectPluginCatalogue {
  plugins: ExternalPluginInfo[];
  missing: string[];
  available?: ExternalPluginInfo[];
}

const compoundSchema = ['$ref', 'allOf', 'oneOf', 'anyOf', 'not', 'if', 'then', 'else', 'dependencies', 'patternProperties', 'contains', 'additionalItems', 'propertyNames'];
const knownTypes = ['string', 'integer', 'number', 'boolean', 'object', 'array'];
function isFormField(field: SchemaField | boolean): field is SchemaField {
  return typeof field !== 'boolean' && !compoundSchema.some(key => key in field) &&
    typeof field.type === 'string' && knownTypes.includes(field.type) &&
    (!field.enum || (field.type === 'string' && field.enum.every(value => typeof value === 'string')));
}

function displayValue(value: unknown): string | undefined {
  return typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean' ? String(value) : undefined;
}

function manifestField(key: string, field: SchemaField, required: boolean): PluginArg {
  const widget = field['x-ui']?.widget;
  const sensitive = field['x-sensitive'] === true || widget === 'password';
  let type: PluginArgType = 'text';
  if (sensitive && field.type === 'string') type = 'password';
  else if (field.enum?.length && field.type === 'string') type = 'select';
  else if (field.type === 'boolean') type = 'boolean';
  else if (field.type === 'integer' || field.type === 'number') type = 'number';
  else if (field.type === 'object') type = 'mapping';
  else if (field.type === 'array') type = 'list';
  else if (widget === 'textarea') type = 'textarea';
  return {
    key, label: field.title || key, type, sensitive, description: field.description, required,
    options: type === 'select' ? field.enum as string[] : undefined,
    decimal: field.type === 'number',
    placeholder: sensitive ? undefined : displayValue(field.examples?.[0]) ?? displayValue(field.default),
    defaultLabel: sensitive ? undefined : displayValue(field.default),
  };
}

export function pluginFromManifest(info: ExternalPluginInfo): PluginDefinition {
  const schema = info.manifest.argsSchema;
  const properties = Object.entries(schema.properties || {});
  const yamlOnly = compoundSchema.some(key => key in schema) || properties.some(([, field]) =>
    !isFormField(field) || ((field['x-sensitive'] || field['x-ui']?.widget === 'password') && field.type !== 'string'));
  const args = properties.flatMap(([key, field]): PluginArg[] => {
    if (typeof field === 'boolean') return [];
    const control = manifestField(key, field, schema.required?.includes(key) ?? false);
    const items = field.items;
    if (control.type === 'list' && items && typeof items === 'object' && !Array.isArray(items) && items.type === 'object' && isFormField(items)) {
      const itemProperties = Object.entries(items.properties ?? {});
      if (itemProperties.length && itemProperties.every(([, item]) =>
        isFormField(item) && (!(item['x-sensitive'] || item['x-ui']?.widget === 'password') || item.type === 'string') && item.type !== 'array' && item.type !== 'object')) {
        control.itemFields = itemProperties.flatMap(([name, item]) => typeof item === 'boolean' ? [] :
          [manifestField(name, item, items.required?.includes(name) ?? false)]);
        control.maxItems = field.maxItems;
      }
    }
    return [control];
  });
  return { type: info.name, name: info.manifest.title, description: info.description,
    external: true, schema, yamlOnly, version: info.version, sha256: info.sha256, examples: info.manifest.examples, args, icon: '◇', category: 'deploy' };
}

export function getPluginByType(type: string): PluginDefinition | undefined {
  return PLUGIN_DEFINITIONS.find((plugin) => plugin.type === type);
}

export function selectedVersion(versions: PluginDefinition[], digest?: string) {
  return digest ? versions.find(entry => entry.sha256 === digest) : versions[0];
}

const sensitiveKey = /pass(word|phrase)?|secret|token|credential|api[_-]?key|private[_-]?key|authorization|cookie|responses|expect_pairs|headers|^env$/i;

function previewValue(key: string, value: unknown, schema?: SchemaField | boolean): unknown {
  if (sensitiveKey.test(key)) return '••••';
  if (schema && typeof schema === 'object') {
    if (schema['x-sensitive'] || schema['x-ui']?.widget === 'password' || compoundSchema.some(k => k in schema)) return '••••';
  }
  const node = typeof schema === 'object' ? schema : undefined;
  if (Array.isArray(value)) {
    const items = node?.items;
    return value.map((item, i) => previewValue('', item, Array.isArray(items) ? items[i] : items));
  }
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([k, v]) =>
      [k, previewValue(k, v, node?.properties?.[k] ?? node?.additionalProperties as SchemaField | undefined)]));
  }
  return value;
}

export function previewTaskArguments(task: TaskItem, definition?: PluginDefinition): string {
  const schema = definition?.schema;
  const hide = task.rawTask?.no_log === true || (task.type?.includes('/') && !schema) ||
    schema?.['x-sensitive'] || schema?.['x-ui']?.widget === 'password' || (schema && compoundSchema.some(k => k in schema));
  return Object.entries(task.action_args).map(([key, value]) => {
    const masked = hide || definition?.args.some(field => field.key === key && field.sensitive)
      ? '••••' : previewValue(key, value, schema?.properties?.[key] ?? schema?.additionalProperties as SchemaField | undefined);
    const text = typeof masked === 'object' ? JSON.stringify(masked) : String(masked);
    return key + ': ' + text.replace(/\s+/g, ' ');
  }).join(' · ');
}

export function taskControlLabels(task: TaskItem): string[] {
  const raw = task.rawTask ?? {};
  const labels = ['become', 'run_once', 'ignore_errors'].filter(key => raw[key] === false).map(key => key + '=false');
  for (const key of ['connection', 'async', 'poll', 'retries', 'delay', 'timeout', 'no_log', 'diff']) {
    if (raw[key] !== undefined) labels.push(key + '=' + String(raw[key]));
  }
  if (raw.until !== undefined) labels.push(typeof raw.until === 'boolean' ? 'until=' + raw.until : 'until');
  if (raw.loop_control !== undefined) labels.push('loop_control');
  return labels;
}
