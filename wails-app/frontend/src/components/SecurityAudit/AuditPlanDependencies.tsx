import { useMemo } from 'react';
import { useI18n } from '../../i18n';
import type { ManagedPlugin } from '../../services/api';
import {
  AUDIT_PLUGIN_ALLOWED_PERMISSIONS,
  auditPlanPinnedDigest,
  checkAuditPluginPermissions,
  parseAuditPlanDependencies,
  withAuditPlanChoice,
  type AuditPlanDependencyParseError,
} from './auditPlanDependencies.ts';
import './AuditPlanDependencies.css';

export interface AuditPlanDependenciesProps {
  source: string;
  plugins: ManagedPlugin[];
  pins: Record<string, string>;
  choices: Record<string, string>;
  onChange: (choices: Record<string, string>) => void;
  disabled?: boolean;
}

type Issue =
  | { code: 'missing' }
  | { code: 'unselected' }
  | { code: 'unavailable'; digest: string; locked: boolean }
  | { code: 'unapproved' }
  | { code: 'permissions'; exceeded: string[]; duplicated: string[] };

type RowState = 'ready' | 'blocked' | 'missing' | 'unselected' | 'unavailable';

interface DependencyRow {
  id: string;
  locked: boolean;
  pinnedDigest: string;
  selectedDigest: string;
  installed: ManagedPlugin[];
  matched?: ManagedPlugin;
  issues: Issue[];
  state: RowState;
}

interface Labels {
  title: string;
  description: string;
  locked: string;
  unlocked: string;
  version: string;
  digest: string;
  selectLabel: string;
  selectPlaceholder: string;
  noVersion: string;
  empty: string;
  ready: string;
  missing: string;
  missingDetail: string;
  unselected: string;
  unselectedDetail: string;
  unavailable: string;
  unavailableDetail: (digest: string) => string;
  unavailableLockedDetail: (digest: string) => string;
  unapproved: string;
  unapprovedDetail: string;
  permissions: string;
  permissionsExceededDetail: (list: string) => string;
  permissionsDuplicateDetail: (list: string) => string;
  allowedPermissions: string;
  manageHint: string;
  listSeparator: string;
  parseErrors: Record<AuditPlanDependencyParseError, string>;
}

const ZH_LABELS: Labels = {
  title: '外部插件依赖',
  description: '根据当前方案引用的外部插件选择精确版本。已锁定的版本保持不变；安装、授权与权限审查请在插件管理中完成，此处不调用接口。',
  locked: '已锁定',
  unlocked: '未锁定',
  version: '版本',
  digest: '摘要',
  selectLabel: '选择精确版本',
  selectPlaceholder: '请选择精确版本',
  noVersion: '未找到已安装版本',
  empty: '当前方案仅使用内置检查，无需外部插件。',
  ready: '可执行',
  missing: '插件缺失',
  missingDetail: '未在已安装插件中找到该插件。',
  unselected: '未选择版本',
  unselectedDetail: '该插件尚未锁定，请手动选择一个精确版本。',
  unavailable: '不可用版本',
  unavailableDetail: (digest) => '所选摘要 ' + digest + ' 没有对应的已安装版本。',
  unavailableLockedDetail: (digest) => '已锁定摘要 ' + digest + ' 没有对应的已安装版本，既有版本锁不可在此更改。',
  unapproved: '未授权',
  unapprovedDetail: '该精确版本尚未在插件管理中授权。',
  permissions: '权限超出只读白名单',
  permissionsExceededDetail: (list) => '超出权限：' + list + '。',
  permissionsDuplicateDetail: (list) => '权限声明重复：' + list + '。',
  allowedPermissions: '仅允许权限',
  manageHint: '请前往「插件管理」安装插件、审查并授权、调整权限或管理版本；此处不提供授权操作，也不会修改既有版本锁。',
  listSeparator: '、',
  parseErrors: {
    too_large: '方案源码超过 1 MiB 限制，无法解析插件依赖。',
    unsafe_yaml: '方案包含不允许的 YAML 锚点、别名、合并键或标签，已停止解析插件依赖。',
    invalid_yaml: '无法解析方案 YAML，请检查格式。',
    invalid_structure: '方案必须包含单个 Play 的 plays[0].tasks 列表。',
  },
};

