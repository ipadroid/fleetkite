import { useEffect, useState } from 'react';
import { api } from '../services/api';
import type { PluginApprovalInventory } from '../services/api';
import { newAssetScopes, selectedPluginAssets } from './pluginApprovalScopes';
import type { PluginScope } from './pluginApprovalScopes';

export function PluginAssetScopePicker({ rows, zh, disabled, allowBecome, onAdd }: {
  rows: PluginScope[];
  zh: boolean;
  disabled: boolean;
  allowBecome: boolean;
  onAdd: (scopes: PluginScope[]) => void;
}) {
  const label = (cn: string, en: string) => zh ? cn : en;
  const [inventory, setInventory] = useState<PluginApprovalInventory>();
  const [loadError, setLoadError] = useState('');
  const [groupIDs, setGroupIDs] = useState<number[]>([]);
  const [hostIDs, setHostIDs] = useState<number[]>([]);
  const [search, setSearch] = useState('');
  const [alias, setAlias] = useState('test');
  const [path, setPath] = useState('');
  const [feedback, setFeedback] = useState('');
  const [method, setMethod] = useState<'' | 'sudo' | 'su'>('');
  const [effectiveUser, setEffectiveUser] = useState('');

  useEffect(() => {
    let live = true;
    api.plugins.approvalTargets().then(data => {
      if (live) setInventory(data);
    }).catch(err => {
      if (live) setLoadError(String(err));
    });
    return () => { live = false; };
  }, []);

  const hosts = inventory?.hosts ?? [];
  const groups = inventory?.groups ?? [];
  const grouped = new Set(selectedPluginAssets(hosts, [], groupIDs).map(host => host.id));
  const selected = selectedPluginAssets(hosts, hostIDs, groupIDs);
  const ready = selected.filter(host => !host.issue).length;
  const term = search.trim().toLowerCase();
  const visibleHosts = hosts.filter(host =>
    [host.name, host.target.address, host.target.user].some(value => value.toLowerCase().includes(term)));

  function toggle(current: number[], id: number, checked: boolean) {
    return checked ? [...current, id] : current.filter(item => item !== id);
  }

  function add() {
    const next = newAssetScopes(selected, rows, alias, path, method ? { method, user: effectiveUser.trim() } : undefined);
    onAdd(next);
    const skipped = ready - next.length;
    const unavailable = selected.length - ready;
    setFeedback(label(
      `已加入 ${next.length} 条授权。已存在 ${skipped} 条，无法解析 SSH 配置的主机 ${unavailable} 台。`,
      `Added ${next.length} scopes. ${skipped} already existed, and ${unavailable} hosts had unresolved SSH settings.`,
    ));
    setGroupIDs([]);
    setHostIDs([]);
  }

  return <details className="plugin-asset-picker">
    <summary>{label('从资产清单批量添加', 'Add from inventory')}</summary>
    <p>{label('选择资产组或主机，展开为本次要审批的 SSH 连接。以后加入分组的主机需要单独审批。',
      'Choose groups or hosts. Approval covers the SSH connections listed for this approval. New group members require separate approval.')}</p>
    {loadError ? <p className="plugin-error" role="alert">{loadError}</p> : !inventory ? <p role="status">
      {label('正在读取资产…', 'Loading inventory…')}</p> : !hosts.length ? <p>
      {label('资产清单中还没有主机。', 'No hosts in inventory.')}</p> : <>
      {groups.length > 0 && <fieldset className="plugin-asset-options" disabled={disabled}>
        <legend>{label('资产组', 'Asset groups')}</legend>
        {groups.map(group => {
          const count = hosts.filter(host => host.groups?.includes(group.id)).length;
          return <label key={group.id}>
            <input type="checkbox" checked={groupIDs.includes(group.id)} disabled={!count}
              onChange={event => setGroupIDs(toggle(groupIDs, group.id, event.target.checked))} />
            {group.name}（{count}）
          </label>;
        })}
      </fieldset>}
      <fieldset className="plugin-asset-options" disabled={disabled}>
        <legend>{label('主机', 'Hosts')}</legend>
        <input type="search" className="form-input" aria-label={label('搜索主机', 'Search hosts')}
          placeholder={label('搜索名称、地址或 SSH 用户', 'Search name, address or SSH user')}
          value={search} onChange={event => setSearch(event.target.value)} />
        <div className="plugin-asset-hosts">
          {visibleHosts.map(host => {
            const inGroup = grouped.has(host.id);
            return <label key={host.id}>
              <input type="checkbox" checked={inGroup || hostIDs.includes(host.id)} disabled={inGroup || !!host.issue}
                onChange={event => setHostIDs(toggle(hostIDs, host.id, event.target.checked))} />
              <span>{host.name || host.target.address}
                <small>{host.target.address} · {host.target.port} · {host.target.user || '—'}
                  {host.issue ? label(' · SSH 配置不可用', ' · SSH settings unavailable') :
                    inGroup ? label(' · 由分组选入', ' · selected by group') : ''}</small>
              </span>
            </label>;
          })}
          {!visibleHosts.length && <p>{label('没有匹配的主机。', 'No matching hosts.')}</p>}
        </div>
      </fieldset>
      <div className="plugin-batch-fields">
        <label>{label('统一目录别名', 'Shared directory alias')}
          <input className="form-input" value={alias} disabled={disabled} onChange={event => setAlias(event.target.value)} /></label>
        <label>{label('统一远端绝对路径', 'Shared absolute remote path')}
          <input className="form-input" value={path} placeholder="/home/ops/fleetkite-tests" disabled={disabled}
            onChange={event => setPath(event.target.value)} /></label>
        {allowBecome && <label>{label('执行身份', 'Execution identity')}
          <select className="form-input" value={method} disabled={disabled} onChange={event => setMethod(event.target.value as typeof method)}>
            <option value="">{label('SSH 登录用户', 'SSH login user')}</option><option>sudo</option><option>su</option>
          </select></label>}
        {method && <label>{label('提权目标用户', 'Effective user')}
          <input className="form-input" value={effectiveUser} disabled={disabled} onChange={event => setEffectiveUser(event.target.value)} /></label>}
      </div>
      <div className="plugin-actions">
        <button type="button" className="btn btn-secondary" disabled={disabled || !ready || !alias.trim() || !path.trim().startsWith('/') || (!!method && !effectiveUser.trim())}
          onClick={add}>{label('加入待确认清单', 'Add to approval list')}</button>
        <small role="status">{label(`已选 ${selected.length} 台 · 可加入 ${ready} 台`, `${selected.length} selected · ${ready} available`)}</small>
      </div>
    </>}
    {feedback && <small role="status">{feedback}</small>}
  </details>;
}
