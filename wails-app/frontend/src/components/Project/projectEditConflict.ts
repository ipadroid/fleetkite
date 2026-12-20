import type { RoleFiles } from '../../services/api';

export const PROJECT_EDIT_CONFLICT = 'PROJECT_EDIT_CONFLICT';

/** Detects optimistic-concurrency conflicts returned by the desktop bindings. */
export function isProjectEditConflict(error: unknown): boolean {
  if (error == null) return false;
  if (typeof error === 'string') return error.includes(PROJECT_EDIT_CONFLICT);
  if (error instanceof Error) return error.message.includes(PROJECT_EDIT_CONFLICT);
  if (typeof error === 'object') {
    const candidate = error as { message?: unknown; code?: unknown; error?: unknown };
    for (const value of [candidate.message, candidate.code, candidate.error]) {
      if (typeof value === 'string' && value.includes(PROJECT_EDIT_CONFLICT)) return true;
    }
  }
  try {
    return String(error).includes(PROJECT_EDIT_CONFLICT);
  } catch {
    return false;
  }
}

const roleFileFields: Array<[string, keyof RoleFiles]> = [
  ['tasks/main.yml', 'tasks_content'],
  ['vars/main.yml', 'vars_content'],
  ['handlers/main.yml', 'handlers_content'],
  ['templates/main.j2', 'templates_content'],
];

export function roleFilesEqual(left: RoleFiles, right: RoleFiles): boolean {
  return roleFileFields.every(([, field]) => (left[field] ?? '') === (right[field] ?? ''));
}

export function formatRoleFilesForConflict(files: RoleFiles): string {
  return roleFileFields
    .map(([path, field]) => `--- ${path} ---\n${files[field] ?? ''}`)
    .join('\n\n');
}
