import { useState } from 'react';
import { useI18n } from '../../i18n';
import type {
  AuditPlanRelease,
  Group,
  Host,
  SecurityAuditReportSummary,
  SecurityAuditScope,
} from '../../services/api';
import { formatReportScore, MAX_SECURITY_AUDIT_HOSTS } from '../../services/security-audit-utils';
import type { AuditPlanTemplateKind } from './auditPlanReleases';
import './AuditWorkspace.css';

export type PlanChoice = AuditPlanTemplateKind | AuditPlanRelease;
export type EditorTarget = { template: AuditPlanTemplateKind } | { planId: number } | { releaseId: number };
const presets = ['quick', 'standard', 'production'] as const;
const icons = {
  quick: 'M14 2 4 14h7l-1 8 10-13h-7z',
  standard: 'M12 2 3 6v5q0 7 9 11 9-4 9-11V6z M8 12l3 3 5-6',
  production: 'm2 7 10-5 10 5-10 5z M2 12l10 5 10-5 M2 17l10 5 10-5',
  host: 'M3 3h18v7H3z M3 14h18v7H3z M7 6.5h1 M7 17.5h1',
  clock: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0 M12 6v6l4 2',
  run: 'M6 3v18l14-9z',
  check: 'm5 12 4 4L19 6',
  right: 'm9 5 7 7-7 7',
  lock: 'M5 10h14v11H5z M8 10V7a4 4 0 0 1 8 0v3',
};

export function AuditIcon({ name, size = 16 }: { name: keyof typeof icons; size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      fill="none"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={icons[name]} />
    </svg>
  );
}

function presetInfo(en: boolean) {
  return en
    ? {
        quick: ['Quick audit', '8 checks · Daily essentials'],
        standard: ['Standard audit', '16 checks · Security and health'],
        production: ['Production audit', '24 checks · 8 optional'],
      }
    : {
        quick: ['快速体检', '8 项 · 日常排查'],
        standard: ['标准体检', '16 项 · 系统与安全'],
        production: ['生产体检', '24 项 · 含 8 项选配'],
      };
}

interface PlanActions {
  onChoose: (value: PlanChoice) => void;
  onEdit: (target: EditorTarget) => void;
}

export function AuditPlans({
  drafts,
  releases,
  error,
  onChoose,
  onEdit,
  onPolicy,
  onRetry,
}: PlanActions & {
  drafts: { id: number; name: string }[];
  releases: AuditPlanRelease[];
  error: string;
  onPolicy: () => void;
  onRetry: () => void;
}) {
  const { language } = useI18n();
  const en = language === 'en';
  const info = presetInfo(en);
  const mine = releases.filter((r) => r.plan_id > 0);
  const orphaned = mine.filter((r) => !drafts.some((d) => d.id === r.plan_id));
  const useVersion = (r: AuditPlanRelease) => (
    <button className="btn btn-primary btn-sm" onClick={() => onChoose(r)}>
      {en ? 'Use' : '使用'} #{r.id}
    </button>
  );
  return (
    <div className="aw-plans">
      <h2>{en ? 'My plans' : '我的方案'}</h2>
      <section className="aw-box">
        {error ? (
          <p role="alert">
            {error}{' '}
            <button className="aw-link" onClick={onRetry}>
              {en ? 'Retry' : '重试'}
            </button>
          </p>
        ) : (
          !drafts.length &&
          !orphaned.length && (
            <p className="aw-tip">
              {en
                ? 'Customize a preset below to create your first plan.'
                : '从下方预设中选择“自定义”，创建你的第一个方案。'}
            </p>
          )
        )}
        {drafts.map((d) => {
          const versions = mine.filter((r) => r.plan_id === d.id);
          return (
            <div key={d.id} className="aw-item">
              <div className="aw-row">
                <div className="aw-grow">
                  <strong>{d.name}</strong>
                  <small>
                    {versions.length
                      ? en
                        ? 'Saved versions stay fixed when the draft changes.'
                        : '修改草稿不会改变已有版本。'
                      : en
                        ? 'Draft only'
                        : '仅有草稿，保存并使用后可运行'}
                  </small>
                </div>
                <button className="btn btn-secondary btn-sm" onClick={() => onEdit({ planId: d.id })}>
                  {en ? 'Edit draft' : '编辑草稿'}
                </button>
                {versions[0] && useVersion(versions[0])}
              </div>
              {versions.length > 1 && (
                <details>
                  <summary>{en ? 'Earlier versions' : '更早版本'}</summary>
                  {versions.slice(1).map((r) => (
                    <div className="aw-row" key={r.id}>
                      <span className="aw-grow">
                        {r.name} · #{r.id} · {r.digest.slice(0, 12)}
                      </span>
                      {useVersion(r)}
                    </div>
                  ))}
                </details>
              )}
            </div>
          );
        })}
        {orphaned.length > 0 && (
          <details>
            <summary>{en ? 'Versions without a draft' : '已删除草稿的保留版本'}</summary>
            {orphaned.map((r) => (
              <div key={r.id} className="aw-row">
                <strong className="aw-grow">{r.name}</strong>
                <button className="aw-link" onClick={() => onEdit({ releaseId: r.id })}>
                  {en ? 'Copy' : '另存副本'}
                </button>
                {useVersion(r)}
              </div>
            ))}
          </details>
        )}
      </section>
      <div className="aw-row">
        <h2>{en ? 'Presets' : '预设方案'}</h2>
        <button className="aw-link" onClick={onPolicy}>
          {en ? 'Default thresholds and exclusions' : '默认阈值与排除项'}
        </button>
      </div>
      <section className="aw-box">
        {presets.map((k) => (
          <div key={k} className="aw-row aw-item">
            <span className={'aw-symbol ' + k}>
              <AuditIcon name={k} size={21} />
            </span>
            <div className="aw-grow">
              <strong>{info[k][0]}</strong>
              <small>{info[k][1]}</small>
            </div>
            <button className="btn btn-secondary btn-sm" onClick={() => onEdit({ template: k })}>
              {en ? 'Customize' : '自定义'}
            </button>
            <button className="btn btn-primary btn-sm" onClick={() => onChoose(k)}>
              {en ? 'Use' : '使用'}
            </button>
          </div>
        ))}
      </section>
    </div>
  );
}

