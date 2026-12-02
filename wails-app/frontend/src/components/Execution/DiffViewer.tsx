import React, { useMemo, useState } from 'react';
import { useI18n } from '../../i18n';

export interface DiffViewerProps {
  diff: string;
  title?: string;
  host?: string;
  task?: string;
  className?: string;
}

interface DiffLine {
  type: 'header' | 'hunk' | 'add' | 'delete' | 'context';
  text: string;
  oldLineNumber?: number;
  newLineNumber?: number;
}

export const DiffViewer: React.FC<DiffViewerProps> = ({
  diff,
  title,
  host,
  task,
  className = '',
}) => {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);

  // 解析 Unified Diff 文本并计算行号
  const { lines, addCount, delCount } = useMemo(() => {
    if (!diff) return { lines: [], addCount: 0, delCount: 0 };

    const rawLines = diff.split(/\r?\n/);
    const parsed: DiffLine[] = [];
    let currentOld = 0;
    let currentNew = 0;
    let adds = 0;
    let dels = 0;

    for (let i = 0; i < rawLines.length; i++) {
      const line = rawLines[i];
      if (!line && i === rawLines.length - 1) continue;

      if (line.startsWith('---') || line.startsWith('+++')) {
        parsed.push({ type: 'header', text: line });
      } else if (line.startsWith('@@')) {
        // 解析 hunk: @@ -oldStart,oldCount +newStart,newCount @@
        const match = line.match(/@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/);
        if (match) {
          currentOld = parseInt(match[1], 10);
          currentNew = parseInt(match[2], 10);
        }
        parsed.push({ type: 'hunk', text: line });
      } else if (line.startsWith('+')) {
        adds++;
        parsed.push({
          type: 'add',
          text: line.slice(1),
          newLineNumber: currentNew++,
        });
      } else if (line.startsWith('-')) {
        dels++;
        parsed.push({
          type: 'delete',
          text: line.slice(1),
          oldLineNumber: currentOld++,
        });
      } else {
        // 上下文行
        parsed.push({
          type: 'context',
          text: line.startsWith(' ') ? line.slice(1) : line,
          oldLineNumber: currentOld++,
          newLineNumber: currentNew++,
        });
      }
    }

    return { lines: parsed, addCount: adds, delCount: dels };
  }, [diff]);

  const handleCopy = () => {
    if (navigator.clipboard) {
      navigator.clipboard.writeText(diff);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };

  if (!diff || lines.length === 0) {
    return (
      <div style={{ padding: '16px', color: '#64748b', fontSize: '13px', textAlign: 'center' }}>
        {t('console.noChanges')}
      </div>
    );
  }

  return (
    <div
      className={`diff-viewer-card ${className}`}
      style={{
        border: '1px solid #e2e8f0',
        borderRadius: '8px',
        overflow: 'hidden',
        background: '#ffffff',
        fontFamily: "'JetBrains Mono', Menlo, Consolas, monospace",
        fontSize: '12px',
        lineHeight: '20px',
        boxShadow: '0 1px 3px rgba(0,0,0,0.05)',
      }}
    >
      {/* 头部元信息栏 */}
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          padding: '8px 14px',
          background: '#f8fafc',
          borderBottom: '1px solid #e2e8f0',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
          <span style={{ fontWeight: 600, color: '#334155' }}>
            {title || task || t('console.diffTitle')}
          </span>
          {host && (
            <span
              style={{
                fontSize: '11px',
                padding: '2px 6px',
                borderRadius: '4px',
                background: '#e0f2fe',
                color: '#0369a1',
              }}
            >
              {host}
            </span>
          )}
          <span
            style={{
              fontSize: '11px',
              padding: '2px 6px',
              borderRadius: '4px',
              background: '#dcfce7',
              color: '#15803d',
              fontWeight: 600,
            }}
          >
            +{addCount}
          </span>
          <span
            style={{
              fontSize: '11px',
              padding: '2px 6px',
              borderRadius: '4px',
              background: '#fee2e2',
              color: '#b91c1c',
              fontWeight: 600,
            }}
          >
            -{delCount}
          </span>
        </div>

        <button
          onClick={handleCopy}
          style={{
            padding: '3px 10px',
            fontSize: '11px',
            borderRadius: '4px',
            border: '1px solid #cbd5e1',
            background: '#ffffff',
            color: '#475569',
            cursor: 'pointer',
            transition: 'all 0.2s',
          }}
        >
          {copied ? t('console.copied') : t('console.copyDiff')}
        </button>
      </div>

      {/* 代码差异内容区 */}
      <div
        style={{
          overflowX: 'auto',
          maxHeight: '400px',
          overflowY: 'auto',
          background: '#ffffff',
        }}
      >
        <table style={{ width: '100%', borderCollapse: 'collapse', tableLayout: 'auto' }}>
          <tbody>
            {lines.map((l, idx) => {
              if (l.type === 'header') {
                return (
                  <tr key={idx} style={{ background: '#f1f5f9', color: '#64748b' }}>
                    <td
                      colSpan={3}
                      style={{
                        padding: '2px 10px',
                        fontStyle: 'italic',
                        whiteSpace: 'pre',
                      }}
                    >
                      {l.text}
                    </td>
                  </tr>
                );
              }

              if (l.type === 'hunk') {
                return (
                  <tr key={idx} style={{ background: '#f0f9ff', color: '#0284c7' }}>
                    <td
                      colSpan={3}
                      style={{
                        padding: '4px 10px',
                        fontWeight: 600,
                        borderTop: '1px solid #e0f2fe',
                        borderBottom: '1px solid #e0f2fe',
                        whiteSpace: 'pre',
                      }}
                    >
                      {l.text}
                    </td>
                  </tr>
                );
              }

              const isAdd = l.type === 'add';
              const isDel = l.type === 'delete';

              const rowBg = isAdd ? '#ecfdf5' : isDel ? '#fef2f2' : 'transparent';
              const textCol = isAdd ? '#047857' : isDel ? '#b91c1c' : '#334155';
              const sign = isAdd ? '+' : isDel ? '-' : ' ';

              return (
                <tr
                  key={idx}
                  style={{
                    backgroundColor: rowBg,
                    borderBottom: '1px solid #f8fafc',
                  }}
                >
                  {/* 原行号 */}
                  <td
                    style={{
                      width: '40px',
                      textAlign: 'right',
                      padding: '0 8px',
                      color: isDel ? '#ef4444' : '#94a3b8',
                      userSelect: 'none',
                      fontSize: '11px',
                      borderRight: '1px solid #e2e8f0',
                      background: isDel ? '#fee2e2' : isAdd ? '#d1fae5' : '#f8fafc',
                    }}
                  >
                    {l.oldLineNumber !== undefined ? l.oldLineNumber : ''}
                  </td>
                  {/* 新行号 */}
                  <td
                    style={{
                      width: '40px',
                      textAlign: 'right',
                      padding: '0 8px',
                      color: isAdd ? '#10b981' : '#94a3b8',
                      userSelect: 'none',
                      fontSize: '11px',
                      borderRight: '1px solid #e2e8f0',
                      background: isAdd ? '#d1fae5' : isDel ? '#fee2e2' : '#f8fafc',
                    }}
                  >
                    {l.newLineNumber !== undefined ? l.newLineNumber : ''}
                  </td>
                  {/* 内容 */}
                  <td
                    style={{
                      padding: '1px 10px',
                      color: textCol,
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-all',
                    }}
                  >
                    <span
                      style={{
                        display: 'inline-block',
                        width: '14px',
                        userSelect: 'none',
                        fontWeight: 700,
                      }}
                    >
                      {sign}
                    </span>
                    {l.text}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
};

export default DiffViewer;
