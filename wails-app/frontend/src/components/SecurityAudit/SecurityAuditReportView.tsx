import { useI18n } from '../../i18n';
import {
  filterFindings,
  formatReportScore,
  getFindingStatus,
  getHostCoverage,
  getHostScoreText,
  getReportGrade,
  getScoredHosts,
  isReportScoreUnavailable,
  type SecurityAuditReport,
  type SecurityAuditReportSummary,
  type SecurityFinding,
  type SecurityFindingFilter,
  type SecurityHostReport,
} from '../../services/security-audit-utils';
import type { TerminalHost } from '../../services/terminal';

function scoreRingColor(score: number): string {
  if (score >= 90) return '#16a34a';
  if (score >= 75) return '#2563eb';
  if (score >= 50) return '#d97706';
  return '#dc2626';
}

function AuditSourceBadge({ report }: { report: Pick<SecurityAuditReport, 'source_type' | 'playbook_name' | 'playbook_id' | 'release_id'> }) {
  const { t } = useI18n();
  if (report.source_type === 'audit_plan') {
    return <span className="badge badge-info">{t('security.sourceAuditPlan')}{report.release_id ? ' #' + report.release_id : ''}{report.playbook_name && ` · ${report.playbook_name}`}</span>;
  }
  if (report.source_type === 'playbook') {
    const title = report.playbook_name ? ` · ${report.playbook_name}` : report.playbook_id ? ` #${report.playbook_id}` : '';
    return <span className="badge badge-warning">{t('security.sourcePlaybookBadge')}{title}</span>;
  }
  return <span className="badge badge-secondary">{t('security.sourceBuiltinBadge')}</span>;
}

function AuditChanges({ report, hostId }: { report: SecurityAuditReport; hostId: number }) {
  const { language } = useI18n();
  const en = language === 'en';
  const comparison = report.comparison;
  if (!comparison) return null;
  const changes = (comparison.changes ?? []).filter(item => item.host_id === hostId);
  if (!changes.length) return null;
  const labels = en
    ? { new: 'New risk', persistent: 'Persistent', resolved: 'Confirmed resolved', incomplete: 'Incomplete', disabled: 'Not applicable', changed: 'Changed or removed' }
    : { new: '新增风险', persistent: '持续风险', resolved: '已确认解决', incomplete: '未完成', disabled: '不适用', changed: '口径变化或已移除' };
  return (
    <details className="audit-findings-comparison">
      <summary>{en ? 'Compared with report' : '对比报告'} #{comparison.previous_id} · {changes.length} {en ? 'checks' : '项'}</summary>
      <ul>
        {changes.map(item => (
          <li key={item.id}>
            <span className={'badge ' + (item.state === 'resolved' ? 'badge-success' : item.state === 'new' ? 'badge-danger' : 'badge-secondary')}>{labels[item.state]}</span>
            <code>{item.id}</code>
          </li>
        ))}
      </ul>
    </details>
  );
}

function GradeBadge({ grade }: { grade: string | null }) {
  const { t } = useI18n();
  switch (grade) {
    case 'excellent':
      return <span className="badge badge-success">{t('security.grade.excellent')}</span>;
    case 'good':
      return <span className="badge badge-info">{t('security.grade.good')}</span>;
    case 'warning':
      return <span className="badge badge-warning">{t('security.grade.warning')}</span>;
    case 'critical':
      return <span className="badge badge-danger">{t('security.grade.critical')}</span>;
    case 'unreachable':
      return <span className="badge badge-secondary">{t('security.grade.unreachable')}</span>;
    default:
      return <span className="badge badge-secondary">{t('security.grade.unscored')}</span>;
  }
}

function SeverityBadge({ severity }: { severity: string }) {
  const { t } = useI18n();
  switch (severity) {
    case 'high':
      return <span className="badge badge-danger">{t('security.sev.high')}</span>;
    case 'medium':
      return <span className="badge badge-warning">{t('security.sev.medium')}</span>;
    case 'low':
      return <span className="badge badge-info">{t('security.sev.low')}</span>;
    case 'pass':
      return <span className="badge badge-success">{t('security.sev.pass')}</span>;
    default:
      return <span className="badge badge-secondary">{t('security.sev.info')}</span>;
  }
}

