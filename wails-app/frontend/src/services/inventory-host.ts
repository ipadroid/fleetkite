import type { Host } from './api';

export function hostVars(raw?: string): Record<string, unknown> | undefined {
  if (!raw) return undefined;
  try {
    let vars = JSON.parse(raw);
    if (typeof vars === 'string') vars = JSON.parse(vars);
    return vars && typeof vars === 'object' && !Array.isArray(vars) ? vars : undefined;
  } catch {
    return undefined;
  }
}

export function hostGroupIds(host: Host): number[] {
  if (Array.isArray(host.groups)) return host.groups;
  const groups = hostVars(host.vars)?.groups;
  return Array.isArray(groups) ? groups.filter((id): id is number => typeof id === 'number') : [];
}
