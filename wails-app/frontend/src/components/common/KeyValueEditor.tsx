import { useState } from 'react';
import { useI18n } from '../../i18n';
import { formatVariableValue, parseVariableValue } from './variableValues';
import type { VariableDraft } from './variableValues';

interface KeyValueEditorProps {
  title?: string;
  vars: Record<string, unknown>;
  onChange: (updatedVars: Record<string, unknown>) => void;
  emptyHint?: string;
  jsonValues?: boolean;
  onPendingChange?: (draft: VariableDraft | null) => void;
}

export function KeyValueEditor({ title, vars, onChange, emptyHint, jsonValues = false, onPendingChange }: KeyValueEditorProps) {
  const { t } = useI18n();
  const [newKey, setNewKey] = useState('');
  const [newVal, setNewVal] = useState('');

  const parseVal = (v: string): unknown => {
    if (jsonValues) return parseVariableValue(v);
    const trimmed = v.trim();
    if (trimmed === 'true') return true;
    if (trimmed === 'false') return false;
    if (!isNaN(Number(trimmed)) && trimmed !== '') return Number(trimmed);
    if (
      (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
      (trimmed.startsWith('[') && trimmed.endsWith(']'))
    ) {
      try {
        return JSON.parse(trimmed);
      } catch {
        return v;
      }
    }
    return v;
  };

  const handleAdd = () => {
    const k = newKey.trim();
    if (!k) return;
    const parsed = parseVal(newVal);
    const updated = { ...(vars || {}), [k]: parsed };
    onChange(updated);
    setNewKey('');
    setNewVal('');
    onPendingChange?.(null);
  };

  const handleDelete = (k: string) => {
    const updated = { ...(vars || {}) };
    delete updated[k];
    onChange(updated);
  };

  const handleUpdate = (k: string, rawVal: string) => {
    const parsed = parseVal(rawVal);
    const updated = { ...(vars || {}), [k]: parsed };
    onChange(updated);
  };

  const entries = Object.entries(vars || {});

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
      {title && (
        <div style={{ fontSize: '12px', fontWeight: 600, color: '#334155', marginBottom: '4px' }}>
          {title}
        </div>
      )}

      {jsonValues && entries.length > 0 && <div style={{
        display: 'grid', gridTemplateColumns: 'minmax(100px, 180px) minmax(0, 1fr) 32px',
        gap: 8, padding: '0 8px', fontSize: 12, color: '#475569',
      }}>
        <span>{t('projects.varKey')}</span><span>{t('projects.varValue')}</span>
      </div>}
      {entries.length === 0 ? (
        <div
          style={{
            fontSize: '12px',
            color: '#94a3b8',
            padding: '10px 14px',
            background: '#f8fafc',
            borderRadius: '6px',
            border: '1px dashed #e2e8f0',
          }}
        >
          {emptyHint || t('projects.noVars')}
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
          {entries.map(([k, v]) => {
            const valStr = jsonValues ? formatVariableValue(v) : typeof v === 'object' ? JSON.stringify(v) : String(v ?? '');
            return (
              <div
                key={k}
                style={{
                  display: 'grid',
                  gridTemplateColumns: 'minmax(100px, 180px) minmax(0, 1fr) 32px',
                  gap: '8px',
                  alignItems: 'center',
                  background: '#ffffff',
                  padding: '4px 8px',
                  borderRadius: '6px',
                  border: '1px solid #e2e8f0',
                }}
              >
                <div
                  style={{
                    fontFamily: "'JetBrains Mono', monospace",
                    fontSize: '12px',
                    fontWeight: 600,
                    color: '#0f172a',
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                  }}
                  title={k}
                >
                  {k}
                </div>
                <input
                  type="text"
                  className="form-input"
                  key={valStr}
                  aria-label={t('projects.varValue') + ' ' + k}
                  defaultValue={valStr}
                  onBlur={(e) => { if (e.target.value !== valStr) handleUpdate(k, e.target.value); }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      e.currentTarget.blur();
                    }
                  }}
                  style={{
                    fontSize: '12px',
                    padding: '4px 8px',
                    height: '28px',
                    background: '#f8fafc',
                    fontFamily: "'JetBrains Mono', monospace",
                  }}
                />
                <button
                  type="button"
                  onClick={() => handleDelete(k)}
                  style={{
                    border: 'none',
                    background: 'transparent',
                    color: '#94a3b8',
                    cursor: 'pointer',
                    fontSize: '14px',
                    padding: '2px',
                    textAlign: 'center',
                  }}
                  title={t('common.delete')}
                >
                  ✕
                </button>
              </div>
            );
          })}
        </div>
      )}

      {/* 添加新变量行 */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'minmax(100px, 180px) minmax(0, 1fr) auto',
          gap: '8px',
          alignItems: 'center',
          marginTop: '4px',
        }}
      >
        <input
          type="text"
          className="form-input"
          placeholder={t('projects.varKey')}
          value={newKey}
          onChange={(e) => {
            setNewKey(e.target.value);
            onPendingChange?.({ key: e.target.value, value: newVal });
          }}
          onKeyDown={jsonValues ? (e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              handleAdd();
            }
          } : undefined}
          style={{ fontSize: '12px', padding: '4px 8px', height: '30px' }}
        />
        <input
          type="text"
          className="form-input"
          placeholder={jsonValues ? t('projects.varValue') : t('projects.varValue') + ' (' + t('projects.varJsonHint') + ')'}
          value={newVal}
          onChange={(e) => {
            setNewVal(e.target.value);
            onPendingChange?.({ key: newKey, value: e.target.value });
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              handleAdd();
            }
          }}
          style={{ fontSize: '12px', padding: '4px 8px', height: '30px' }}
        />
        <button
          type="button"
          className="btn btn-secondary btn-sm"
          onClick={handleAdd}
          disabled={!newKey.trim()}
          style={{ fontSize: '12px', height: '30px', padding: '0 12px', whiteSpace: 'nowrap' }}
        >
          ➕ {t('projects.addVar')}
        </button>
      </div>
    </div>
  );
}