const EN_LABELS: Labels = {
  title: 'External plugin dependencies',
  description: 'Choose exact versions for external plugins referenced by this plan. Existing locks never change. Install, approve, and review permissions in Plugin Manager; this component makes no API calls.',
  locked: 'Locked',
  unlocked: 'Not locked',
  version: 'Version',
  digest: 'Digest',
  selectLabel: 'Select exact version',
  selectPlaceholder: 'Select exact version',
  noVersion: 'No installed version found',
  empty: 'This plan uses built-in checks only and needs no external plugins.',
  ready: 'Ready',
  missing: 'Plugin missing',
  missingDetail: 'This plugin is not among the installed plugins.',
  unselected: 'No version selected',
  unselectedDetail: 'This plugin is not locked yet; select an exact version manually.',
  unavailable: 'Version unavailable',
  unavailableDetail: (digest) => 'No installed package matches digest ' + digest + '.',
  unavailableLockedDetail: (digest) => 'No installed package matches locked digest ' + digest + '; existing version locks cannot be changed here.',
  unapproved: 'Not approved',
  unapprovedDetail: 'This exact version has not been approved in Plugin Manager.',
  permissions: 'Permissions exceed read-only allowlist',
  permissionsExceededDetail: (list) => 'Disallowed permissions: ' + list + '.',
  permissionsDuplicateDetail: (list) => 'Duplicate permissions: ' + list + '.',
  allowedPermissions: 'Allowed permissions',
  manageHint: 'Go to Plugin Manager to install plugins, review and approve them, adjust permissions, or manage versions. Approval is not granted here, and existing version locks are never changed.',
  listSeparator: ', ',
  parseErrors: {
    too_large: 'Plan source exceeds the 1 MiB limit; plugin dependencies were not parsed.',
    unsafe_yaml: 'Plan contains disallowed YAML anchors, aliases, merge keys, or tags; dependency parsing stopped.',
    invalid_yaml: 'Could not parse the plan YAML; check its syntax.',
    invalid_structure: 'Plan must contain a single play with a plays[0].tasks list.',
  },
};

function ownChoice(choices: Record<string, string> | null | undefined, id: string): string {
  if (!choices || typeof choices !== 'object' || !Object.prototype.hasOwnProperty.call(choices, id)) {
    return '';
  }
  const value = (choices as Record<string, unknown>)[id];
  return typeof value === 'string' ? value : '';
}

function shortDigest(digest: string): string {
  return digest.length > 12 ? digest.slice(0, 12) : digest;
}

function buildRows(
  source: string,
  plugins: ManagedPlugin[],
  pins: Record<string, string>,
  choices: Record<string, string>,
): DependencyRow[] {
  const parsed = parseAuditPlanDependencies(source);
  if (parsed.error) return [];
  const installedPlugins = Array.isArray(plugins) ? plugins : [];
  return parsed.plugins.map((id) => {
    const pinned = auditPlanPinnedDigest(pins, id);
    const locked = pinned !== '';
    const chosen = ownChoice(choices, id);
    const selectedDigest = locked ? pinned : (chosen.trim() ? chosen : '');
    const installed: ManagedPlugin[] = [];
    const seenDigests = new Set<string>();
    for (const plugin of installedPlugins) {
      if (!plugin || !plugin.info || plugin.info.name !== id) continue;
      const digest = typeof plugin.info.sha256 === 'string' ? plugin.info.sha256 : '';
      if (!digest || seenDigests.has(digest)) continue;
      seenDigests.add(digest);
      installed.push(plugin);
    }
    const matched = selectedDigest
      ? installed.find((plugin) => plugin.info.sha256 === selectedDigest)
      : undefined;
    const issues: Issue[] = [];
    if (installed.length === 0) {
      issues.push({ code: 'missing' });
    } else if (!selectedDigest) {
      issues.push({ code: 'unselected' });
    } else if (!matched) {
      issues.push({ code: 'unavailable', digest: selectedDigest, locked });
    }
    if (matched) {
      if (!matched.approval) issues.push({ code: 'unapproved' });
      const permissionCheck = checkAuditPluginPermissions(matched.info?.manifest?.permissions);
      if (permissionCheck.exceeded.length || permissionCheck.duplicated.length) {
        issues.push({ code: 'permissions', exceeded: permissionCheck.exceeded, duplicated: permissionCheck.duplicated });
      }
    }
    let state: RowState = 'ready';
    if (issues.some((issue) => issue.code === 'missing')) state = 'missing';
    else if (issues.some((issue) => issue.code === 'unavailable')) state = 'unavailable';
    else if (issues.some((issue) => issue.code === 'unselected')) state = 'unselected';
    else if (issues.length > 0) state = 'blocked';
    return { id, locked, pinnedDigest: pinned, selectedDigest, installed, matched, issues, state };
  });
}

function showManagerHint(issues: Issue[]): boolean {
  return issues.some((issue) => issue.code !== 'unselected');
}

