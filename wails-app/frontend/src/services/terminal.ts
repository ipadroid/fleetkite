export const terminalPhaseMessage = 'fleetkite:terminal-phase';
export const terminalPhases = ['connecting', 'connected', 'disconnected', 'failed', 'expired'] as const;
export type TerminalPhase = typeof terminalPhases[number];
export type TerminalSessionKind = 'ssh' | 'local';

export interface TerminalHost {
  id: number;
  name?: string;
  ip: string;
  port: number;
  user: string;
  branch?: string;
}

export function isLocalSession(tab?: { kind?: TerminalSessionKind }): boolean {
  return tab?.kind === 'local';
}

export function localTabTitle(shellLabel: string | undefined, fallback: string): string {
  const cleaned = (shellLabel ?? '').trim();
  return cleaned || fallback;
}

export interface TerminalAsset extends TerminalHost {
  groups?: number[];
}

interface TerminalGroup {
  id: number;
  name: string;
}

export function terminalEndpoint(host: TerminalHost) {
  const ip = host.ip.includes(':') ? `[${host.ip}]` : host.ip;
  const port = host.port > 0 ? `:${host.port}` : '';
  return `${host.user ? `${host.user}@` : ''}${ip}${port}`;
}

export function terminalHostGroups(hosts: TerminalAsset[], groups: TerminalGroup[], ungrouped: string, query: string) {
  const branches = groups.map(group => ({ key: `group-${group.id}`, name: group.name, hosts: [] as TerminalAsset[] }));
  const byGroup = new Map(groups.map((group, index) => [group.id, branches[index]]));
  const unmatched = { key: 'ungrouped', name: ungrouped, hosts: [] as TerminalAsset[] };

  for (const host of hosts) {
    let assigned = false;
    for (const id of new Set(host.groups ?? [])) {
      const branch = byGroup.get(id);
      if (branch) {
        branch.hosts.push(host);
        assigned = true;
      }
    }
    if (!assigned) unmatched.hosts.push(host);
  }
  if (unmatched.hosts.length) branches.push(unmatched);

  const filter = query.trim().toLocaleLowerCase();
  return branches.flatMap(branch => {
    if (!filter || branch.name.toLocaleLowerCase().includes(filter)) return [branch];
    const matches = branch.hosts.filter(host =>
      [host.name ?? '', terminalEndpoint(host)].some(value => value.toLocaleLowerCase().includes(filter)));
    return matches.length ? [{ ...branch, hosts: matches }] : [];
  });
}