export function AuditStart({
  choice,
  onChoose,
  onEdit,
  onPlans,
  hosts,
  groups,
  scope,
  onScope,
  selected,
  onSelected,
  count,
  busy,
  onAction,
  latest,
  onReport,
  disabledCount,
}: PlanActions & {
  choice: PlanChoice;
  onPlans: () => void;
  hosts: Host[];
  groups: Group[];
  scope: SecurityAuditScope;
  onScope: (s: SecurityAuditScope) => void;
  selected: number[];
  onSelected: (ids: number[]) => void;
  count: number;
  busy: boolean;
  onAction: (action: 'run' | 'schedule') => void;
  latest?: SecurityAuditReportSummary;
  onReport: (r: SecurityAuditReportSummary) => void;
  disabledCount?: number;
}) {
  const { t, language } = useI18n();
  const en = language === 'en';
  const info = presetInfo(en);
  const [search, setSearch] = useState('');
  const preset = typeof choice === 'string';
  const enabled =
    preset && disabledCount !== undefined ? (choice === 'quick' ? 8 : 16) - disabledCount : undefined;
  const overLimit = count > MAX_SECURITY_AUDIT_HOSTS;
  const blocked = busy || !count || overLimit || enabled === 0;
  const rows =
    scope === 'groups'
      ? groups.map((g) => ({
          id: g.id,
          name: g.name,
          address: '',
          os: '',
          note: hosts.filter((h) => h.groups?.includes(g.id)).length + (en ? ' hosts' : ' 台'),
        }))
      : hosts.map((h) => ({
          id: h.id,
          name: h.name || h.ip,
          address: h.name ? h.ip : '',
          os: h.profile_os,
          note: groups
            .filter((g) => h.groups?.includes(g.id))
            .map((g) => g.name)
            .join(' · '),
        }));
  const visible = rows.filter((row) =>
    [row.name, row.address, row.os, row.note].join(' ').toLowerCase().includes(search.trim().toLowerCase()),
  );
  return (
    <>
      <div className="aw-row">
        <h2>
          <span>1</span>
          {en ? 'Choose a plan' : '选择体检方案'}
        </h2>
        <button className="aw-link" disabled={busy} onClick={onPlans}>
          {en ? 'My plans' : '我的方案'} <AuditIcon name="right" />
        </button>
      </div>
      <div className="aw-cards">
        {presets.map((k) => (
          <button
            key={k}
            className="aw-preset"
            aria-pressed={choice === k}
            onClick={() => onChoose(k)}
            disabled={busy}
          >
            <span className="aw-row">
              <span className={'aw-symbol ' + k}>
                <AuditIcon name={k} size={21} />
              </span>
              <span className="aw-pick">{choice === k && <AuditIcon name="check" size={14} />}</span>
            </span>
            <strong>
              {info[k][0]}
              {k === 'standard' && <span className="aw-tag">{en ? 'Recommended' : '推荐'}</span>}
            </strong>
            <small>{info[k][1]}</small>
          </button>
        ))}
      </div>
      {!preset && (
        <div className="aw-row aw-chosen">
          <strong className="aw-grow">
            {choice.name} · #{choice.id}
          </strong>
          <button className="aw-link" disabled={busy} onClick={() => onEdit({ releaseId: choice.id })}>
            {en ? 'Customize a copy' : '编辑副本'}
          </button>
        </div>
      )}
      <div className="aw-row">
        <small>
          <AuditIcon name="lock" size={14} />{' '}
          {choice === 'production'
            ? en
              ? 'Optional checks stay off until configured and enabled.'
              : '8 项业务检查默认关闭，配置并启用后才会采集。'
            : en
              ? 'Read-only checks leave host configuration unchanged.'
              : '只读检查，不修改主机配置。'}
        </small>
        {preset && (
          <button className="aw-link" disabled={busy} onClick={() => onEdit({ template: choice })}>
            {choice === 'production'
              ? en
                ? 'Configure checks'
                : '配置生产检查'
              : en
                ? 'View checks'
                : '查看检查项'}
            <AuditIcon name="right" />
          </button>
        )}
      </div>
      <section className="aw-box aw-target">
        <div className="aw-row">
          <h2>
            <span>2</span>
            {en ? 'Select target hosts' : '选择目标主机'}
          </h2>
          <div className="schedule-segmented">
            {(['hosts', 'groups', 'all'] as const).map((s, i) => (
              <button
                key={s}
                disabled={busy}
                aria-pressed={s === scope}
                className={'schedule-segmented-btn ' + (s === scope ? 'active' : '')}
                onClick={() => {
                  setSearch('');
                  onScope(s);
                }}
              >
                {(en ? ['Hosts', 'Groups', 'All hosts'] : ['指定主机', '按分组', '全部主机'])[i]}
              </button>
            ))}
          </div>
        </div>
        {scope === 'all' ? (
          <p className="aw-tip">
            {count
              ? en
                ? 'Includes every host in your inventory.'
                : '将检查资产列表中的全部主机。'
              : t('security.noHostsHint')}
          </p>
        ) : (
          <>
            {rows.length > 6 && (
              <input
                type="search"
                className="form-input"
                placeholder={en ? 'Search by name, IP or group' : '搜索名称、IP 或分组'}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            )}
            <div className="aw-hosts">
              {visible.length === 0 && (
                <p className="aw-tip">
                  {rows.length
                    ? en
                      ? 'No matches'
                      : '没有匹配项'
                    : t(scope === 'hosts' ? 'security.noHostsHint' : 'security.noGroupsHint')}
                </p>
              )}
              {visible.map((row) => (
                <label className="aw-host" key={row.id}>
                  <input
                    type="checkbox"
                    disabled={busy}
                    checked={selected.includes(row.id)}
                    onChange={(e) =>
                      onSelected(e.target.checked ? [...selected, row.id] : selected.filter((id) => id !== row.id))
                    }
                  />
                  <AuditIcon name="host" />
                  <b>{row.name}</b>
                  <span>{row.address}</span>
                  <small>{row.os}</small>
                  <small>{row.note}</small>
                </label>
              ))}
            </div>
          </>
        )}
        <div className="aw-row aw-footer">
          <span className={overLimit || enabled === 0 ? 'aw-error' : ''} aria-live="polite">
            {overLimit ? (
              t('security.errorHostLimit', { max: MAX_SECURITY_AUDIT_HOSTS })
            ) : enabled === 0 ? (
              en ? (
                'Enable at least one check first.'
              ) : (
                '请先启用至少一项检查。'
              )
            ) : !count ? (
              en ? (
                'Select at least one host'
              ) : (
                '请至少选择一台主机'
              )
            ) : (
              <>
                {en ? 'Selected ' : '已选 '}
                <b>{count}</b>
                {en ? ' hosts' : ' 台主机'}
                {enabled !== undefined &&
                  (en ? ' · ' + enabled + ' checks per host' : ' · 每台 ' + enabled + ' 项')}
              </>
            )}
          </span>
          <div className="aw-actions">
            <button className="btn btn-secondary" disabled={blocked} onClick={() => onAction('schedule')}>
              <AuditIcon name="clock" />
              {en ? 'Schedule' : '设为定时任务'}
            </button>
            <button className="btn btn-primary" disabled={blocked} onClick={() => onAction('run')}>
              <AuditIcon name="run" />
              {t('security.startAudit')}
            </button>
          </div>
        </div>
      </section>
      {latest && (
        <button className="aw-box aw-row aw-latest" onClick={() => onReport(latest)} disabled={busy}>
          <strong className="aw-score">{formatReportScore(latest)}</strong>
          <span className="aw-grow">
            <strong>{en ? 'Last audit' : '最近一次体检'}</strong>
            <small>
              {latest.playbook_name || t('security.sourceBuiltinBadge')} ·{' '}
              {new Date(latest.started_at).toLocaleString()}
            </small>
          </span>
          <span className="aw-high">
            {t('security.sev.high')} {latest.high_count}
          </span>
          <span className="aw-medium">
            {t('security.sev.medium')} {latest.medium_count}
          </span>
          <span className="aw-link">
            {t('security.viewReport')}
            <AuditIcon name="right" />
          </span>
        </button>
      )}
    </>
  );
}
