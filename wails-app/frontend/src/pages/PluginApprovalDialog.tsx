import { useEffect, useId, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { api } from '../services/api';
import type { ManagedPlugin, PluginApprovalScopes, PluginHTTPEndpoint } from '../services/api';
import { useI18n } from '../i18n';
import { PluginAssetScopePicker } from './PluginAssetScopePicker';
import { pluginTextRoots } from './pluginApprovalScopes';
import type { PluginScope } from './pluginApprovalScopes';

interface ScopeRow extends PluginScope {
  key: number;
}

const emptyScope = (key: number): ScopeRow => ({ key, address: '', port: '22', user: '', alias: 'test', path: '' });
type EndpointRow = Omit<PluginHTTPEndpoint, 'queryKeys'> & { key: number; alias: string; url: string; query: string };
type ResourceField = 'serviceUnits' | 'probeEndpoints' | 'packages' | 'artifactSources' | 'firewallPorts';

const resourceFields = [
  { name: 'serviceUnits', permissions: ['service.ensure'], example: '{"nginx.service":["reload"]}' },
  { name: 'probeEndpoints', permissions: ['net.probe'], example: '{"tls":{"host":"app.example.org","port":443,"location":"target","tls":true}}' },
  { name: 'packages', permissions: ['pkg.query', 'pkg.ensure'], example: '["nginx"]' },
  { name: 'firewallPorts', permissions: ['cmd.change'], example: '[{"port":8443,"protocol":"tcp"}]' },
  { name: 'artifactSources', permissions: ['artifact.fetch'], example: '{"release":{"url":"https://downloads.example.org/release.tar.gz","sha256":"<SHA-256>","format":"tar.gz"}}' },
] as const;

export function PluginApprovalDialog({ plugin, scopes, onClose, onSaved }: {
  plugin: ManagedPlugin;
  scopes: PluginApprovalScopes;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const { language } = useI18n();
  const label = (zh: string, en: string) => language === 'zh' ? zh : en;
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useId();
  const nextKey = useRef(0);
  const nextEndpoint = useRef(0);
  const permissions = plugin.info.manifest.permissions;
  const needsRoots = permissions.some(permission => ['text.ensure', 'fs.read', 'fs.manage', 'archive.extract'].includes(permission));
  const needsElevation = permissions.includes('text.ensure.become') || permissions.includes('fs.become');
  const needsHTTP = permissions.includes('http.request');
  const profiles = [
    { permission: 'cmd.query', id: 'disk-usage', title: label('读取磁盘用量（df -Pk）', 'Read disk usage (df -Pk)') },
    { permission: 'cmd.query', id: 'ufw-status', title: 'ufw status' },
    { permission: 'cmd.query', id: 'firewalld-state', title: 'firewall-cmd --state' },
    { permission: 'cmd.change', id: 'ufw-allow-port', title: label('允许指定端口（UFW）', 'Allow approved port (UFW)') },
    { permission: 'cmd.change', id: 'firewalld-add-runtime-port', title: label('允许指定运行时端口（firewalld）', 'Allow approved runtime port (firewalld)') },
    { permission: 'cmd.validate' , id: 'nginx-site', title: label('校验受限 Nginx 站点配置', 'Validate restricted Nginx site configuration') },
    { permission: 'cmd.change', id: 'systemd-daemon-reload', title: label('重新加载 systemd unit 定义（daemon-reload）', 'Reload systemd unit definitions (daemon-reload)') },
  ].filter(profile => permissions.includes(profile.permission));
  const roots = scopes.textRoots ?? [];
  const [rows, setRows] = useState<ScopeRow[]>(() => {
    const values = roots.flatMap(({ target, become, roots: directories }) => Object.entries(directories).map(([alias, path]) =>
      ({ ...target, port: String(target.port), alias, path, become })));
    return values.map((row, key) => ({ ...row, key }));
  });
  const [endpoints, setEndpoints] = useState<EndpointRow[]>(() => Object.entries(scopes.httpEndpoints ?? {})
    .map(([alias, endpoint], key) => ({ ...endpoint, key, alias, url: endpoint.url ?? '', query: endpoint.queryKeys?.join(', ') ?? '' })));
  const [selectedProfiles, setSelectedProfiles] = useState(scopes.commandProfiles ?? []);
  const fields = resourceFields.filter(field => field.name === 'firewallPorts'
    ? selectedProfiles.some(profile => profile === 'ufw-allow-port' || profile === 'firewalld-add-runtime-port')
    : field.permissions.some(permission => permissions.includes(permission)));
  const [resourceValues, setResourceValues] = useState<Partial<Record<ResourceField, string>>>(() =>
    Object.fromEntries(fields.map(field => [field.name, scopes[field.name] ? JSON.stringify(scopes[field.name], null, 2) : ''])));
  useEffect(() => {
    nextKey.current = rows.length;
    nextEndpoint.current = endpoints.length;
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function approve(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setBusy(true);
    try {
      const targets = needsRoots ? pluginTextRoots(rows) : [];
      if (new Set(endpoints.map(row => row.alias.trim())).size !== endpoints.length) throw new Error('duplicate-endpoint');
      const resources = Object.fromEntries(fields.map(field => [field.name, JSON.parse(resourceValues[field.name] || 'null')]));
      await api.plugins.approve(plugin.info.name, plugin.info.sha256, {
        ...resources,
        textRoots: targets,
        httpEndpoints: Object.fromEntries(endpoints.map(row => [row.alias.trim(), {
          url: row.url.trim(), method: row.method, location: row.location || 'control',
          allowAuthorization: row.allowAuthorization, appendPathSegment: row.appendPathSegment,
          queryKeys: row.query.split(',').map(key => key.trim()).filter(Boolean),
        }])),
        commandProfiles: selectedProfiles,
      });
      await onSaved();
    } catch (err) {
      if (err instanceof Error && err.message === 'invalid-scope') {
        setError(label('请填写主机、有效端口、SSH 用户、目录别名和绝对远端路径。',
          'Enter a host, valid port, SSH user, alias, and absolute remote path.'));
      } else if (err instanceof Error && err.message === 'duplicate-alias') {
        setError(label('同一个执行身份下的目录别名必须唯一。', 'Aliases must be unique for each execution identity.'));
      } else if (err instanceof Error && err.message === 'invalid-become') {
        setError(label('提权目标用户必须填写，且要与 SSH 登录用户不同。', 'Choose an effective user distinct from the SSH login user.'));
      } else if (err instanceof Error && err.message === 'duplicate-endpoint') {
        setError(label('HTTP 别名必须唯一。', 'HTTP aliases must be unique.'));
      } else setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  function field(row: ScopeRow, name: Exclude<keyof PluginScope, 'become'>, title: string, placeholder?: string) {
    return <label className={'plugin-scope-' + name}>{title}
      <input className="form-input" required disabled={busy} value={row[name]} placeholder={placeholder}
        type={name === 'port' ? 'number' : 'text'} min={name === 'port' ? 1 : undefined} max={name === 'port' ? 65535 : undefined}
        onChange={event => {
          const value = event.target.value;
          setRows(previous => previous.map(entry => entry.key === row.key ? { ...entry, [name]: value } : entry));
        }} />
    </label>;
  }
  function editEndpoint(key: number, patch: Partial<EndpointRow>) {
    setEndpoints(previous => previous.map(entry => entry.key === key ? { ...entry, ...patch } : entry));
  }
  return <dialog className="modal inventory-dialog plugin-approval-dialog" ref={dialog} aria-labelledby={heading}
    onClose={onClose} onCancel={event => { if (busy) event.preventDefault(); }}>
    <form onSubmit={approve}>
      <header className="modal-header">
        <h2 id={heading}>{label('审批插件权限', 'Approve plugin permissions')}</h2>
      </header>
      <div className="plugin-approval-body">
        <strong>{plugin.info.name} · {plugin.info.version}</strong>
        <code className="plugin-approval-digest">{plugin.info.sha256}</code>
        <p>{permissions.length ? label('此包申请以下权限。批准只对当前摘要生效。', 'This package requests the following permissions. Approval applies to this digest.') :
          label('此包未声明主机权限。批准只对当前摘要生效。', 'This package declares no host permissions. Approval applies to this digest.')}</p>
        {!!permissions.length && <ul className="plugin-permissions">{permissions.map(permission => <li key={permission}><code>{permission}</code></li>)}</ul>}
        {needsHTTP && <>
          <h3>{label('允许访问的 HTTP 地址', 'Approved HTTP endpoints')}</h3>
          <p>{label('脚本按别名访问获批的 URL。预演会跳过写请求。',
            'Plugins access approved URLs by alias. Check mode skips write requests.')}</p>
          {endpoints.map((row, index) => <fieldset className="plugin-scope" key={row.key}>
            <legend>{label('HTTP 地址', 'HTTP endpoint')} {index + 1}</legend>
            <label>{label('别名', 'Alias')}<input className="form-input" required value={row.alias} disabled={busy}
              onChange={event => editEndpoint(row.key, { alias: event.target.value })} placeholder="health" /></label>
            <label>{label('请求方法', 'Method')}<select className="form-input" value={row.method} disabled={busy}
              onChange={event => editEndpoint(row.key, { method: event.target.value as EndpointRow['method'] })}>
              <option>GET</option><option>HEAD</option><option>POST</option><option>PUT</option><option>PATCH</option><option>DELETE</option>
            </select></label>
            <label className="plugin-scope-path">URL<input className="form-input" required type="url" value={row.url} disabled={busy}
              autoComplete="off" spellCheck={false} onChange={event => editEndpoint(row.key, { url: event.target.value })} placeholder="https://example.com/health" /></label>
            <label>{label('连接位置', 'Connection location')}
              <select className="form-input" value={row.location ?? 'control'} disabled={busy}
                onChange={event => editEndpoint(row.key, { location: event.target.value as EndpointRow['location'] })}>
                <option value="control">{label('控制端', 'Controller')}</option>
                <option value="target">{label('目标机 SSH 隧道', 'Target SSH tunnel')}</option>
              </select>
            </label>
            <label>{label('允许的查询参数（逗号分隔）', 'Allowed query keys (comma separated)')}
              <input className="form-input" value={row.query} disabled={busy}
                onChange={event => editEndpoint(row.key, { query: event.target.value })} />
            </label>
            <label><input type="checkbox" checked={!!row.allowAuthorization} disabled={busy}
              onChange={event => editEndpoint(row.key, { allowAuthorization: event.target.checked })} />{label('允许 Authorization 请求头', 'Allow Authorization header')}</label>
            <label><input type="checkbox" checked={!!row.appendPathSegment} disabled={busy}
              onChange={event => editEndpoint(row.key, { appendPathSegment: event.target.checked })} />{label('允许追加一个路径段', 'Allow one appended path segment')}</label>
            <button type="button" className="btn btn-secondary btn-sm" disabled={busy}
              onClick={() => setEndpoints(previous => previous.filter(entry => entry.key !== row.key))}>{label('移除此地址', 'Remove endpoint')}</button>
          </fieldset>)}
          <button type="button" className="btn btn-secondary" disabled={busy || endpoints.length >= 16} onClick={() => {
            const entry = { key: nextEndpoint.current++, alias: '', url: '', query: '', method: 'GET' as const };
            setEndpoints(previous => [...previous, entry]);
          }}>{label('添加 HTTP 地址', 'Add HTTP endpoint')}</button>
        </>}
        {!!profiles.length && <fieldset className="plugin-asset-options" disabled={busy}>
          <legend>{label('允许执行的固定命令', 'Approved command profiles')}</legend>
          {profiles.map(profile => <label key={profile.id}>
            <input type="checkbox" checked={selectedProfiles.includes(profile.id)} onChange={event => {
              const checked = event.target.checked;
              setSelectedProfiles(previous => checked ? [...previous, profile.id] : previous.filter(id => id !== profile.id));
            }} />{profile.title}
          </label>)}
        </fieldset>}
        {fields.map(field => <label className="plugin-scope-path" key={field.name}>
          <code>{field.name}</code> (JSON)
          <textarea className="form-input" rows={4} required disabled={busy} value={resourceValues[field.name] ?? ''}
            placeholder={field.example} spellCheck={false}
            onChange={event => setResourceValues(previous => ({ ...previous, [field.name]: event.target.value }))} />
        </label>)}
        {needsRoots && <>
          <h3>{label('允许写入的远端目录', 'Writable remote directories')}</h3>
          <p>{label('主机、端口、SSH 用户和提权方式必须与剧本一致。目录需要预先创建，由实际执行用户拥有，权限为 0700。',
            'Match the playbook’s SSH connection and elevation settings. Create the directory beforehand with mode 0700 and ownership by the effective user.')}</p>
          {!!roots.length && <p>{label('已带出之前的目录范围，请核对后批准。', 'Previous directory scopes are prefilled. Review them before approving.')}</p>}
          <PluginAssetScopePicker rows={rows} zh={language === 'zh'} disabled={busy} allowBecome={needsElevation} onAdd={scopes => {
            const entries = scopes.map(scope => ({ ...scope, key: nextKey.current++ }));
            setRows(previous => [...previous, ...entries]);
            setError('');
          }} />
          <h3 className="plugin-approval-list-title">{label('待确认授权清单', 'Scopes to approve')}（{rows.length}）</h3>
          {!rows.length && <p>{label('从资产清单添加，也可以手动填写主机。', 'Add from inventory or enter a host manually.')}</p>}
          {rows.map((row, index) => <fieldset className="plugin-scope" key={row.key}>
            <legend>{label('目录范围', 'Directory scope')} {index + 1}</legend>
            {field(row, 'address', label('主机地址', 'Host'), 'host.example.test')}
            {field(row, 'port', label('端口', 'Port'))}
            {field(row, 'user', label('SSH 用户', 'SSH user'), 'ops')}
            {field(row, 'alias', label('目录别名', 'Alias'), 'test')}
            {field(row, 'path', label('远端绝对路径', 'Absolute remote path'), '/home/ops/fleetkite-tests')}
            {needsElevation && <label>{label('执行身份', 'Execution identity')}
              <select className="form-input" disabled={busy} value={row.become?.method ?? ''} onChange={event => {
                const method = event.target.value as '' | 'sudo' | 'su';
                setRows(previous => previous.map(entry => entry.key === row.key
                  ? { ...entry, become: method ? { method, user: entry.become?.user ?? '' } : undefined } : entry));
              }}><option value="">{label('SSH 登录用户', 'SSH login user')}</option><option>sudo</option><option>su</option></select>
            </label>}
            {row.become && <label>{label('提权目标用户', 'Effective user')}<input className="form-input" required disabled={busy}
              value={row.become.user} onChange={event => {
                const user = event.target.value;
                setRows(previous => previous.map(entry => entry.key === row.key && entry.become
                  ? { ...entry, become: { ...entry.become, user } } : entry));
              }} /></label>}
            <button type="button" className="btn btn-secondary btn-sm" disabled={busy}
              onClick={() => setRows(previous => previous.filter(entry => entry.key !== row.key))}>{label('移除此范围', 'Remove scope')}</button>
          </fieldset>)}
          <button type="button" className="btn btn-secondary" disabled={busy} onClick={() => {
            const entry = emptyScope(nextKey.current++);
            setRows(previous => [...previous, entry]);
          }}>{label('手动添加主机', 'Add a host manually')}</button>
        </>}
        {error && <p className="plugin-error" role="alert">{error}</p>}
      </div>
      <footer className="plugin-approval-footer">
        <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>{label('取消', 'Cancel')}</button>
        <button type="submit" className="btn btn-primary" disabled={busy || (needsRoots && !rows.length) ||
          (needsHTTP && !endpoints.length) || (needsElevation && !rows.some(row => row.become)) || profiles.some(profile => !profiles.some(option => option.permission === profile.permission && selectedProfiles.includes(option.id)))}>
          {label('批准此摘要', 'Approve this digest')}</button>
      </footer>
    </form>
  </dialog>;
}