function renderIssue(issue: Issue, copy: Labels) {
  if (issue.code === 'missing') {
    return (
      <p key="missing" className="audit-plan-dependencies-issue is-danger" data-issue="missing">
        <strong>{copy.missing}</strong>
        <span className="audit-plan-dependencies-issue-detail">{copy.missingDetail}</span>
      </p>
    );
  }
  if (issue.code === 'unselected') {
    return (
      <p key="unselected" className="audit-plan-dependencies-issue is-warning" data-issue="unselected">
        <strong>{copy.unselected}</strong>
        <span className="audit-plan-dependencies-issue-detail">{copy.unselectedDetail}</span>
      </p>
    );
  }
  if (issue.code === 'unavailable') {
    return (
      <p key="unavailable" className="audit-plan-dependencies-issue is-danger" data-issue="unavailable">
        <strong>{copy.unavailable}</strong>
        <span className="audit-plan-dependencies-issue-detail">
          {issue.locked
            ? copy.unavailableLockedDetail(issue.digest)
            : copy.unavailableDetail(issue.digest)}
        </span>
      </p>
    );
  }
  if (issue.code === 'unapproved') {
    return (
      <p key="unapproved" className="audit-plan-dependencies-issue is-danger" data-issue="unapproved">
        <strong>{copy.unapproved}</strong>
        <span className="audit-plan-dependencies-issue-detail">{copy.unapprovedDetail}</span>
      </p>
    );
  }
  return (
    <p key="permissions" className="audit-plan-dependencies-issue is-danger" data-issue="permissions">
      <strong>{copy.permissions}</strong>
      {issue.exceeded.length > 0 && (
        <span className="audit-plan-dependencies-issue-detail">
          {copy.permissionsExceededDetail(issue.exceeded.join(copy.listSeparator))}
        </span>
      )}
      {issue.duplicated.length > 0 && (
        <span className="audit-plan-dependencies-issue-detail">
          {copy.permissionsDuplicateDetail(issue.duplicated.join(copy.listSeparator))}
        </span>
      )}
      <span className="audit-plan-dependencies-issue-detail">
        {copy.allowedPermissions}: <code>{AUDIT_PLUGIN_ALLOWED_PERMISSIONS.join(' / ')}</code>
      </span>
    </p>
  );
}

export function AuditPlanDependencies({
  source,
  plugins,
  pins,
  choices,
  onChange,
  disabled = false,
}: AuditPlanDependenciesProps) {
  const { language } = useI18n();
  const copy = language === 'zh' ? ZH_LABELS : EN_LABELS;
  const parsed = useMemo(() => parseAuditPlanDependencies(source ?? ''), [source]);
  const rows = useMemo(
    () => buildRows(source ?? '', plugins, pins, choices),
    [source, plugins, pins, choices],
  );

  function handleSelect(id: string, digest: string) {
    if (disabled || !digest.trim()) return;
    onChange(withAuditPlanChoice(source ?? '', pins ?? {}, choices ?? {}, id, digest));
  }

  return (
    <section className="audit-plan-dependencies" aria-label={copy.title} data-testid="audit-plan-dependencies">
      <div className="audit-plan-dependencies-header">
        <h3>{copy.title}</h3>
        <p>{copy.description}</p>
      </div>

      {parsed.error ? (
        <p className="audit-plan-dependencies-error" role="alert" data-parse-error={parsed.error}>
          {copy.parseErrors[parsed.error]}
        </p>
      ) : rows.length === 0 ? (
        <p className="audit-plan-dependencies-empty">{copy.empty}</p>
      ) : (
        <ul className="audit-plan-dependencies-list">
          {rows.map((row) => (
            <li
              key={row.id}
              className="audit-plan-dependencies-row"
              data-plugin-id={row.id}
              data-locked={row.locked ? 'true' : 'false'}
              data-state={row.state}
            >
              <div className="audit-plan-dependencies-identity">
                <code className="audit-plan-dependencies-id">{row.id}</code>
                <span
                  className={
                    'audit-plan-dependencies-badge ' + (row.locked ? 'is-locked' : 'is-unlocked')
                  }
                >
                  {row.locked ? copy.locked : copy.unlocked}
                </span>
              </div>

              {row.locked && (
                <p className="audit-plan-dependencies-meta">
                  <span>
                    {copy.digest}:{' '}
                    <code className="audit-plan-dependencies-digest">{row.pinnedDigest}</code>
                  </span>
                  <span>
                    {copy.version}:{' '}
                    <strong>{row.matched ? row.matched.info.version : copy.noVersion}</strong>
                  </span>
                </p>
              )}

              {!row.locked && row.installed.length > 0 && (
                <label className="audit-plan-dependencies-select">
                  <span>{copy.selectLabel}</span>
                  <select
                    value={row.matched ? row.selectedDigest : ''}
                    disabled={disabled}
                    aria-label={copy.selectLabel + ' ' + row.id}
                    onChange={(event) => handleSelect(row.id, event.target.value)}
                  >
                    <option value="" disabled>{copy.selectPlaceholder}</option>
                    {row.installed.map((plugin) => (
                      <option key={plugin.info.sha256} value={plugin.info.sha256}>
                        {plugin.info.version} · {shortDigest(plugin.info.sha256)}
                      </option>
                    ))}
                  </select>
                </label>
              )}

              {!row.locked && row.matched && (
                <p className="audit-plan-dependencies-meta">
                  <span>
                    {copy.version}: <strong>{row.matched.info.version}</strong>
                  </span>
                  <span>
                    {copy.digest}:{' '}
                    <code className="audit-plan-dependencies-digest">{row.selectedDigest}</code>
                  </span>
                </p>
              )}

              <div className="audit-plan-dependencies-status">
                {row.issues.length === 0 ? (
                  <p className="audit-plan-dependencies-ready" data-issue="ready">{copy.ready}</p>
                ) : (
                  row.issues.map((issue) => renderIssue(issue, copy))
                )}
                {showManagerHint(row.issues) && (
                  <p className="audit-plan-dependencies-hint" data-hint="plugin-manager">
                    {copy.manageHint}
                  </p>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
