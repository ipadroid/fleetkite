import { useEffect, useId, useState } from 'react';
import * as yaml from 'js-yaml';
import { useI18n } from '../../i18n';
import { api } from '../../services/api';
import { PluginListField } from './PluginListField';
import type { PluginExample } from './pluginSchema';
import { PLUGIN_DEFINITIONS, PluginDefinition, TaskItem } from './pluginSchema';
import { blockSections, dumpTaskYaml, isMapping, normalizeTask, parseTaskArguments, readBlockTasks, taskObject, writeBlockTask } from './playbookParser';
import type { BlockSection, BlockTasks } from './playbookParser';
import { reorderTasks, TaskRowActions } from './TaskRowControls';
import './TaskDrawer.css';

interface TaskDrawerProps {
  isOpen: boolean;
  task: TaskItem | null;
  externalPlugins?: PluginDefinition[];
  pluginVersions?: Record<string, PluginDefinition[]>;
  initialPins?: Record<string, string>;
  onClose: () => void;
  onSave: (task: TaskItem, pins: Record<string, string>) => void | Promise<void>;
}

const argumentText = (value: unknown): string =>
  value === undefined || value === null ? '' : typeof value === 'object' ? yaml.dump(value).trimEnd() : String(value);

export function TaskDrawer({ isOpen, task, externalPlugins = [], pluginVersions = {}, initialPins, onClose, onSave }: TaskDrawerProps) {
  const { language, t } = useI18n();
  const zh = language === 'zh';
  const headingId = useId();
  const [mode, setMode] = useState<'form' | 'block' | 'yaml'>('form');
  const [name, setName] = useState('');
  const [selectedType, setSelectedType] = useState('shell');
  const [draftArgs, setDraftArgs] = useState<Record<string, string>>({});
  const [register, setRegister] = useState('');
  const [taskTimeout, setTaskTimeout] = useState('');
  const [runOnce, setRunOnce] = useState(false);
  const [connection, setConnection] = useState<TaskItem['connection']>();
  const [yamlDraft, setYamlDraft] = useState('');
  const [pins, setPins] = useState<Record<string, string>>({});
  const [search, setSearch] = useState('');
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [blockTasks, setBlockTasks] = useState<BlockTasks>({});
  const [nestedEditor, setNestedEditor] = useState<{ section: BlockSection; index?: number } | null>(null);

  function resetForm(current: TaskItem | null) {
    setName(current?.name || '');
    setSelectedType(current?.type || 'shell');
    setDraftArgs({});
    setRegister(current?.register || '');
    setTaskTimeout(current?.timeout === undefined ? '' : String(current.timeout));
    setRunOnce(current?.run_once === true);
    setConnection(current?.connection);
  }

  useEffect(() => {
    if (!isOpen) return;
    resetForm(task);
    setYamlDraft(task ? dumpTaskYaml(task) : '');
    setBlockTasks({});
    setNestedEditor(null);
    setPins(initialPins ?? {});
    setSearch('');
    setError('');
    if (task?.rawTask?.block !== undefined) {
      try {
        setBlockTasks(readBlockTasks(task));
        setMode('block');
      } catch (error) {
        setMode('yaml');
        setError(String(error));
      }
    } else {
      const entry = definitions.find(plugin => plugin.type === task?.type);
      setMode(task && (!entry || entry.yamlOnly) ? 'yaml' : 'form');
    }
  }, [isOpen, task]);

  const definitions = [...PLUGIN_DEFINITIONS, ...externalPlugins, ...Object.values(pluginVersions).flatMap(versions => {
    const chosen = versions.find(entry => entry.sha256 === pins[entry.type]) ?? versions[0];
    return chosen ? [chosen] : [];
  })];
  const plugin = definitions.find(definition => definition.type === selectedType);
  const originalArgs = selectedType === task?.type ? task.action_args : {};
  const matches = definitions.filter((entry) =>
    entry.type === selectedType || (entry.type + ' ' + entry.name + ' ' + entry.category).toLowerCase().includes(search.trim().toLowerCase()));
  const baseTask: TaskItem = task || {
    id: 'task_' + Math.random().toString(36).slice(2),
    name: '', type: 'shell', action_args: {},
  };

  function fromBlock(validate: boolean): TaskItem {
    if (validate && !blockTasks.block?.length) throw new Error(t('taskDrawer.blockRequired'));
    return writeBlockTask({ ...baseTask, connection }, name.trim(), blockTasks);
  }

  function updateBlock(section: BlockSection, update: (tasks: TaskItem[]) => TaskItem[]) {
    setBlockTasks(previous => ({ ...previous, [section]: update(previous[section] || []) }));
  }

  function fromForm(validate: boolean): TaskItem {
    if (!plugin) throw new Error(zh ? '请通过任务 YAML 编辑此任务' : 'Edit this task as YAML.');
    const args = parseTaskArguments(plugin, originalArgs, draftArgs, validate);
    if (validate && !name.trim()) throw new Error(t('taskDrawer.taskNameRequired'));
    const duration = taskTimeout.trim();
    let timeout: TaskItem['timeout'] = duration || undefined;
    if (duration === String(baseTask.timeout)) timeout = baseTask.timeout;
    else if (/^\d+$/.test(duration) && Number.isSafeInteger(Number(duration))) timeout = Number(duration);
    return {
      ...baseTask, type: selectedType, name: name.trim(), connection, register: register.trim() || undefined,
      timeout, run_once: runOnce || (baseTask.run_once === false ? false : undefined), action_args: args,
    };
  }

  function fromYaml(): TaskItem {
    const raw = yaml.load(yamlDraft);
    function validate(value: unknown) {
      if (!isMapping(value) || (typeof value.type !== 'string' && (!Array.isArray(value.block) || !value.block.length))) {
        throw new Error(zh ? '任务需要 type 或非空 block' : 'A task needs a type or a nonempty block.');
      }
      if (value.args !== undefined && !isMapping(value.args)) {
        throw new Error(zh ? 'args 必须是 YAML 映射' : 'args must be a YAML mapping.');
      }
      for (const group of blockSections) {
        const tasks = value[group];
        if (tasks === undefined) continue;
        if (!Array.isArray(tasks)) throw new Error(group + ' must be a task list');
        tasks.forEach(validate);
      }
    }
    validate(raw);
    return { ...normalizeTask(raw), id: baseTask.id };
  }

  function openYaml() {
    if (mode === 'yaml') return;
    try {
      setYamlDraft(dumpTaskYaml(mode === 'block' ? fromBlock(false) : fromForm(false)));
      setMode('yaml');
      setError('');
    } catch (err) {
      setError(String(err));
    }
  }

  // Close only after the parent accepts the edit. Draft state stays intact on failure.
  async function save() {
    setError('');
    try {
      const next = mode === 'block' ? fromBlock(true) : mode === 'form' ? fromForm(true) : fromYaml();
      setSaving(true);
      const used: Record<string, string> = {};
      const validations: Promise<void>[] = [];
      function collect(raw: Record<string, unknown>) {
        if (typeof raw.type === 'string') {
          const selected = definitions.find(entry => entry.type === raw.type);
          if (selected?.sha256) {
            used[selected.type] = selected.sha256;
            const args = isMapping(raw.args) ? raw.args : {};
            const taskName = typeof raw.name === 'string' && raw.name ? raw.name : selected.name;
            validations.push(api.plugins.validateTask(selected.type, selected.sha256, args).then(issues => {
              if (issues.length) throw new Error(taskName + '\n' + issues.map(({ path, message }) =>
                (path ? path + ' · ' : '') + message.replace(/^expected (\w+), but got (\w+)$/, (original, expected, received) =>
                  zh ? `需要 ${expected} 类型，当前为 ${received}。` : original)).join('\n'));
            }));
          }
        }
        for (const section of [...blockSections, 'compensate']) {
          const children = raw[section];
          if (Array.isArray(children)) for (const child of children) {
            if (isMapping(child)) collect(child);
          }
        }
      }
      collect(taskObject(next));
      await Promise.all(validations);
      await onSave(next, used);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  function fillExample(example: PluginExample) {
    setError('');
    try {
      if (mode === 'yaml') {
        const current = fromYaml();
        if (current.type !== plugin?.type) throw new Error(zh ? '示例需对应当前 YAML 中的插件。' : 'The example must match the plugin in the YAML.');
        if (Object.keys(current.action_args).length && !window.confirm(zh
          ? '用示例参数覆盖同名字段？' : 'Replace matching fields with example values?')) return;
        setYamlDraft(dumpTaskYaml({ ...current, name: current.name || example.name,
          action_args: { ...current.action_args, ...example.args } }));
      } else {
        if ((Object.keys(originalArgs).length || Object.keys(draftArgs).length) && !window.confirm(zh
          ? '用示例参数覆盖同名字段？' : 'Replace matching fields with example values?')) return;
        setDraftArgs(previous => ({ ...previous, ...Object.fromEntries(
          Object.entries(example.args).map(([key, value]) => [key, argumentText(value)]),
        ) }));
        if (!name.trim()) setName(example.name);
      }
    } catch (err) {
      setError(String(err));
    }
  }

  function renderExamples() {
    if (!plugin?.examples?.length) return null;
    return <details className="task-plugin-examples">
      <summary>{zh ? '查看用法示例' : 'Usage examples'}</summary>
      {plugin.examples.map((example, index) => <div className="task-plugin-example" key={index}>
        <strong>{example.name}</strong>
        <pre>{yaml.dump(example.args).trimEnd()}</pre>
        <button type="button" className="btn btn-secondary btn-sm" disabled={saving}
          onClick={() => fillExample(example)}>{zh ? '填入示例参数' : 'Fill example arguments'}</button>
      </div>)}
    </details>;
  }

  function renderVersion() {
    if (!plugin?.version) return null;
    const options = pluginVersions[plugin.type] ?? [];
    if (initialPins?.[plugin.type] || options.length < 2) return <small>{options.length
      ? (zh ? '保存时锁定版本 ' : 'Version pinned on save: ') + plugin.version
      : (zh ? '项目已锁定版本 ' : 'Project version: ') + plugin.version}</small>;
    return <label>{zh ? '首次使用版本' : 'Version for this project'}
      <select className="form-input" value={plugin.sha256} disabled={saving} onChange={event => {
        const digest = event.target.value;
        setPins(previous => ({ ...previous, [plugin.type]: digest }));
        setError('');
      }}>
        {options.map((entry, index) => <option key={entry.sha256} value={entry.sha256}>
          {entry.version} · {entry.sha256?.slice(0, 8)}{index === 0 ? (zh ? '（推荐）' : ' (recommended)') : ''}
        </option>)}
      </select>
    </label>;
  }

  function renderConnection() {
    return <label>{zh ? '执行位置' : 'Execution location'}
      <select className="form-input" value={connection || ''} disabled={saving}
        onChange={event => setConnection((event.target.value || undefined) as TaskItem['connection'])}>
        <option value="">{zh ? '继承上层设置' : 'Inherit connection'}</option>
        <option value="ssh">{zh ? '目标主机 · SSH' : 'Target host · SSH'}</option>
        <option value="local">{zh ? '本机控制端' : 'Local controller'}</option>
      </select>
    </label>;
  }

  if (!isOpen) return null;
  return <>
    <div className="task-drawer-overlay" style={{ display: nestedEditor ? 'none' : undefined }}>
      <section className="task-drawer" role="dialog" aria-modal="true" aria-labelledby={headingId}
        onKeyDown={(event) => { if (event.key === 'Escape' && !saving) onClose(); }}>
        <header>
          <div>
            <h2 id={headingId}>{task ? t('taskDrawer.titleEdit') : t('taskDrawer.titleAdd')}</h2>
            <span>{mode === 'block' ? t('taskDrawer.blockTitle') : selectedType || (zh ? '任务 YAML' : 'Task YAML')}</span>
          </div>
          <button type="button" className="btn btn-secondary btn-sm" disabled={saving} onClick={onClose}>{zh ? '关闭' : 'Close'}</button>
        </header>
        <div className="task-drawer-body">
          {mode === 'yaml' && plugin?.external && <>{renderVersion()}{renderExamples()}</>}

          {mode === 'block' ? <>
            <label>{t('taskDrawer.taskName')}
              <input autoFocus className="form-input" value={name} onChange={event => setName(event.target.value)} />
            </label>
            {renderConnection()}
            {blockSections.map(section => {
              const children = blockTasks[section] || [];
              return <fieldset key={section} className="task-block-section">
                <legend>{t('taskDrawer.section.' + section)}</legend>
                <ul>
                  {children.map((child, index) => <li key={child.id}>
                    <button type="button" className="btn btn-secondary btn-sm task-block-open"
                      onClick={() => setNestedEditor({ section, index })}>{child.name || child.type || t('taskDrawer.nestedTask')}</button>
                    <TaskRowActions index={index} count={children.length} disabled={saving}
                      onMove={(from, to) => updateBlock(section, tasks => reorderTasks(tasks, from, to))}
                      onDelete={() => updateBlock(section, tasks => tasks.filter((_, i) => i !== index))} />
                  </li>)}
                </ul>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => setNestedEditor({ section })}>{t('taskDrawer.addChild')}</button>
              </fieldset>;
            })}
          </> : mode === 'form' && plugin ? (
            <>
              <label>{zh ? '查找插件' : 'Find plugin'}
                <input autoFocus className="form-input" type="search" value={search} onChange={(event) => setSearch(event.target.value)}
                  placeholder="shell, stat, podman…" />
              </label>
              <label>{zh ? '插件' : 'Plugin'}
                <select className="form-input" value={selectedType} onChange={(event) => {
                  setSelectedType(event.target.value);
                  setDraftArgs({});
                  setError('');
                  const next = definitions.find(entry => entry.type === event.target.value);
                  if (next?.yamlOnly) {
                    setYamlDraft(dumpTaskYaml({ ...baseTask, name, type: next.type, action_args: {} }));
                    setMode('yaml');
                  }
                }}>
                  {matches.map((entry) => <option key={entry.type} value={entry.type}>{entry.name} ({entry.type})</option>)}
                </select>
              </label>
              {!matches.some((entry) => entry.type !== selectedType) && search &&
                <small>{zh ? '没有其他匹配的插件' : 'No other matching plugins.'}</small>}
              {renderVersion()}
              <small>{plugin.description}</small>
              {renderExamples()}
              <label>{t('taskDrawer.taskName')}
                <input className="form-input" value={name} onChange={(event) => setName(event.target.value)} />
              </label>
              {renderConnection()}
              {plugin.mappingArgs ? (
                <label>{zh ? '变量映射 (args)' : 'Variables (args)'}
                  <textarea className="form-input task-yaml-input" rows={5} placeholder={'app_version: "2.0"\nreplicas: 2'}
                    value={draftArgs.args ?? (Object.keys(originalArgs).length ? argumentText(originalArgs) : '')}
                    onChange={(event) => setDraftArgs({ args: event.target.value })} />
                </label>
              ) : plugin.args.map((arg) => {
                const value = draftArgs[arg.key] ?? argumentText(originalArgs[arg.key]);
                const update = (next: string) => setDraftArgs((prev) => ({ ...prev, [arg.key]: next }));
                if (arg.itemFields) return <PluginListField key={arg.key} field={arg} value={value} zh={zh} disabled={saving}
                  typed={draftArgs[arg.key] !== undefined || originalArgs[arg.key] === undefined || Array.isArray(originalArgs[arg.key])}
                  onChange={update} />;
                const multiline = ['textarea', 'mapping', 'list', 'expression'].includes(arg.type);
                const options = arg.type === 'boolean' ? ['true', 'false'] : arg.options;
                const required = arg.required && (!arg.requiredUnless || (draftArgs.state ?? originalArgs.state) !== arg.requiredUnless);
                return <label key={arg.key}>
                  <span>{arg.label}{required ? ' *' : ''}{arg.type === 'mapping' || arg.type === 'list' ? ' (YAML)' : ''}</span>
                  {options ? (
                    <select className="form-input" value={value} onChange={(event) => update(event.target.value)}>
                      <option value="">{arg.defaultLabel ? (zh ? '默认 ' : 'Default: ') + arg.defaultLabel :
                        plugin.external ? (zh ? '不填写' : 'Omit') : (zh ? '使用默认值' : 'Use default')}</option>
                      {value && !options.includes(value) && <option value={value}>{value}</option>}
                      {options.map((option) => <option key={option}>{option}</option>)}
                    </select>
                  ) : multiline ? (
                    <textarea className="form-input task-yaml-input" rows={3} value={value} placeholder={arg.placeholder}
                      onChange={(event) => update(event.target.value)} />
                  ) : (
                    <input className="form-input" type={arg.type === 'password' ? 'password' : 'text'}
                      inputMode={arg.type === 'number' ? 'numeric' : undefined} value={value} placeholder={arg.placeholder}
                      onChange={(event) => update(event.target.value)} />
                  )}
                  {arg.description && <small>{arg.description}</small>}
                </label>;
              })}
              <label>{zh ? '注册结果 (register)' : 'Register result'}
                <input className="form-input" value={register} onChange={(event) => setRegister(event.target.value)} />
              </label>
              <label>{t('taskDrawer.timeout')}
                <input className="form-input" value={taskTimeout} placeholder="30s" onChange={(event) => setTaskTimeout(event.target.value)} />
                <small>{t('taskDrawer.timeoutHint')}</small>
              </label>
              <label>
                <span><input type="checkbox" checked={runOnce} onChange={(event) => setRunOnce(event.target.checked)} /> {t('projects.flagRunOnce')}</span>
                <small>{t('taskDrawer.runOnceHint')}</small>
              </label>
            </>
          ) : (
            <label>{zh ? '任务 YAML' : 'Task YAML'}
              <small>{zh ? '在此编辑 when、loop、until、no_log、become 或 block 等任务字段。' : 'Edit fields such as when, loop, until, no_log, become, or block here.'}</small>
              <textarea autoFocus className="form-input task-yaml-input" rows={18} value={yamlDraft} onChange={(event) => setYamlDraft(event.target.value)} />
            </label>
          )}
        </div>
        {error && <p className="task-drawer-error" role="alert">{error}</p>}
        <footer>
          {!task && mode === 'form' && <button type="button" className="btn btn-secondary" onClick={() => setMode('block')}>{t('taskDrawer.blockTitle')}</button>}
          {!task && mode === 'block' && <button type="button" className="btn btn-secondary" onClick={() => setMode('form')}>{t('taskDrawer.pluginMode')}</button>}
          {mode !== 'yaml' && <button type="button" className="btn btn-secondary" disabled={saving} onClick={openYaml}>
            {zh ? '高级设置 · 任务 YAML' : 'Advanced · Task YAML'}
          </button>}
          <button type="button" className="btn btn-primary" disabled={saving} onClick={save}>
            {saving ? (zh ? '保存中…' : 'Saving…') : (zh ? '保存任务' : 'Save task')}
          </button>
        </footer>
      </section>
    </div>
    {nestedEditor && <TaskDrawer isOpen externalPlugins={externalPlugins} pluginVersions={pluginVersions} initialPins={pins} task={nestedEditor.index === undefined ? null : blockTasks[nestedEditor.section]![nestedEditor.index]}
      onClose={() => setNestedEditor(null)} onSave={(child, childPins) => {
        const { section, index } = nestedEditor;
        updateBlock(section, tasks => index === undefined ? [...tasks, child] : tasks.map((item, i) => i === index ? child : item));
        setPins(previous => ({ ...previous, ...childPins }));
        setNestedEditor(null);
      }} />}
  </>;
}
