/**
 * Desktop plugin impact preview bridge.
 * The main-process binding and generated Wails wrappers are provided by the
 * desktop backend; this module keeps the call isolated from api.ts.
 */

export interface ProjectCheckIssue {
  location: string;
  severity: string;
  message: string;
}

export interface ProjectCheckReport {
  checked: number;
  issues: ProjectCheckIssue[];
  addedPermissions: string[];
  approved: boolean;
}

function getApp(): any {
  if (typeof window !== 'undefined' && (window as any).go?.main?.App) {
    return (window as any).go.main.App;
  }
  return null;
}

export async function previewPluginChange(projectID: number, id: string, digest: string): Promise<ProjectCheckReport> {
  const app = getApp();
  if (!app || typeof app.PreviewPluginChange !== 'function') {
    throw new Error('Plugin impact preview requires the current desktop backend');
  }
  const raw = await app.PreviewPluginChange(projectID, id, digest);
  if (!raw || !Number.isSafeInteger(raw.checked) || raw.checked < 0 || typeof raw.approved !== 'boolean' ||
      !Array.isArray(raw.issues) || !raw.issues.every((issue: ProjectCheckIssue) =>
        issue && typeof issue.location === 'string' && typeof issue.message === 'string' &&
        ['error', 'warning', 'deferred'].includes(issue.severity)) ||
      !Array.isArray(raw.addedPermissions) || !raw.addedPermissions.every((p: unknown) => typeof p === 'string')) {
    throw new Error('Invalid plugin impact report');
  }
  return raw;
}
