import { useEffect, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type CronPreviewResult } from '../../services/api';
import {
  buildCronFromState,
  describeCron,
  parseCronToState,
  type CronBuilderState,
  type CronIntervalUnit,
  type CronMode,
} from '../../services/cron-utils';

interface CronBuilderProps {
  value: string;
  onChange: (expr: string) => void;
  disabled?: boolean;
  onValidityChange?: (valid: boolean) => void;
}

const MINUTE_PRESETS = [1, 5, 10, 15, 30];
const HOUR_PRESETS = [1, 2, 4, 6, 12];
const WEEKDAYS = [1, 2, 3, 4, 5, 6, 0];

export function CronBuilder({ value, onChange, disabled = false, onValidityChange }: CronBuilderProps) {
  const { t, language } = useI18n();
  const [state, setState] = useState<CronBuilderState>(() => parseCronToState(value || '0 2 * * *'));
  const [preview, setPreview] = useState<CronPreviewResult | null>(null);
  const [previewing, setPreviewing] = useState(false);

  // 当外部（例如编辑弹窗初始化）传入新表达式且与当前状态不一致时同步解析
  useEffect(() => {
    const currentExpr = buildCronFromState(state);
    if (value.trim() && value.trim() !== currentExpr) {
      setState(parseCronToState(value));
    }
  }, [value]);

  // 150ms 防抖调用后端 PreviewCronSchedule 校验并计算未来 5 次执行时间
  useEffect(() => {
    let active = true;
    setPreviewing(true);
    const timer = setTimeout(() => {
      api.schedules.previewCron(value, 5).then((res) => {
        if (!active) return;
        setPreview(res);
        setPreviewing(false);
        onValidityChange?.(res.valid);
      }).catch((err) => {
        if (!active) return;
        setPreview({ valid: false, error: String(err), next_runs: [] });
        setPreviewing(false);
        onValidityChange?.(false);
      });
    }, 150);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [value, onValidityChange]);

  const updateState = (patch: Partial<CronBuilderState>) => {
    setState((prev) => {
      const next = { ...prev, ...patch };
      const expr = buildCronFromState(next);
      onChange(expr);
      return next;
    });
  };

  const handleModeChange = (mode: CronMode) => {
    if (mode === 'custom') {
      updateState({ mode, customExpr: value || buildCronFromState(state) });
      return;
    }
    updateState({ mode });
  };

  const toggleWeekday = (day: number) => {
    const exists = state.weekdays.includes(day);
    let nextDays = exists ? state.weekdays.filter((d) => d !== day) : [...state.weekdays, day];
    if (nextDays.length === 0) {
      nextDays = [day];
    }
    updateState({ weekdays: nextDays });
  };

  const modes: { id: CronMode; label: string }[] = [
    { id: 'interval', label: t('schedules.cronModeInterval') },
    { id: 'hourly', label: t('schedules.cronModeHourly') },
    { id: 'daily', label: t('schedules.cronModeDaily') },
    { id: 'weekly', label: t('schedules.cronModeWeekly') },
    { id: 'monthly', label: t('schedules.cronModeMonthly') },
    { id: 'custom', label: t('schedules.cronModeCustom') },
  ];

  const renderTimePicker = () => (
    <div className="cron-row">
      <span className="cron-row-label">{t('schedules.cronAtTime')}</span>
      <div className="cron-inline-inputs">
        <select
          className="form-input cron-select-compact"
          disabled={disabled}
          value={state.hour}
          aria-label="Hour"
          onChange={(e) => updateState({ hour: Number(e.target.value) })}
        >
          {Array.from({ length: 24 }, (_, i) => (
            <option key={i} value={i}>
              {String(i).padStart(2, '0')}
            </option>
          ))}
        </select>
        <span className="cron-colon">:</span>
        <select
          className="form-input cron-select-compact"
          disabled={disabled}
          value={state.minute}
          aria-label="Minute"
          onChange={(e) => updateState({ minute: Number(e.target.value) })}
        >
          {Array.from({ length: 60 }, (_, i) => (
            <option key={i} value={i}>
              {String(i).padStart(2, '0')}
            </option>
          ))}
        </select>
      </div>
    </div>
  );

  return (
    <div className="cron-builder">
      <div className="cron-mode-tabs" role="tablist" aria-label={t('schedules.cronBuilderLabel')}>
        {modes.map((m) => (
          <button
            key={m.id}
            type="button"
            role="tab"
            aria-selected={state.mode === m.id}
            disabled={disabled}
            className={`cron-mode-tab ${state.mode === m.id ? 'active' : ''}`}
            onClick={() => handleModeChange(m.id)}
          >
            {m.label}
          </button>
        ))}
      </div>

      <div className="cron-mode-panel">
        {state.mode === 'interval' && (
          <div className="cron-row">
            <span className="cron-row-label">{t('schedules.cronEvery')}</span>
            <div className="cron-inline-inputs">
              <input
                type="number"
                className="form-input cron-number-compact"
                min={1}
                max={state.intervalUnit === 'hour' ? 23 : 59}
                disabled={disabled}
                value={state.intervalEvery}
                onChange={(e) => updateState({ intervalEvery: Number(e.target.value) || 1 })}
              />
              <select
                className="form-input cron-select-unit"
                disabled={disabled}
                value={state.intervalUnit}
                onChange={(e) => {
                  const unit = e.target.value as CronIntervalUnit;
                  updateState({
                    intervalUnit: unit,
                    intervalEvery: unit === 'hour' ? Math.min(23, state.intervalEvery) : Math.min(59, state.intervalEvery),
                  });
                }}
              >
                <option value="minute">{t('schedules.cronMinutes')}</option>
                <option value="hour">{t('schedules.cronHours')}</option>
              </select>
              <div className="cron-quick-chips">
                {(state.intervalUnit === 'hour' ? HOUR_PRESETS : MINUTE_PRESETS).map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    disabled={disabled}
                    className={`cron-chip ${state.intervalEvery === preset ? 'active' : ''}`}
                    onClick={() => updateState({ intervalEvery: preset })}
                  >
                    {preset}
                  </button>
                ))}
              </div>
            </div>
          </div>
        )}

        {state.mode === 'hourly' && (
          <div className="cron-row">
            <span className="cron-row-label">{t('schedules.cronAtMinute')}</span>
            <div className="cron-inline-inputs">
              <select
                className="form-input cron-select-compact"
                disabled={disabled}
                value={state.minute}
                onChange={(e) => updateState({ minute: Number(e.target.value) })}
              >
                {Array.from({ length: 60 }, (_, i) => (
                  <option key={i} value={i}>
                    {String(i).padStart(2, '0')}
                  </option>
                ))}
              </select>
              <span className="cron-unit-text">{t('schedules.cronMinuteSuffix')}</span>
            </div>
          </div>
        )}

        {state.mode === 'daily' && renderTimePicker()}

        {state.mode === 'weekly' && (
          <div className="cron-stack">
            <div className="cron-row">
              <span className="cron-row-label">{t('schedules.cronWeekdays')}</span>
              <div className="cron-weekday-pills">
                {WEEKDAYS.map((d) => {
                  const selected = state.weekdays.includes(d);
                  return (
                    <button
                      key={d}
                      type="button"
                      disabled={disabled}
                      aria-pressed={selected}
                      className={`cron-weekday-pill ${selected ? 'active' : ''}`}
                      onClick={() => toggleWeekday(d)}
                    >
                      {t(`schedules.weekday${d}`)}
                    </button>
                  );
                })}
              </div>
            </div>
            {renderTimePicker()}
          </div>
        )}

        {state.mode === 'monthly' && (
          <div className="cron-stack">
            <div className="cron-row">
              <span className="cron-row-label">{t('schedules.cronDayOfMonth')}</span>
              <div className="cron-inline-inputs">
                <select
                  className="form-input cron-select-compact"
                  disabled={disabled}
                  value={state.dayOfMonth}
                  onChange={(e) => updateState({ dayOfMonth: Number(e.target.value) })}
                >
                  {Array.from({ length: 31 }, (_, i) => i + 1).map((d) => (
                    <option key={d} value={d}>
                      {d}
                    </option>
                  ))}
                </select>
                {t('schedules.cronDaySuffix') && (
                  <span className="cron-unit-text">{t('schedules.cronDaySuffix')}</span>
                )}
              </div>
            </div>
            {renderTimePicker()}
          </div>
        )}

        {state.mode === 'custom' && (
          <div className="cron-stack">
            <input
              type="text"
              className="form-input cron-custom-input"
              disabled={disabled}
              spellCheck={false}
              autoComplete="off"
              placeholder="0 2 * * 1-5"
              value={state.customExpr}
              onChange={(e) => updateState({ customExpr: e.target.value })}
            />
            <div className="cron-fields-hint">{t('schedules.cronFieldsHint')}</div>
          </div>
        )}
      </div>

      <div className="cron-preview-box">
        <div className="cron-preview-header">
          <div className="cron-preview-summary">
            <code className="cron-code-badge">{value || '* * * * *'}</code>
            <span className="cron-human-text">{describeCron(value, language)}</span>
          </div>
          <span className={`badge ${preview?.valid ? 'badge-success' : 'badge-danger'}`}>
            {previewing ? t('common.loading') : preview?.valid ? t('schedules.cronValid') : t('schedules.cronInvalid')}
          </span>
        </div>

        {preview && !preview.valid && preview.error && (
          <div className="cron-preview-error" role="alert">
            {preview.error}
          </div>
        )}

        {preview?.valid && preview.next_runs.length > 0 && (
          <div className="cron-next-runs">
            <div className="cron-next-runs-title">{t('schedules.cronPreviewTitle')}</div>
            <ul className="cron-next-runs-list">
              {preview.next_runs.map((iso, idx) => (
                <li key={`${iso}-${idx}`}>
                  <span className="cron-run-index">{idx + 1}.</span>
                  <span>{new Date(iso).toLocaleString()}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </div>
  );
}
