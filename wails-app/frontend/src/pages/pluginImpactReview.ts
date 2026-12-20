import type { ProjectCheckIssue, ProjectCheckReport } from '../services/pluginImpact';

export interface ImpactProject {
  id: number;
  name: string;
  version: string;
  digest: string;
}

export interface ImpactEntry {
  project: ImpactProject;
  report?: ProjectCheckReport;
  error?: string;
}

export interface ImpactTargetSnapshot {
  pluginId: string;
  digest: string;
  projectIds: number[];
}

export type ImpactBlockReason = 'preview-failed' | 'missing-report' | 'error-issues';

export interface ReportReview {
  blocked: boolean;
  errors: ProjectCheckIssue[];
  requiresAcknowledgement: boolean;
  canConfirm: boolean;
}

export interface BatchReview {
  eligibleIds: number[];
  blockedIds: number[];
  requiresAcknowledgement: boolean;
  canApply: boolean;
}

export function severityKey(severity: string): string {
  return severity.trim().toLowerCase();
}

export function isBlockingIssue(issue: { severity: string }): boolean {
  return severityKey(issue.severity) === 'error';
}

export function reportBlocks(report: ProjectCheckReport): boolean {
  return report.issues.some(isBlockingIssue);
}

export function reportNeedsAcknowledgement(report: ProjectCheckReport): boolean {
  return !report.approved || report.issues.some(issue => !isBlockingIssue(issue));
}

export function reviewReport(report: ProjectCheckReport, acknowledged: boolean): ReportReview {
  const blocked = reportBlocks(report);
  const requiresAcknowledgement = reportNeedsAcknowledgement(report);
  return {
    blocked,
    errors: report.issues.filter(isBlockingIssue),
    requiresAcknowledgement,
    canConfirm: !blocked && (!requiresAcknowledgement || acknowledged),
  };
}

export function entryBlockReason(entry: ImpactEntry): ImpactBlockReason | undefined {
  if (entry.error) return 'preview-failed';
  if (!entry.report) return 'missing-report';
  if (reportBlocks(entry.report)) return 'error-issues';
  return undefined;
}

export function reviewEntries(entries: ImpactEntry[], acknowledged: boolean): BatchReview {
  const eligible = entries.filter(entry => !entryBlockReason(entry));
  const blocked = entries.filter(entry => entryBlockReason(entry));
  const requiresAcknowledgement = eligible.some(entry => !!entry.report && reportNeedsAcknowledgement(entry.report));
  return {
    eligibleIds: eligible.map(entry => entry.project.id),
    blockedIds: blocked.map(entry => entry.project.id),
    requiresAcknowledgement,
    canApply: eligible.length > 0 && (!requiresAcknowledgement || acknowledged),
  };
}

export async function loadImpactEntries(
  projects: ImpactProject[],
  pluginId: string,
  digest: string,
  preview: (projectID: number, id: string, digest: string) => Promise<ProjectCheckReport>,
  active: () => boolean = () => true,
): Promise<ImpactEntry[]> {
  // Bound concurrent scans and stop dispatching queued projects on cancellation.
  const entries: ImpactEntry[] = [];
  let next = 0;
  async function worker() {
    while (active() && next < projects.length) {
      const index = next++;
      const project = projects[index];
      try {
        entries[index] = { project, report: await preview(project.id, pluginId, digest) };
      } catch (error) {
        entries[index] = { project, error: error instanceof Error ? error.message : String(error) };
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(4, projects.length) }, worker));
  return entries;
}

export function impactTargetMatches(snapshot: ImpactTargetSnapshot, current: ImpactTargetSnapshot): boolean {
  if (snapshot.pluginId !== current.pluginId || snapshot.digest !== current.digest) return false;
  if (snapshot.projectIds.length !== current.projectIds.length) return false;
  return snapshot.projectIds.every(id => current.projectIds.includes(id));
}

export function createRequestTracker() {
  let current = 0;
  return {
    begin() { current += 1; return current; },
    cancel() { current += 1; },
    isCurrent(token: number) { return token === current; },
  };
}
