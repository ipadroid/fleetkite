import React, { useEffect, useRef, useState } from 'react';
import { LogLine } from '../../services/events';
import { useI18n } from '../../i18n';
import { ExecutionPagination } from './ExecutionPagination';

const logPageSize = 250;

export interface TerminalLogProps {
  logs: LogLine[];
  rawText?: string;
  autoScroll?: boolean;
  maxHeight?: string;
  className?: string;
}

export const TerminalLog: React.FC<TerminalLogProps> = ({
  logs,
  rawText,
  autoScroll: initialAutoScroll = true,
  maxHeight = '450px',
  className = '',
}) => {
  const { t } = useI18n();
  const [autoScroll, setAutoScroll] = useState(initialAutoScroll);
  const [searchFilter, setSearchFilter] = useState('');
  const [copied, setCopied] = useState(false);
  const [requestedPage, setRequestedPage] = useState<number>();
  const containerRef = useRef<HTMLDivElement>(null);

  const lines = React.useMemo<LogLine[]>(() => {
    if (logs.length) return logs;
    if (!rawText) return [];
    return rawText.split(/\r?\n/).map((raw, index) => ({ id: `raw-${index}`, raw, type: 'info', timestamp: '' }));
  }, [logs, rawText]);
  const search = React.useDeferredValue(searchFilter);
  const displayLines = React.useMemo(() => {
    const query = search.trim().toLowerCase();
    return query ? lines.filter(line => line.raw.toLowerCase().includes(query)) : lines;
  }, [lines, search]);
  const pageCount = Math.max(1, Math.ceil(displayLines.length / logPageSize));
  const lastPage = pageCount - 1;
  const page = autoScroll ? lastPage : Math.min(requestedPage ?? lastPage, lastPage);
  const pageLines = autoScroll
    ? displayLines.slice(-logPageSize)
    : displayLines.slice(page * logPageSize, (page + 1) * logPageSize);

  useEffect(() => {
    const viewport = containerRef.current;
    if (viewport) viewport.scrollTop = 0;
  }, [page, search]);

  useEffect(() => {
    const viewport = containerRef.current;
    if (autoScroll && viewport) viewport.scrollTop = viewport.scrollHeight;
  }, [displayLines.length, autoScroll, page, search]);

  const handleCopyAll = () => {
    const fullText = displayLines.map((l) => (l.timestamp ? `[${l.timestamp}] ${l.raw}` : l.raw)).join('\n');
    if (navigator.clipboard) {
      navigator.clipboard.writeText(fullText);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };

  const getLineColor = (type: LogLine['type'], raw: string) => {
    if (type === 'success' || /\[ok\]/i.test(raw)) return '#4ade80';
    if (type === 'warning' || /\[changed\]/i.test(raw)) return '#fbbf24';
    if (type === 'error' || /\[failed\]|\b(?:error|ERR)\b|failed:/i.test(raw)) return '#f87171';
    if (type === 'system' || raw.startsWith('PLAY ') || raw.startsWith('TASK ')) return '#38bdf8';
    return '#cbd5e1';
  };

  return (
    <div
      className={`terminal-log-container ${className}`}
      style={{
        display: 'flex',
        flexDirection: 'column',
        borderRadius: '8px',
        overflow: 'hidden',
        background: '#0f172a',
        border: '1px solid #334155',
        boxShadow: '0 4px 6px -1px rgba(0, 0, 0, 0.2)',
        fontFamily: "'JetBrains Mono', Menlo, Monaco, Consolas, monospace",
      }}
    >
      {/* 终端顶部操作栏 */}
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          padding: '8px 12px',
          background: '#1e293b',
          borderBottom: '1px solid #334155',
          fontSize: '12px',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
          <div style={{ display: 'flex', gap: '6px' }}>
            <span style={{ width: '10px', height: '10px', borderRadius: '50%', background: '#ef4444', display: 'inline-block' }} />
            <span style={{ width: '10px', height: '10px', borderRadius: '50%', background: '#f59e0b', display: 'inline-block' }} />
            <span style={{ width: '10px', height: '10px', borderRadius: '50%', background: '#10b981', display: 'inline-block' }} />
          </div>
          <span style={{ color: '#94a3b8', fontWeight: 600, marginLeft: '4px' }}>
            {t('console.logLines', { lines: displayLines.length })}
          </span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
          {/* 关键字搜索 */}
          <input
            type="text"
            placeholder={t('console.searchLog')}
            value={searchFilter}
            onChange={(e) => { setSearchFilter(e.target.value); if (!autoScroll) setRequestedPage(0); }}
            style={{
              padding: '2px 8px',
              borderRadius: '4px',
              background: '#0f172a',
              border: '1px solid #475569',
              color: '#e2e8f0',
              fontSize: '11px',
              outline: 'none',
              width: '120px',
            }}
          />

          {/* 自动滚动开关 */}
          <label style={{ display: 'flex', alignItems: 'center', gap: '4px', color: '#94a3b8', fontSize: '11px', cursor: 'pointer' }}>
            <input
              type="checkbox"
              checked={autoScroll}
              onChange={(e) => { setRequestedPage(page); setAutoScroll(e.target.checked); }}
              style={{ cursor: 'pointer' }}
            />
            {t('console.autoScroll')}
          </label>

          {/* 一键复制 */}
          <button
            onClick={handleCopyAll}
            style={{
              padding: '2px 8px',
              fontSize: '11px',
              background: '#334155',
              border: 'none',
              borderRadius: '4px',
              color: '#e2e8f0',
              cursor: 'pointer',
            }}
          >
            {copied ? t('console.copied') : t('console.copyAll')}
          </button>
        </div>
      </div>

      {/* 终端内容滚动区 */}
      <div
        ref={containerRef}
        style={{
          maxHeight,
          overflowY: 'auto',
          overflowX: 'auto',
          padding: '12px 14px',
          fontSize: '12px',
          lineHeight: '20px',
          whiteSpace: 'pre-wrap',
          wordBreak: 'break-all',
        }}
      >
        {displayLines.length === 0 ? (
          <div style={{ color: '#94a3b8', fontStyle: 'italic' }}>{t('console.noLogLines')}</div>
        ) : (
          pageLines.map((l) => {
            const col = getLineColor(l.type, l.raw);
            return (
              <div key={l.id} style={{ display: 'flex', gap: '10px', color: col }}>
                {l.timestamp && (
                  <span style={{ color: '#475569', userSelect: 'none', flexShrink: 0, fontSize: '11px' }}>
                    {l.timestamp}
                  </span>
                )}
                <span>{l.raw}</span>
              </div>
            );
          })
        )}
      </div>
      <div className="execution-log-pagination">
        <ExecutionPagination page={page} pageCount={pageCount} onPage={next => {
          setRequestedPage(next);
          setAutoScroll(false);
        }} />
      </div>
    </div>
  );
};

export default TerminalLog;
