import React from 'react';
import type { AuditPlanRelease } from '../../services/api';
import './AuditPlanReleases.css';

export interface AuditReleasePanelProps {
  en: boolean;
  release?: AuditPlanRelease | null;
  missingId?: number;
  errorMessage?: string;
  hint?: string;
  loadingMessage?: string;
}

export function AuditReleasePanel({
  en,
  release,
  missingId,
  errorMessage,
  hint,
  loadingMessage,
}: AuditReleasePanelProps) {
  if (release) {
    return (
      <div className="audit-release-panel" role="status" data-release-id={release.id}>
        <div className="audit-release-head">
          <strong className="audit-release-name">{release.name}</strong>
          <span className="audit-release-id">#{release.id}</span>
          <span className="audit-release-id">
            {release.plan_id < 0 ? (en ? "Preset" : "预设") : en ? `plan #${release.plan_id}` : `方案 #${release.plan_id}`}
          </span>
        </div>
        <div className="audit-release-meta">
          <span>
            {en ? 'Fixed version ID' : '固定版本 ID'}: <strong>#{release.id}</strong>
          </span>
          <span>
            {en ? 'Digest' : '摘要'}: <code className="audit-release-digest">{release.digest}</code>
          </span>
        </div>
        {hint && <p className="audit-release-hint">{hint}</p>}
      </div>
    );
  }
  return (
    <div
      className={`audit-release-panel${errorMessage ? ' is-danger' : ''}`}
      role={errorMessage ? 'alert' : 'status'}
    >
      {loadingMessage && !errorMessage && <p className="audit-release-hint">{loadingMessage}</p>}
      {errorMessage && (
        <p className="audit-release-error">
          {errorMessage}
          {missingId && missingId > 0 ? ` (#${missingId})` : ''}
        </p>
      )}
    </div>
  );
}
