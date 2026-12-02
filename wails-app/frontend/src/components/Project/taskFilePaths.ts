import type { RoleFileSection } from '../../services/api';

/**
 * 判断路径是否包含动态模板变量（如 {{ env }}）或为空
 */
export function isDynamicTemplatePath(filePath: unknown): boolean {
  if (typeof filePath !== 'string') return true;
  const trimmed = filePath.trim();
  if (!trimmed) return true;
  return trimmed.includes('{{') || trimmed.includes('}}');
}

/**
 * 规约 POSIX 相对路径，遇到越出根目录的 .. 或绝对路径返回 null
 */
function normalizePosixRelative(rawPath: string): string | null {
  const unified = rawPath.replace(/\\/g, '/').trim();
  if (!unified || unified.startsWith('/') || /^[a-zA-Z]:/.test(unified)) return null;
  const parts = unified.split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (stack.length === 0) return null;
      stack.pop();
    } else {
      stack.push(part);
    }
  }
  return stack.length > 0 ? stack.join('/') : null;
}

/**
 * 在项目级上下文中解析 include_tasks 的目标相对路径
 * - currentFileRelPath 为 null 或 'playbook.yml' 时表示主剧本（项目根目录）
 * - currentFileRelPath 为子文件（如 'tasks/sub/main.yml'）时相对其所在目录解析（支持 '../fixtures/included.yml' -> 'fixtures/included.yml'）
 */
export function resolveProjectIncludeTaskPath(currentFileRelPath: string | null | undefined, includeFile: string): string | null {
  if (isDynamicTemplatePath(includeFile)) return null;
  const cleanInclude = includeFile.replace(/\\/g, '/').trim();
  if (cleanInclude.startsWith('/') || /^[a-zA-Z]:/.test(cleanInclude)) return null;

  const currentClean = (currentFileRelPath || '').replace(/\\/g, '/').trim();
  const baseDir = !currentClean || currentClean === 'playbook.yml'
    ? ''
    : currentClean.includes('/')
      ? currentClean.slice(0, currentClean.lastIndexOf('/'))
      : '';

  const joined = baseDir ? `${baseDir}/${cleanInclude}` : cleanInclude;
  return normalizePosixRelative(joined);
}

/**
 * 在角色 tasks/ 目录上下文中解析 include_tasks 的目标相对路径
 * - 支持直接写 'install.yml' -> 'install.yml'
 * - 支持带目录前缀 'tasks/install.yml' -> 'install.yml'
 * - 支持在子目录文件（如 'sub/setup.yml'）中通过 '../common.yml' 解析为 'common.yml'
 */
export function resolveRoleIncludeTaskPath(currentFileRelPath: string | null | undefined, includeFile: string): string | null {
  if (isDynamicTemplatePath(includeFile)) return null;
  const cleanInclude = includeFile.replace(/\\/g, '/').trim();
  if (cleanInclude.startsWith('/') || /^[a-zA-Z]:/.test(cleanInclude)) return null;

  const strippedLeading = cleanInclude.replace(/^\.\//, '');
  if (strippedLeading === 'tasks' || strippedLeading.startsWith('tasks/')) {
    const underTasks = strippedLeading.slice('tasks/'.length);
    return normalizePosixRelative(underTasks);
  }

  const currentClean = (currentFileRelPath || '').replace(/\\/g, '/').trim();
  const baseDir = currentClean.includes('/')
    ? currentClean.slice(0, currentClean.lastIndexOf('/'))
    : '';
  const joined = baseDir ? `${baseDir}/${cleanInclude}` : cleanInclude;
  return normalizePosixRelative(joined);
}

export type FileNameValidationError =
  | 'empty'
  | 'absolute'
  | 'traversal'
  | 'invalidChars'
  | 'trailingSlash'
  | 'invalidExtension';

export interface NormalizeFileNameOptions {
  /** 如项目任务文件默认前缀 'tasks/' */
  defaultPrefix?: string;
  /** 如 '.yml' 或 '.j2' */
  defaultExtension: string;
  /** 若提供，校验最终扩展名必须命中列表之一（小写） */
  allowedExtensions?: string[];
}

export interface NormalizeFileNameResult {
  path?: string;
  error?: FileNameValidationError;
}

/**
 * 校验并规范化新建/重命名的相对文件路径（支持默认前缀与默认后缀补全）
 */
export function normalizeRelativeFileName(rawInput: string, options: NormalizeFileNameOptions): NormalizeFileNameResult {
  const trimmed = rawInput.replace(/\\/g, '/').trim();
  if (!trimmed) return { error: 'empty' };
  if (trimmed.startsWith('/') || /^[a-zA-Z]:/.test(trimmed)) return { error: 'absolute' };
  if (trimmed.endsWith('/')) return { error: 'trailingSlash' };
  if (/[\x00-\x1f<>:"|?*]/.test(trimmed)) return { error: 'invalidChars' };

  const withoutLeadingDot = trimmed.replace(/^\.\//, '');
  if (!withoutLeadingDot) return { error: 'empty' };

  const segments = withoutLeadingDot.split('/');
  for (const seg of segments) {
    if (!seg || seg === '.') return { error: 'invalidChars' };
    if (seg === '..') return { error: 'traversal' };
  }

  let candidate = withoutLeadingDot;
  if (options.defaultPrefix && !candidate.includes('/')) {
    const prefix = options.defaultPrefix.endsWith('/') ? options.defaultPrefix : `${options.defaultPrefix}/`;
    candidate = `${prefix}${candidate}`;
  }

  const lastSlash = candidate.lastIndexOf('/');
  const baseName = lastSlash >= 0 ? candidate.slice(lastSlash + 1) : candidate;
  if (!baseName || baseName.startsWith('.') && baseName.indexOf('.', 1) === -1 && baseName.length === 1) {
    return { error: 'invalidChars' };
  }

  const dotIdx = baseName.lastIndexOf('.');
  if (dotIdx <= 0) {
    const ext = options.defaultExtension.startsWith('.') ? options.defaultExtension : `.${options.defaultExtension}`;
    candidate = `${candidate}${ext}`;
  } else if (options.allowedExtensions && options.allowedExtensions.length > 0) {
    const actualExt = baseName.slice(dotIdx).toLowerCase();
    if (!options.allowedExtensions.includes(actualExt)) {
      return { error: 'invalidExtension' };
    }
  }

  return { path: candidate };
}

/**
 * 判断角色文件是否为受保护入口文件（禁止重命名与删除）
 * 特别要求：tasks/main.yml 与 tasks/main.yaml 禁止删除与重命名
 */
export function isProtectedRoleEntryFile(section: RoleFileSection, relPath: string, isEntryFlag?: boolean): boolean {
  const normalized = relPath.replace(/\\/g, '/').trim().toLowerCase();
  if (section === 'tasks' && (normalized === 'main.yml' || normalized === 'main.yaml')) {
    return true;
  }
  if ((section === 'vars' || section === 'handlers') && (normalized === 'main.yml' || normalized === 'main.yaml')) {
    return true;
  }
  if (section === 'templates' && normalized === 'main.j2') {
    return true;
  }
  return Boolean(isEntryFlag);
}
