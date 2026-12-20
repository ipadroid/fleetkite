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
  if (!raw || typeof raw !== 'object') {
    throw new Error('Plugin impact preview returned no report');
  }
  return {
    checked: Number.isFinite(Number(raw.checked)) ? Number(raw.checked) : 0,
    issues: Array.isArray(raw.issues) ? raw.issues.map((issue: any) => ({
      location: String(issue?.location ?? ''),
      severity: String(issue?.severity ?? ''),
      message: String(issue?.message ?? ''),
    })) : [],
    addedPermissions: Array.isArray(raw.addedPermissions)
      ? raw.addedPermissions.map((permission: unknown) => String(permission))
      : [],
    approved: raw.approved === true,
  };
}
