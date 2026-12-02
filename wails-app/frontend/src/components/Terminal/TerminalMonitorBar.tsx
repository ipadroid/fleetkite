import { useEffect, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type TerminalHostMetrics } from '../../services/api';
import { formatMetricBytes, formatMetricRate, formatUptimeShort, metricSeverity } from '../../services/terminal-tier2';

export function TerminalMonitorBar({ visible, enabled, connected, token }: {
  visible: boolean;
  enabled: boolean;
  connected: boolean;
  token?: string;
}) {
  const { t } = useI18n();
  const [data, setData] = useState<TerminalHostMetrics>();
  const [error, setError] = useState('');

  useEffect(() => {
    setData(undefined);
    setError('');
    if (!visible || !enabled || !connected || !token) return;

    let alive = true;
    let stopped = false;
    let timer: number | undefined;

    const poll = async () => {
      if (!alive || stopped) return;
      try {
        const next = await api.terminal.sampleHostMetrics(token);
        if (!alive) return;
        setData(next);
        setError('');
        if (!next.supported) {
          stopped = true;
          return;
        }
      } catch (failure) {
        if (!alive) return;
        setError(String(failure));
      }
      if (alive && !stopped) {
        timer = window.setTimeout(() => void poll(), 5000);
      }
    };

    void poll();
    return () => {
      alive = false;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [visible, enabled, connected, token]);

  if (!enabled || !connected || !token) return null;

  if (data && !data.supported) {
    return <div className="terminal-monitor-bar is-muted" role="status">
      <span>{t('terminal.monitor.unsupported')}</span>
    </div>;
  }

  if (!data) {
    return <div className="terminal-monitor-bar is-muted" role="status">
      <span>{error ? t('terminal.monitor.error') : t('terminal.monitor.sampling')}</span>
    </div>;
  }

  const cpuLevel = metricSeverity(data.cpu_percent);
  const memLevel = metricSeverity(data.mem_percent);
  const diskLevel = metricSeverity(data.disk_percent);

  return <div className="terminal-monitor-bar" aria-label={t('terminal.monitor.title')}>
    <span className={`terminal-monitor-pill is-${cpuLevel}`} title={`CPU ${data.cpu_percent.toFixed(1)}%`}>
      <b>CPU</b> {data.cpu_percent.toFixed(1)}%
    </span>
    <span className={`terminal-monitor-pill is-${memLevel}`}
      title={`${formatMetricBytes(data.mem_used_bytes)} / ${formatMetricBytes(data.mem_total_bytes)}`}>
      <b>MEM</b> {data.mem_percent.toFixed(0)}% <small>{formatMetricBytes(data.mem_used_bytes)}/{formatMetricBytes(data.mem_total_bytes)}</small>
    </span>
    <span className="terminal-monitor-pill" title={t('terminal.monitor.load')}>
      <b>LOAD</b> {data.load1 || '—'} {data.load5 || ''} {data.load15 || ''}
    </span>
    <span className={`terminal-monitor-pill is-${diskLevel}`}
      title={`/ ${formatMetricBytes(data.disk_used_bytes)} / ${formatMetricBytes(data.disk_total_bytes)}`}>
      <b>DISK /</b> {data.disk_percent.toFixed(0)}%
    </span>
    <span className="terminal-monitor-pill" title={t('terminal.monitor.network')}>
      <b>NET</b> ↓{formatMetricRate(data.net_rx_bps)} ↑{formatMetricRate(data.net_tx_bps)}
    </span>
    {data.uptime_sec > 0 && <span className="terminal-monitor-pill is-subtle" title={t('terminal.monitor.uptime')}>
      <b>UP</b> {formatUptimeShort(data.uptime_sec)}
    </span>}
  </div>;
}
