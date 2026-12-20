import { useEffect, useId, useRef } from 'react';
import { checkMessage } from '../services/checkMessage';
import type { ProjectCheckReport } from '../services/pluginImpact';
import {
  entryBlockReason,
  reviewEntries,
  reviewReport,
  severityKey,
} from './pluginImpactReview';
import type { ImpactEntry, ImpactProject } from './pluginImpactReview';

function severityLabel(severity: string, zh: boolean): string {
  switch (severityKey(severity)) {
    case 'error': return zh ? '错误' : 'Error';
    case 'warning': return zh ? '警告' : 'Warning';
    case 'deferred': return zh ? '暂缓' : 'Deferred';
    default: return severity;
  }
}

function severityClass(severity: string): string {
  const key = severityKey(severity);
  return /^[a-z]+$/.test(key) ? key : 'other';
}

export function PluginImpactDialog({
  zh, mode, name, version, digest, projects, entries, loading, busy, acknowledged,
  onAcknowledge, onConfirm, onClose,
}: {
  zh: boolean;
  mode: 'switch' | 'upgrade';
  name: string;
  version: string;
  digest: string;
  projects: ImpactProject[];
  entries: ImpactEntry[];
  loading: boolean;
  busy: boolean;
  acknowledged: boolean;
  onAcknowledge: (checked: boolean) => void;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId();
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);
  const singleEntry = entries.length === 1 ? entries[0] : undefined;
  const singleReview = singleEntry?.report ? reviewReport(singleEntry.report, acknowledged) : undefined;
  const batchReview = reviewEntries(entries, acknowledged);
  const requiresAcknowledgement = !loading && (mode === 'switch'
    ? !!singleReview && !singleReview.blocked && singleReview.requiresAcknowledgement
    : batchReview.requiresAcknowledgement);
  const canConfirm = !loading && !busy && (mode === 'switch'
    ? !!singleReview?.canConfirm
    : batchReview.canApply);
  const eligibleCount = mode === 'switch' ? entries.length : batchReview.eligibleIds.length;
  const projectName = projects[0]?.name ?? '';
  const heading = zh ? (mode === 'switch' ? '切换版本' : '升级项目')
    : (mode === 'switch' ? 'Switch version' : 'Upgrade projects');
  const confirmLabel = mode === 'switch'
    ? (zh ? '切换版本' : 'Switch version')
    : loading ? (zh ? '升级所选项目' : 'Upgrade selected')
      : zh ? `升级所选项目（${eligibleCount}）` : `Upgrade selected (${eligibleCount})`;

  function reportSection(entry: ImpactEntry) {
    const report: ProjectCheckReport | undefined = entry.report;
    const reason = entryBlockReason(entry);
    return <section className="plugin-impact-report" key={entry.project.id}>
      <div className="plugin-impact-heading">
        <h3>{entry.project.name}</h3>
        <code>{entry.project.version} · {entry.project.digest.slice(0, 12)} → {version} · {digest.slice(0, 12)}</code>
      </div>
      {entry.error && <p className="plugin-error" role="alert">
        {zh ? `无法读取检查报告：${entry.error}` : `Could not read the check report: ${entry.error}`}
      </p>}
      {!report && !entry.error && <p className="plugin-error" role="alert">
        {zh ? '缺少检查报告，已阻止此项目升级。' : 'The check report is missing; this project is blocked from upgrading.'}
      </p>}
      {report && <>
        <div className="plugin-impact-summary">
          <span className="plugin-impact-count">{zh ? `受影响任务：${report.checked}` : `Affected tasks: ${report.checked}`}</span>
          <span className={'plugin-state' + (report.approved ? ' plugin-state-approved' : '')}>
            {report.approved ? (zh ? '已授权' : 'Approved') : (zh ? '未授权' : 'Approval needed')}
          </span>
        </div>
        <div className="plugin-impact-field">
          <h4>{zh ? '权限增量' : 'Added permissions'}</h4>
          {report.addedPermissions.length ? <ul className="plugin-permissions">
            {report.addedPermissions.map(permission => <li key={permission}><code>{permission}</code></li>)}
          </ul> : <p>{zh ? '无新增权限。' : 'No new permissions.'}</p>}
        </div>
        <div className="plugin-impact-field">
          <h4>{zh ? '检查问题' : 'Check issues'}</h4>
          {report.issues.length ? <ul className="plugin-impact-issues">
            {report.issues.map((issue, index) => <li key={issue.location + '|' + issue.severity + '|' + index}>
              <span className={'plugin-impact-severity plugin-impact-severity-' + severityClass(issue.severity)}>
                {severityLabel(issue.severity, zh)}
              </span>
              <code>{issue.location}</code>
              <span>{checkMessage(issue.message, zh)}</span>
            </li>)}
          </ul> : <p>{zh ? '未发现检查问题。' : 'No issues found.'}</p>}
        </div>
        {!report.approved && <p className="plugin-impact-warning">
          {zh ? '目标版本尚未授权：可以先锁定版本，但授权前项目无法运行。'
            : 'The target version is not approved. You can pin the version now, but projects cannot run it until it is approved.'}
        </p>}
        {reason === 'error-issues' && <p className="plugin-error" role="alert">
          {zh ? '存在错误级（error）问题，已阻止此项目升级。请修复后再试。'
            : 'Error-level issues block this project from upgrading. Fix them and try again.'}
        </p>}
      </>}
    </section>;
  }

  return <dialog ref={dialog} className="modal inventory-dialog plugin-approval-dialog plugin-impact-dialog"
    aria-labelledby={title} onClose={onClose} onCancel={event => { if (busy) event.preventDefault(); }}>
    <header className="modal-header"><h2 id={title}>{heading}</h2></header>
    <div className="plugin-approval-body">
      <strong>{name} · {version}</strong>
      <code className="plugin-approval-digest">{digest}</code>
      <p>{mode === 'switch'
        ? (zh
          ? `将「${projectName}」中的 ${name} 从 ${projects[0]?.version ?? ''}（${(projects[0]?.digest ?? '').slice(0, 12)}）切换到 ${version}（${digest.slice(0, 12)}）。请先确认以下变更影响检查结果。`
          : `Switch ${name} in “${projectName}” from ${projects[0]?.version ?? ''} (${(projects[0]?.digest ?? '').slice(0, 12)}) to ${version} (${digest.slice(0, 12)}). Review the change impact checks below first.`)
        : (zh
          ? '以下是所选项目的变更影响检查结果。存在错误级问题的项目会被阻止升级。'
          : 'Review the change impact checks for the selected projects. Projects with error-level issues are blocked from upgrading.')}
      </p>
      {loading ? <div className="plugin-impact-loading" role="status">
        <p>{zh ? '正在读取变更影响报告…' : 'Reading change impact reports…'}</p>
        {mode === 'upgrade' && <ul className="plugin-project-list">
          {projects.map(project => <li key={project.id}>
            <span>{project.name}</span>
            <code>{project.version} · {project.digest.slice(0, 8)} → {version}</code>
          </li>)}
        </ul>}
      </div> : <div className="plugin-impact-reports">
        {entries.map(reportSection)}
      </div>}
      {requiresAcknowledgement && <label className="plugin-upgrade-option plugin-impact-ack">
        <input type="checkbox" checked={acknowledged} disabled={busy}
          onChange={event => onAcknowledge(event.target.checked)} />
        <span>{zh ? '我已阅读并确认上述警告、暂缓项和未授权提示。'
          : 'I have reviewed the warnings, deferred checks, and approval notices above.'}</span>
      </label>}
    </div>
    <footer className="plugin-approval-footer">
      <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
        {zh ? '取消' : 'Cancel'}
      </button>
      <button type="button" className="btn btn-primary" disabled={!canConfirm} onClick={onConfirm}>
        {confirmLabel}
      </button>
    </footer>
  </dialog>;
}
