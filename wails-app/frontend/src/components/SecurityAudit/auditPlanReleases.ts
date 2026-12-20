import { auditPlanChoices } from './auditPlanPins';

export function sanitizeAuditPins(input: unknown): Record<string, string> {
  const out: Record<string, string> = {};
  if (!input || typeof input !== 'object' || Array.isArray(input)) return out;
  for (const [id, digest] of Object.entries(input as Record<string, unknown>)) {
    if (id.trim() && typeof digest === 'string' && digest.trim()) out[id] = digest;
  }
  return out;
}

/**
 * New drafts (copies, release rollbacks and migration drafts) need every
 * referenced pin passed as an explicit exact choice because the backend has no
 * existing lock to inherit. Existing plans keep their immutable lock server-side
 * and only receive explicit choices for previously unlocked plugins.
 */
export function buildAuditPlanSaveChoices(
  source: string,
  baseId: number,
  basePins: Record<string, string>,
  workingPins: Record<string, string>,
  choices: Record<string, string>,
): Record<string, string> {
  if (baseId === 0) {
    return auditPlanChoices(source, {}, { ...choices, ...workingPins });
  }
  return auditPlanChoices(source, basePins, choices);
}
