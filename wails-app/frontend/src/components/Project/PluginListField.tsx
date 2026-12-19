import * as yaml from 'js-yaml';
import { isMapping, loadEditableYaml } from './playbookParser';
import type { PluginArg } from './pluginSchema';

export function PluginListField({ field, value, typed, zh, disabled, onChange }: {
  field: PluginArg;
  value: string;
  typed: boolean;
  zh: boolean;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  let parsed: unknown = [];
  try {
    if (value.trim()) parsed = loadEditableYaml(value);
  } catch {
    parsed = undefined;
  }
  const label = field.label + (field.required ? ' *' : '');
  if (!typed || !Array.isArray(parsed) || !parsed.every(row => isMapping(row) &&
    field.itemFields?.every(arg => row[arg.key] === undefined ||
      typeof row[arg.key] === (arg.type === 'number' || arg.type === 'boolean' ? arg.type : 'string')))) {
    return <fieldset className="task-plugin-list">
      <legend>{label}</legend>
      {field.description && <small>{field.description}</small>}
      <label>{zh ? '当前值（YAML）' : 'Current value (YAML)'}
        <textarea className="form-input task-yaml-input" rows={3} value={value} disabled={disabled}
          onChange={event => onChange(event.target.value)} />
      </label>
      <small>{zh ? '结构化清单的每一项都需要有自己的字段。也可以在任务 YAML 中使用变量表达式。'
        : 'Each row needs its own fields. Task YAML also supports variable expressions.'}</small>
      <button type="button" className="btn btn-secondary btn-sm" disabled={disabled}
        onClick={() => onChange('[]')}>{zh ? '清空并用表单填写' : 'Clear and use form'}</button>
    </fieldset>;
  }

  const rows = parsed as Record<string, unknown>[];
  const write = (next: Record<string, unknown>[]) => onChange(yaml.dump(next).trimEnd());
  function update(index: number, arg: PluginArg, raw: string, number: number) {
    const next = { ...rows[index] };
    if (raw === '') delete next[arg.key];
    else if (arg.type === 'boolean') next[arg.key] = raw === 'true';
    else if (arg.type === 'number') next[arg.key] = (arg.decimal ? Number.isFinite(number) : Number.isSafeInteger(number)) ? number : raw;
    else next[arg.key] = raw;
    write(rows.map((row, i) => i === index ? next : row));
  }
  return <fieldset className="task-plugin-list">
    <legend>{label}</legend>
    {field.description && <small>{field.description}</small>}
    {rows.map((row, index) => <fieldset className="task-plugin-list-row" key={index}>
      <legend>{zh ? `第 ${index + 1} 项` : `Item ${index + 1}`}</legend>
      {field.itemFields?.map(arg => {
        const text = row[arg.key] === undefined || row[arg.key] === null ? '' : typeof row[arg.key] === 'object'
          ? yaml.dump(row[arg.key]).trimEnd() : String(row[arg.key]);
        const options = arg.type === 'boolean' ? ['true', 'false'] : arg.options;
        return <label key={arg.key}>
          <span>{arg.label}{arg.required ? ' *' : ''}</span>
          {options ? <select className="form-input" value={text} disabled={disabled}
            onChange={event => update(index, arg, event.target.value, NaN)}>
            <option value="">{arg.defaultLabel ? (zh ? '默认 ' : 'Default: ') + arg.defaultLabel : (zh ? '请选择' : 'Select')}</option>
            {text && !options.includes(text) && <option value={text}>{text}</option>}
            {options.map(option => <option key={option}>{option}</option>)}
          </select> : arg.type === 'textarea' ? <textarea className="form-input" value={text} disabled={disabled}
            placeholder={arg.placeholder} onChange={event => update(index, arg, event.target.value, NaN)} />
            : <input className="form-input" type={arg.type === 'password' ? 'password' : arg.type === 'number' ? 'number' : 'text'}
              step={arg.type === 'number' ? (arg.decimal ? 'any' : 1) : undefined}
              value={text} placeholder={arg.placeholder} disabled={disabled}
              onChange={event => update(index, arg, event.target.value, event.target.valueAsNumber)} />}
          {arg.description && <small>{arg.description}</small>}
        </label>;
      })}
      <button type="button" className="btn btn-secondary btn-sm" disabled={disabled}
        onClick={() => write(rows.filter((_, i) => i !== index))}
        aria-label={zh ? `移除第 ${index + 1} 项` : `Remove item ${index + 1}`}>{zh ? '移除此项' : 'Remove item'}</button>
    </fieldset>)}
    <button type="button" className="btn btn-secondary btn-sm"
      disabled={disabled || (field.maxItems !== undefined && rows.length >= field.maxItems)}
      onClick={() => write([...rows, {}])}>{zh ? '添加一项' : 'Add item'}</button>
  </fieldset>;
}
