import { useI18n } from '../../i18n';
import type { SecurityAuditProgress } from '../../services/api';

export type AuditRunPhase =
  | 'preparing_plan'
  | 'checking_keys'
  | 'trusting_keys'
  | 'running';

export interface AuditRunProgressState {
  determinate: boolean;
  scanned: number;
  total: number;
  percent: number | null;
  currentHost: string;
}

/**
 * 将已用毫秒数格式化为 m:ss 或 h:mm:ss，避免数字跳动。
 */
export function formatElapsedTime(elapsedMs: number): string {
  const totalSeconds = Math.max(0, Math.floor(elapsedMs / 1000));
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  if (hours > 0) {
    return `${hours}:${pad(minutes)}:${pad(seconds)}`;
  }
  return `${minutes}:${pad(seconds)}`;
}

/**
 * 仅在后端返回真实已完成主机数（scanned_hosts > 0 且 total_hosts > 0）时返回确定百分比，
 * 其余情况一律返回不确定态，避免虚构百分比。
 */
export function getAuditProgressState(
  progress: SecurityAuditProgress | null | undefined,
): AuditRunProgressState {
  if (!progress || typeof progress.total_hosts !== 'number' || progress.total_hosts <= 0) {
    return {
      determinate: false,
      scanned: 0,
      total: 0,
      percent: null,
      currentHost: '',
    };
  }
  const total = progress.total_hosts;
  const scanned = Math.max(0, Math.min(total, Number(progress.scanned_hosts) || 0));
  const currentHost = typeof progress.current_host === 'string' ? progress.current_host : '';
  if (scanned <= 0) {
    return {
      determinate: false,
      scanned: 0,
      total,
      percent: null,
      currentHost,
    };
  }
  return {
    determinate: true,
    scanned,
    total,
    percent: Math.round((scanned / total) * 100),
    currentHost,
  };
}

export interface AuditRunStatusProps {
  phase: AuditRunPhase | null;
  planName?: string;
  hostCount?: number;
  elapsedMs?: number;
  progress?: SecurityAuditProgress | null;
  error?: string;
  onDismissError?: () => void;
}

export function AuditRunStatus({
  phase,
  planName,
  hostCount,
  elapsedMs = 0,
  progress = null,
  error = '',
  onDismissError,
}: AuditRunStatusProps) {
  const { language } = useI18n();
  const en = language === 'en';

  if (phase) {
    const title = (() => {
      switch (phase) {
        case 'preparing_plan':
          return en ? 'Preparing audit plan…' : '正在准备体检方案…';
        case 'checking_keys':
          return en ? 'Checking SSH host keys…' : '正在检查 SSH 主机密钥…';
        case 'trusting_keys':
          return en ? 'Saving trusted SSH host keys…' : '正在保存 SSH 主机密钥信任…';
        case 'running':
          return en ? 'Running security audit…' : '正在执行安全体检…';
      }
    })();

    const hint = (() => {
      switch (phase) {
        case 'preparing_plan':
          return en
            ? 'Freezing the selected plan version and validating target hosts.'
            : '正在锁定所选方案版本并校验目标主机范围。';
        case 'checking_keys':
          return en
            ? 'Verifying SSH host key fingerprints before starting read-only checks.'
            : '正在核验目标主机的 SSH 公钥指纹，完成后开始只读检查。';
        case 'trusting_keys':
          return en
            ? 'Recording selected SSH host keys before launching the audit.'
            : '正在记录已勾选的 SSH 主机公钥，随后启动体检。';
        case 'running':
          return en
            ? 'Keep this page open. The report will appear automatically once all checks finish.'
            : '请保持当前页面，全部检查完成后将自动展示本次报告。';
      }
    })();

    const progressState = getAuditProgressState(progress);
    const metaParts: string[] = [];
    if (planName) metaParts.push(planName);
    if (typeof hostCount === 'number' && hostCount > 0) {
      metaParts.push(en ? `${hostCount} hosts` : `${hostCount} 台主机`);
    }

    const progressText = progressState.determinate
      ? progressState.currentHost
        ? en
          ? `Scanned ${progressState.scanned} / ${progressState.total} hosts (latest: ${progressState.currentHost})`
          : `已完成 ${progressState.scanned} / ${progressState.total} 台（最近：${progressState.currentHost}）`
        : en
          ? `Scanned ${progressState.scanned} / ${progressState.total} hosts`
          : `已完成 ${progressState.scanned} / ${progressState.total} 台`
      : en
        ? 'Waiting for the first host result…'
        : '等待首台主机返回结果…';

    return (
      <section
        className={`security-run-status phase-${phase}`}
        role="status"
        aria-live="polite"
        aria-atomic="true"
        aria-busy="true"
      >
        <div className="security-run-status-head">
          <div className="security-run-status-main">
            <span className="security-run-spinner" aria-hidden="true" />
            <div className="security-run-status-text">
              <strong className="security-run-status-title">{title}</strong>
              {metaParts.length > 0 && (
                <span className="security-run-status-meta">{metaParts.join(' · ')}</span>
              )}
            </div>
          </div>
          <span
            className="security-run-elapsed"
            aria-label={en ? 'Elapsed time' : '已用时间'}
          >
            {en ? 'Elapsed ' : '已用 '}
            <time>{formatElapsedTime(elapsedMs)}</time>
          </span>
        </div>

        <p className="security-run-status-hint">{hint}</p>

        {phase === 'running' && (
          <div className="security-progress-block">
            <div className="security-progress-head">
              <span>{progressText}</span>
              {progressState.determinate && progressState.percent !== null && (
                <strong>{progressState.percent}%</strong>
              )}
            </div>
            <div
              className="security-progress-track"
              role="progressbar"
              aria-label={en ? 'Security audit progress' : '安全体检进度'}
              aria-valuemin={0}
              aria-valuemax={progressState.determinate ? progressState.total : undefined}
              aria-valuenow={progressState.determinate ? progressState.scanned : undefined}
              aria-valuetext={progressText}
            >
              <div
                className={
                  progressState.determinate
                    ? 'security-progress-fill'
                    : 'security-progress-fill indeterminate'
                }
                style={
                  progressState.determinate && progressState.percent !== null
                    ? { width: `${progressState.percent}%` }
                    : undefined
                }
              />
            </div>
          </div>
        )}
      </section>
    );
  }

  if (error) {
    return (
      <section className="security-run-status security-run-status-error" role="alert">
        <div className="security-run-status-head">
          <div className="security-run-status-text">
            <strong className="security-run-status-title">
              {en ? 'Audit could not complete' : '安全体检未能完成'}
            </strong>
            <span className="security-run-status-meta">{error}</span>
          </div>
          {onDismissError && (
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={onDismissError}
            >
              {en ? 'Dismiss' : '关闭'}
            </button>
          )}
        </div>
      </section>
    );
  }

  return null;
}