function hasRisk(finding: SecurityFinding) {
  return ['high', 'medium', 'low'].includes(finding.severity);
}

function FindingStatusBadge({ finding }: { finding: SecurityFinding }) {
  const { t } = useI18n();
  const status = getFindingStatus(finding);
  if (status === 'incomplete') {
    return (
      <>
        {hasRisk(finding) && <SeverityBadge severity={finding.severity} />}
        <span className="badge badge-warning">{t('security.checkStatus.incomplete')}</span>
      </>
    );
  }
  if (status === 'disabled') {
    return <span className="badge badge-secondary">{t('security.checkStatus.disabled')}</span>;
  }
  return <SeverityBadge severity={finding.severity} />;
}

function HostDimensions({ host }: { host: SecurityHostReport }) {
  const { language } = useI18n();
  if (!host.score_version) return null;
  const en = language === 'en';
  return <>
    <span className="badge badge-secondary">{en ? 'Security' : '安全分'} {host.security_score ?? '—'}</span>
    <span className="badge badge-secondary">{en ? 'Health' : '健康分'} {host.health_score ?? '—'}</span>
  </>;
}

function HostCoverageBadge({ host }: { host: SecurityHostReport }) {
  const { t } = useI18n();
  if (host.status !== 'scanned') return null;
  const coverage = getHostCoverage(host);
  if (!coverage.known) return null;
  if (coverage.state === 'no_applicable') {
    return <span className="badge badge-secondary">{t('security.coverageNoApplicable')}</span>;
  }
  if (coverage.state === 'incomplete') {
    return (
      <span className="badge badge-warning">
        {t('security.checkCoverage', { completed: coverage.completed, applicable: coverage.applicable })}
        {' · '}
        {t('security.coverageIncomplete')}
      </span>
    );
  }
  return (
    <span className="badge badge-success">
      {t('security.checkCoverage', { completed: coverage.completed, applicable: coverage.applicable })}
    </span>
  );
}

export interface SecurityAuditReportViewProps {
  report: SecurityAuditReport;
  selectedHostId: number | null;
  findingFilter: SecurityFindingFilter;
  expandedEvidence: Record<string, boolean>;
  creatingTemplate: string;
  onSelectHost: (hostId: number) => void;
  onFindingFilterChange: (filter: SecurityFindingFilter) => void;
  onSetEvidenceOpen: (key: string, open: boolean) => void;
  onCreateRemediation: (templateId: string, hostId: number) => void;
  onOpenTerminal: (host: TerminalHost) => void;
}

