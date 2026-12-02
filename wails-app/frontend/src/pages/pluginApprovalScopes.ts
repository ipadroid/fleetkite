import type { PluginApprovalAsset, PluginTextRoot } from '../services/api';

export interface PluginScope {
  address: string;
  port: string;
  user: string;
  alias: string;
  path: string;
  become?: PluginTextRoot['become'];
}

export function selectedPluginAssets(hosts: PluginApprovalAsset[], hostsSelected: number[], groupsSelected: number[]) {
  return hosts.filter(host => hostsSelected.includes(host.id) ||
    host.groups?.some(group => groupsSelected.includes(group)));
}

export function pluginScopeIdentity(scope: Omit<PluginScope, 'path'>): string {
  return JSON.stringify([scope.address.trim(), Number(scope.port), scope.user.trim(), scope.alias.trim(),
    scope.become?.method, scope.become?.user.trim()]);
}

export function newAssetScopes(assets: PluginApprovalAsset[], rows: PluginScope[], alias: string, path: string, become?: PluginTextRoot['become']) {
  const known = new Set(rows.map(pluginScopeIdentity));
  const scopes: PluginScope[] = [];
  for (const asset of assets) {
    if (asset.issue) continue;
    const scope = { ...asset.target, port: String(asset.target.port), alias: alias.trim(), path: path.trim(), ...(become ? { become } : {}) };
    const key = pluginScopeIdentity(scope);
    if (!known.has(key)) {
      known.add(key);
      scopes.push(scope);
    }
  }
  return scopes;
}

export function pluginTextRoots(rows: PluginScope[]): PluginTextRoot[] {
  const targets = new Map<string, PluginTextRoot>();
  const seen = new Set<string>();
  for (const row of rows) {
    const target = { address: row.address.trim(), port: Number(row.port), user: row.user.trim() };
    const alias = row.alias.trim();
    const path = row.path.trim();
    const become = row.become && { ...row.become, user: row.become.user.trim() };
    if (!target.address || !target.user || !alias || !path.startsWith('/') ||
        !Number.isInteger(target.port) || target.port < 1 || target.port > 65535) {
      throw new Error('invalid-scope');
    }
    if (become && (!become.user || become.user === target.user)) throw new Error('invalid-become');
    const scopeIdentity = pluginScopeIdentity(row);
    if (seen.has(scopeIdentity)) throw new Error('duplicate-alias');
    seen.add(scopeIdentity);
    const key = JSON.stringify([target, become]);
    const scope = targets.get(key) ?? { target, ...(become ? { become } : {}), roots: Object.create(null) as Record<string, string> };
    scope.roots[alias] = path;
    targets.set(key, scope);
  }
  return Array.from(targets.values());
}
