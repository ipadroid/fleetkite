import * as yaml from 'js-yaml';
import type { AuditPlanDocument, AuditPlanRelease } from '../../services/api';
import { auditPlanChoices } from './auditPlanPins';

export type AuditPlanTemplateKind = 'quick' | 'standard' | 'production';

export type AuditPlanDialogInitMode =
  | { mode: 'plan'; id: number }
  | { mode: 'release'; id: number }
  | { mode: 'template'; template: AuditPlanTemplateKind };

export interface SaveAndPublishAuditPlanParams {
  bridge: {
    SaveAuditPlan(
      base: AuditPlanDocument,
      source: string,
      choices: Record<string, string>,
    ): Promise<AuditPlanDocument>;
    PublishAuditPlan(base: AuditPlanDocument): Promise<AuditPlanRelease>;
  };
  base: AuditPlanDocument;
  source: string;
  workingPins: Record<string, string>;
  choices: Record<string, string>;
  dirty: boolean;
  onSaved?: (saved: AuditPlanDocument) => void;
  onPublished?: (release: AuditPlanRelease) => void;
}

export type SaveAndPublishAuditPlanResult =
  | { ok: true; saved: AuditPlanDocument; release: AuditPlanRelease }
  | { ok: false; stage: 'save'; error: unknown }
  | { ok: false; stage: 'publish'; saved: AuditPlanDocument; error: unknown };

export function sanitizeAuditPins(input: unknown): Record<string, string> {
  const out: Record<string, string> = {};
  if (!input || typeof input !== 'object' || Array.isArray(input)) return out;
  for (const [id, digest] of Object.entries(input as Record<string, unknown>)) {
    if (id.trim() && typeof digest === 'string' && digest.trim()) out[id] = digest;
  }
  return out;
}

/**
 * 新建草稿（副本、模板副本与版本回退副本）需要把所有引用的插件版本锁
 * 作为显式精确选择提交，因为后端没有可继承的历史锁。已有草稿保留服务端
 * 的不可变锁，仅提交此前未锁定插件的显式选择。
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

/**
 * 根据弹框参数确定初始化模式：优先打开指定草稿，其次从指定发布版本
 * 另存副本，默认从模板（缺省 standard）新建副本。
 */
export function resolveAuditPlanDialogInitMode(params: {
  planId?: number;
  releaseId?: number;
  template?: AuditPlanTemplateKind;
}): AuditPlanDialogInitMode {
  if (typeof params.planId === 'number' && params.planId > 0) {
    return { mode: 'plan', id: params.planId };
  }
  if (typeof params.releaseId === 'number' && params.releaseId > 0) {
    return { mode: 'release', id: params.releaseId };
  }
  return { mode: 'template', template: params.template ?? 'standard' };
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

/**
 * 安全读取单文档 YAML 中 plays[0].name，解析失败或缺失时返回空字符串。
 */
export function extractAuditPlanPlayName(source: string): string {
  if (typeof source !== 'string' || !source.trim()) return '';
  try {
    const doc = yaml.load(source, { schema: yaml.CORE_SCHEMA });
    if (!isPlainObject(doc) || !Array.isArray(doc.plays) || !isPlainObject(doc.plays[0])) {
      return '';
    }
    const name = doc.plays[0].name;
    return typeof name === 'string' ? name.trim() : '';
  } catch {
    return '';
  }
}

/**
 * 将单文档 YAML 中的 plays[0].name 替换为新名称；若结构异常则返回原文，
 * 避免破坏不可解析的草稿内容。
 */
export function rewriteAuditPlanPlayName(source: string, nextName: string): string {
  const trimmed = nextName.trim();
  if (typeof source !== 'string' || !source.trim() || !trimmed) return source;
  try {
    const doc = yaml.load(source, { schema: yaml.CORE_SCHEMA });
    if (!isPlainObject(doc) || !Array.isArray(doc.plays) || !isPlainObject(doc.plays[0])) {
      return source;
    }
    doc.plays[0].name = trimmed;
    return yaml.dump(doc, { indent: 2, lineWidth: -1, noRefs: true });
  } catch {
    return source;
  }
}

/**
 * 生成不与现有方案重名的副本名称，避免触发后端名称唯一性约束。
 */
export function makeUniqueAuditPlanName(
  baseName: string,
  existingNames: Iterable<string>,
  english: boolean,
  customSuffix?: string,
): string {
  const taken = new Set<string>();
  for (const name of existingNames) {
    const normalized = typeof name === 'string' ? name.trim() : '';
    if (normalized) taken.add(normalized);
  }
  const fallback = english ? 'Audit Plan' : '体检方案';
  const suffix = (customSuffix ?? (english ? 'Copy' : '副本')).trim();
  const root = baseName.trim() || fallback;
  const candidateBase = suffix ? `${root} · ${suffix}` : root;
  if (!taken.has(candidateBase)) return candidateBase;
  let index = 2;
  while (taken.has(`${candidateBase} ${index}`)) {
    index += 1;
  }
  return `${candidateBase} ${index}`;
}

/**
 * 将后端错误转换为面向用户的双语提示。
 */
export function formatAuditPlanError(err: unknown, english: boolean): string {
  const msg = String(err);
  if (msg.includes('PROJECT_EDIT_CONFLICT')) {
    return english
      ? 'The saved plan changed. Copy your YAML before reopening it.'
      : '已保存的方案有变化。请先复制当前 YAML，再重新打开。';
  }
  if (msg.includes('UNIQUE constraint failed: projects.name')) {
    return english
      ? 'This name is already in use. Change the play name.'
      : '方案与项目名称不能重复，请修改剧本名称。';
  }
  return msg;
}

/**
 * 先保存草稿（若尚未保存或有未保存修改），再自动发布固定版本。
 * 发布失败时保留已保存草稿并回调 onSaved，方便用户直接重试。
 */
export async function saveAndPublishAuditPlan(
  params: SaveAndPublishAuditPlanParams,
): Promise<SaveAndPublishAuditPlanResult> {
  const { bridge, base, source, workingPins, choices, dirty, onSaved, onPublished } = params;
  let saved = base;
  if (base.id === 0 || dirty) {
    try {
      const payloadChoices = buildAuditPlanSaveChoices(
        source,
        base.id,
        base.pins,
        workingPins,
        choices,
      );
      saved = await bridge.SaveAuditPlan(base, source, payloadChoices);
    } catch (error) {
      return { ok: false, stage: 'save', error };
    }
    onSaved?.(saved);
  }
  try {
    const release = await bridge.PublishAuditPlan(saved);
    onPublished?.(release);
    return { ok: true, saved, release };
  } catch (error) {
    return { ok: false, stage: 'publish', saved, error };
  }
}