export function SecurityAuditReportView({
  report,
  selectedHostId,
  findingFilter,
  expandedEvidence,
  creatingTemplate,
  onSelectHost,
  onFindingFilterChange,
  onSetEvidenceOpen,
  onCreateRemediation,
  onOpenTerminal,
}: SecurityAuditReportViewProps) {
  const { t, language } = useI18n();
  const scoreUnavailable = isReportScoreUnavailable(report);
  const scoredHosts = getScoredHosts(report);
  const reportGrade = getReportGrade(report);
  const scoreText = formatReportScore(report);
  const ringColor = scoreUnavailable ? '#94a3b8' : scoreRingColor(report.average_score);
  const dashValue = scoreUnavailable
    ? 0
    : (Math.max(0, Math.min(100, report.average_score)) / 100) * 326.7;

  const selectedHost: SecurityHostReport | null = report.hosts?.length
    ? report.hosts.find((h) => h.host_id === selectedHostId) ?? report.hosts[0]
    : null;
  const visibleFindings = selectedHost ? filterFindings(selectedHost.findings ?? [], findingFilter) : [];
  const selectedHostCoverage = selectedHost ? getHostCoverage(selectedHost) : null;
  const selectedHostGrade =
    selectedHost && selectedHost.status === 'scanned' && selectedHost.score_unavailable === true
      ? null
      : selectedHost?.grade ?? null;

  return (
    <>
      {/* 报告总览区 */}
      <div className="security-overview-grid">
        <div className="card security-score-card">
          <div className="security-score-ring-wrap">
            <svg width="124" height="124" viewBox="0 0 124 124">
              <circle cx="62" cy="62" r="52" fill="none" stroke="#e2e8f0" strokeWidth="10" />
              <circle
                cx="62"
                cy="62"
                r="52"
                fill="none"
                stroke={ringColor}
                strokeWidth="10"
                strokeLinecap="round"
                strokeDasharray={`${dashValue} 326.7`}
                transform="rotate(-90 62 62)"
              />
            </svg>
            <div className="security-score-ring-text">
              <span className={`security-score-number${scoreUnavailable ? ' unavailable' : ''}`}>
                {scoreText}
              </span>
              {!scoreUnavailable && <span className="security-score-unit">/ 100</span>}
            </div>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap', justifyContent: 'center' }}>
            <strong>{t('security.avgHealthScore')}</strong>
            <GradeBadge grade={reportGrade} />
          </div>
          <div style={{ fontSize: '12px', color: '#64748b' }}>
            {scoreUnavailable
              ? t('security.scoreUnavailableNote')
              : t('security.scoredHostsNote', { scored: scoredHosts, total: report.total_hosts })}
          </div>
          <div style={{ fontSize: '12px', color: '#64748b' }}>
            #{report.id} · {report.target_summary} · {report.duration_ms} ms
          </div>
          <div style={{ display: 'flex', justifyContent: 'center' }}>
            <AuditSourceBadge report={report} />
          </div>
          {report.source_type === 'audit_plan' && report.plan_sha256 && (
            <details className="security-plan-snapshot">
              <summary>{t('security.planSnapshot')}</summary>
              <div>#{report.playbook_id} · v{report.audit_protocol} · SHA-256</div>
              <code>{report.plan_sha256}</code>
              {report.release_digest && <div>{language === 'en' ? 'Published snapshot' : '发布快照'}<code>{report.release_digest}</code></div>}
              {Object.keys(report.plugin_digests ?? {}).sort().map(id => (
                <div key={id}>{id}<code>{report.plugin_digests?.[id]}</code></div>
              ))}
            </details>
          )}
        </div>

        <div className="card security-summary-card">
          <div className="security-stat-cards">
            <div className="security-stat-box high">
              <div className="security-stat-count" style={{ color: '#dc2626' }}>{report.high_count}</div>
              <div className="security-stat-label">{t('security.sev.high')}</div>
            </div>
            <div className="security-stat-box medium">
              <div className="security-stat-count" style={{ color: '#d97706' }}>{report.medium_count}</div>
              <div className="security-stat-label">{t('security.sev.medium')}</div>
            </div>
            <div className="security-stat-box low">
              <div className="security-stat-count" style={{ color: '#2563eb' }}>{report.low_count}</div>
              <div className="security-stat-label">{t('security.sev.low')}</div>
            </div>
            <div className="security-stat-box pass">
              <div className="security-stat-count" style={{ color: '#16a34a' }}>{report.pass_count}</div>
              <div className="security-stat-label">{t('security.sev.pass')}</div>
            </div>
          </div>

          <div style={{ fontSize: '12.5px', color: '#475569' }}>
            {t('security.hostCoverage', {
              scanned: report.scanned_hosts,
              total: report.total_hosts,
            })}
            {report.unreachable_hosts > 0 &&
              ` · ${t('security.unreachableCount', { count: report.unreachable_hosts })}`}
            {` · ${new Date(report.started_at).toLocaleString()}`}
          </div>

          {report.top_risks?.length > 0 && (
            <div>
              <div style={{ fontSize: '12.5px', fontWeight: 600, marginBottom: '6px', color: '#0f172a' }}>
                {t('security.topRisksTitle')}
              </div>
              <ul className="security-top-risks">
                {report.top_risks.map((risk, idx) => (
                  <li key={idx}>{risk}</li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </div>

      {/* 主机列表与风险明细 */}
      <div className="security-workspace-split">
        <div className="card security-host-list">
          <div style={{ fontSize: '12.5px', fontWeight: 700, color: '#334155', padding: '2px 4px' }}>
            {t('security.hostsListTitle')} ({report.hosts.length})
          </div>
          {report.hosts.map((h) => {
            const isActive = selectedHost?.host_id === h.host_id;
            const hostScoreUnavailable = h.status === 'scanned' && h.score_unavailable === true;
            const dotClass =
              h.status !== 'scanned' || h.high_count > 0
                ? 'high'
                : h.medium_count > 0 || hostScoreUnavailable
                  ? 'medium'
                  : 'ok';
            const scoreText = getHostScoreText(h);
            const coverage = getHostCoverage(h);
            return (
              <div
                key={h.host_id}
                role="button"
                tabIndex={0}
                className={`security-host-item ${isActive ? 'active' : ''}`}
                onClick={() => onSelectHost(h.host_id)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    onSelectHost(h.host_id);
                  }
                }}
              >
                <div className="security-host-item-top">
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                    <span className={`security-host-dot ${dotClass}`} />
                    <strong style={{ fontSize: '13px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {h.name || h.ip}
                    </strong>
                  </div>
                  <span
                    style={{
                      fontSize: '13px',
                      fontWeight: 700,
                      color:
                        scoreText === null
                          ? '#dc2626'
                          : scoreText === '—'
                            ? '#64748b'
                            : scoreRingColor(h.score),
                    }}
                  >
                    {scoreText === null ? t('security.grade.unreachable') : scoreText}
                  </span>
                </div>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '6px', fontSize: '11.5px', color: '#64748b' }}>
                  <span>{h.user ? `${h.user}@` : ''}{h.ip}:{h.port || 22}</span>
                  <button
                    type="button"
                    className="btn btn-secondary btn-sm"
                    style={{ padding: '2px 8px', fontSize: '11px' }}
                    onClick={(e) => {
                      e.stopPropagation();
                      onOpenTerminal({ id: h.host_id, name: h.name || h.ip, ip: h.ip, port: h.port || 22, user: h.user });
                    }}
                  >
                    {t('security.openTerminal')}
                  </button>
                </div>
                {h.status === 'scanned' && coverage.known && (
                  <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap' }}>
                    <HostCoverageBadge host={h} />
                  </div>
                )}
              </div>
            );
          })}
        </div>

        <div className="card security-findings-panel">
          {selectedHost && (
            <>
              <div className="security-host-detail-header">
                <div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                    <h2 style={{ margin: 0, fontSize: '17px' }}>
                      {selectedHost.name ? `${selectedHost.name} (${selectedHost.ip})` : selectedHost.ip}
                    </h2>
                    <GradeBadge grade={selectedHostGrade} />
                    <HostDimensions host={selectedHost} />
                    <HostCoverageBadge host={selectedHost} />
                  </div>
                  <div style={{ fontSize: '12.5px', color: '#64748b', marginTop: '4px' }}>
                    {selectedHost.user}@{selectedHost.ip}:{selectedHost.port || 22}
                    {selectedHost.hostname ? ` · ${selectedHost.hostname}` : ''}
                    {selectedHost.os ? ` · ${selectedHost.os}` : ''}
                  </div>
                </div>

                <div className="schedule-segmented">
                  {(
                    [
                      { key: 'all', label: t('security.filterAll') },
                      { key: 'risks', label: t('security.filterRisks') },
                      { key: 'high', label: t('security.sev.high') },
                      { key: 'medium', label: t('security.sev.medium') },
                    ] as const
                  ).map((item) => (
                    <button
                      key={item.key}
                      type="button"
                      className={`schedule-segmented-btn ${findingFilter === item.key ? 'active' : ''}`}
                      onClick={() => onFindingFilterChange(item.key)}
                    >
                      {item.label}
                    </button>
                  ))}
                </div>
              </div>

              <AuditChanges report={report} hostId={selectedHost.host_id} />
              {selectedHost.error && (
                <div className="security-finding-card sev-high" style={{ background: '#fef2f2' }}>
                  <strong>{t('security.hostErrorTitle')}</strong>
                  <div style={{ fontSize: '13px', color: '#991b1b' }}>{selectedHost.error}</div>
                </div>
              )}

              {selectedHost.status === 'scanned' && visibleFindings.length === 0 && (
                <div className="empty-state" style={{ padding: '36px 16px' }}>
                  <div className="empty-title">
                    {findingFilter === 'all' && selectedHostCoverage?.state === 'no_applicable'
                      ? t('security.coverageNoApplicable')
                      : t('security.noMatchingFindings')}
                  </div>
                </div>
              )}

              {visibleFindings.map((finding) => {
                const status = getFindingStatus(finding);
                const evKey = `${selectedHost.host_id}:${finding.id}`;
                const evOpen =
                  expandedEvidence[evKey] ??
                  (status !== 'disabled' && (finding.severity === 'high' || finding.severity === 'medium'));
                const busyKey = `${finding.remediation_template}:${selectedHost.host_id}`;
                const cardSeverityClass =
                  status === 'incomplete' && !hasRisk(finding)
                    ? 'sev-incomplete'
                    : status === 'disabled'
                      ? 'sev-disabled'
                      : `sev-${finding.severity}`;
                return (
                  <div key={finding.id} className={`security-finding-card ${cardSeverityClass}`}>
                    <div className="security-finding-head">
                      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                        <FindingStatusBadge finding={finding} />
                        {finding.dimension && <span className="badge badge-secondary">
                          {finding.dimension === 'health' ? (language === 'en' ? 'Health' : '健康') : (language === 'en' ? 'Security' : '安全')}
                        </span>}
                        <strong style={{ fontSize: '14px', color: '#0f172a' }}>
                          {finding.title_key ? t(finding.title_key) : finding.title}
                        </strong>
                      </div>
                      {finding.evidence && (
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          onClick={() => onSetEvidenceOpen(evKey, !evOpen)}
                        >
                          {evOpen ? t('security.hideEvidence') : t('security.showEvidence')}
                        </button>
                      )}
                    </div>

                    <div style={{ fontSize: '13.5px', color: '#1e293b' }}>{finding.summary}</div>

                    {finding.recommendation && (
                      <div style={{ fontSize: '12.5px', color: '#475569' }}>
                        <strong>{t('security.recommendationLabel')}：</strong>
                        {finding.recommendation}
                      </div>
                    )}

                    {evOpen && finding.evidence && (
                      <pre className="security-finding-evidence">{finding.evidence}</pre>
                    )}

                    {finding.remediation_template && (
                      <div className="security-remediation-row">
                        <button
                          type="button"
                          className="btn btn-primary btn-sm"
                          disabled={Boolean(creatingTemplate)}
                          onClick={() => onCreateRemediation(finding.remediation_template!, selectedHost.host_id)}
                        >
                          {creatingTemplate === busyKey ? t('common.loading') : t('security.generateRemediationBtn')}
                        </button>
                        <span className="security-remediation-hint">{t('security.remediationDryRunHint')}</span>
                      </div>
                    )}
                  </div>
                );
              })}
            </>
          )}
        </div>
      </div>
    </>
  );
}

export interface SecurityAuditHistoryTableProps {
  reports: SecurityAuditReportSummary[];
  onOpenReport: (report: SecurityAuditReportSummary) => void;
  onExportHtml: (reportId: number) => void;
  onDeleteReport: (report: SecurityAuditReportSummary) => void;
}

export function SecurityAuditHistoryTable({
  reports,
  onOpenReport,
  onExportHtml,
  onDeleteReport,
}: SecurityAuditHistoryTableProps) {
  const { t } = useI18n();
  return (
    <div className="card" style={{ padding: 0, overflow: 'hidden' }}>
      {reports.length === 0 ? (
        <div className="empty-state" style={{ padding: '56px 20px' }}>
          <div className="empty-icon">🛡️</div>
          <div className="empty-title">{t('security.emptyHistory')}</div>
          <div className="empty-description">{t('security.emptyHistoryDesc')}</div>
        </div>
      ) : (
        <div className="table-container" style={{ margin: 0, border: 'none', borderRadius: 0 }}>
          <table className="table">
            <thead>
              <tr>
                <th style={{ paddingLeft: '20px' }}>{t('security.colTime')}</th>
                <th>{t('security.colSource')}</th>
                <th>{t('security.colTarget')}</th>
                <th>{t('security.colScore')}</th>
                <th>{t('security.colRisks')}</th>
                <th style={{ textAlign: 'right', paddingRight: '20px' }}>{t('schedules.colActions')}</th>
              </tr>
            </thead>
            <tbody>
              {reports.map((item) => {
                const scoreUnavailable = isReportScoreUnavailable(item);
                const scoredHosts = getScoredHosts(item);
                return (
                  <tr key={item.id}>
                    <td style={{ paddingLeft: '20px', fontSize: '12.5px', color: '#334155' }}>
                      <div>{new Date(item.started_at).toLocaleString()}</div>
                      <div style={{ fontSize: '11.5px', color: '#64748b' }}>#{item.id} · {item.duration_ms} ms</div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap' }}>
                        {item.trigger_source === 'schedule' ? (
                          <span className="badge badge-info">
                            {t('security.sourceSchedule')}{item.scheduled_task_name ? ` · ${item.scheduled_task_name}` : ''}
                          </span>
                        ) : (
                          <span className="badge badge-secondary">{t('security.sourceManual')}</span>
                        )}
                        <AuditSourceBadge report={item} />
                      </div>
                    </td>
                    <td style={{ fontSize: '12.5px', color: '#334155' }}>
                      <div>{item.target_summary}</div>
                      <div style={{ fontSize: '11.5px', color: '#64748b' }}>
                        {t('security.hostCoverage', { scanned: item.scanned_hosts, total: item.total_hosts })}
                      </div>
                    </td>
                    <td>
                      <strong
                        style={{
                          color: scoreUnavailable ? '#64748b' : scoreRingColor(item.average_score),
                          fontSize: '15px',
                        }}
                      >
                        {formatReportScore(item)}
                      </strong>
                      <div style={{ fontSize: '11px', color: '#64748b', marginTop: '2px' }}>
                        {scoreUnavailable
                          ? t('security.grade.unscored')
                          : t('security.scoredHostsCompact', { scored: scoredHosts, total: item.total_hosts })}
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', gap: '4px', flexWrap: 'wrap' }}>
                        {item.high_count > 0 && <span className="badge badge-danger">{t('security.sev.high')} {item.high_count}</span>}
                        {item.medium_count > 0 && <span className="badge badge-warning">{t('security.sev.medium')} {item.medium_count}</span>}
                        {item.low_count > 0 && <span className="badge badge-info">{t('security.sev.low')} {item.low_count}</span>}
                        {item.high_count === 0 && item.medium_count === 0 && item.low_count === 0 && (
                          <span className="badge badge-success">{t('security.sev.pass')}</span>
                        )}
                      </div>
                    </td>
                    <td style={{ textAlign: 'right', paddingRight: '20px' }}>
                      <div style={{ display: 'inline-flex', gap: '6px' }}>
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          onClick={() => onOpenReport(item)}
                        >
                          {t('security.viewReport')}
                        </button>
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          onClick={() => onExportHtml(item.id)}
                        >
                          HTML
                        </button>
                        <button
                          type="button"
                          className="btn btn-danger btn-sm"
                          onClick={() => onDeleteReport(item)}
                        >
                          {t('common.delete')}
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
