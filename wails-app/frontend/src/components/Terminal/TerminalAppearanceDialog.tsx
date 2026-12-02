import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { defaultTerminalAppearance, terminalAppearanceColors, terminalContrast, terminalFontFamilies, terminalFontFamilyCSS,
  terminalFontSizeRange, terminalLineHeight, terminalThemes, type TerminalAppearance,
  type TerminalFontFamily } from '../../services/terminal-appearance';
import { defaultHighlightRules, keepAliveOptions, type RightClickMode, type TerminalHighlightRule,
  type TerminalPreferences } from '../../services/terminal-preferences';
import { terminalEntryID } from '../../services/terminal-library';

const colorsToEdit = ['foreground', 'background'] as const;
type EditableColor = typeof colorsToEdit[number];
const isHexColor = (value: string | undefined) => value !== undefined && /^#[0-9a-f]{6}$/i.test(value);

export function TerminalAppearanceDialog({ appearance, preferences, onPreview, onApply, onPreferencesChange, onClose, inline = false }: {
  appearance: TerminalAppearance;
  preferences?: TerminalPreferences;
  onPreview: (appearance: TerminalAppearance) => void;
  onApply: (appearance: TerminalAppearance) => void;
  onPreferencesChange?: (next: TerminalPreferences) => void;
  onClose: () => void;
  inline?: boolean;
}) {
  const { t } = useI18n();
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const [tab, setTab] = useState<'appearance' | 'behavior'>('appearance');
  const [draft, setDraft] = useState(appearance);
  const [inputs, setInputs] = useState<Partial<Record<EditableColor, string>>>({});
  const [newRule, setNewRule] = useState<{ name: string; pattern: string; foreground: string; background: string }>({
    name: '',
    pattern: '',
    foreground: '#ffffff',
    background: '#2563eb',
  });
  const [ruleError, setRuleError] = useState('');
  const colors = terminalAppearanceColors(draft);
  const invalid = colorsToEdit.some(key => inputs[key] !== undefined && !isHexColor(inputs[key]));

  useEffect(() => {
    if (!inline && !dialog.current?.open) dialog.current?.showModal();
  }, []);

  // 状态栏 +/- 等外部操作修改字号时，同步草稿状态，避免滑块失步或切换主题时字号回弹
  useEffect(() => {
    setDraft(previous => (previous.fontSize === appearance.fontSize ? previous : { ...previous, fontSize: appearance.fontSize }));
  }, [appearance.fontSize]);

  function submit(event: FormEvent) {
    event.preventDefault();
    if (invalid) return;
    onApply(draft);
    if (inline) onClose();
    else dialog.current?.close();
  }

  function preview(next: TerminalAppearance) {
    setDraft(next);
    onPreview(next);
  }

  function selectTheme(next: TerminalAppearance) {
    setInputs({});
    preview(next);
  }

  function editColor(key: EditableColor, input: string) {
    setInputs(previous => ({ ...previous, [key]: input }));
    if (isHexColor(input)) preview({ ...draft, [key]: input.toLowerCase() });
  }

  function pickColor(key: EditableColor, value: string) {
    if (!isHexColor(value)) return;
    setInputs(previous => {
      const next = { ...previous };
      delete next[key];
      return next;
    });
    preview({ ...draft, [key]: value.toLowerCase() });
  }

  function updatePrefs(patch: Partial<TerminalPreferences>) {
    if (!preferences || !onPreferencesChange) return;
    onPreferencesChange({ ...preferences, ...patch });
  }

  function toggleHighlightRule(id: string) {
    if (!preferences) return;
    updatePrefs({
      highlightRules: preferences.highlightRules.map(rule => (rule.id === id ? { ...rule, enabled: !rule.enabled } : rule)),
    });
  }

  function removeHighlightRule(id: string) {
    if (!preferences) return;
    updatePrefs({
      highlightRules: preferences.highlightRules.filter(rule => rule.id !== id),
    });
  }

  function addHighlightRule() {
    if (!preferences) return;
    const pattern = newRule.pattern.trim();
    if (!pattern) {
      setRuleError(t('terminal.prefs.rulePatternRequired'));
      return;
    }
    try {
      new RegExp(pattern, 'g');
    } catch {
      setRuleError(t('terminal.prefs.rulePatternInvalid'));
      return;
    }
    const created: TerminalHighlightRule = {
      id: `hl-${terminalEntryID()}`,
      name: newRule.name.trim() || pattern.slice(0, 32),
      pattern,
      foreground: newRule.foreground,
      background: newRule.background,
      enabled: true,
    };
    setRuleError('');
    setNewRule({ name: '', pattern: '', foreground: '#ffffff', background: '#2563eb' });
    updatePrefs({ highlightRules: [...preferences.highlightRules, created] });
  }

  const appearanceForm = <form className="terminal-appearance-form" onSubmit={submit}>
      <div>
        <span className="form-label" id={`${titleId}-themes`}>{t('terminal.appearance.theme')}</span>
        <div className="terminal-appearance-themes" role="group" aria-labelledby={`${titleId}-themes`}>
          {terminalThemes.map(theme => {
            const sample = terminalAppearanceColors({ theme, fontSize: draft.fontSize, fontFamily: draft.fontFamily });
            return <button type="button" key={theme} className="btn btn-secondary" aria-pressed={theme === draft.theme}
              onClick={() => selectTheme({ theme, fontSize: draft.fontSize, fontFamily: draft.fontFamily })}>
              <span className="terminal-appearance-theme-sample" aria-hidden="true"
                style={{ backgroundColor: sample.background, color: sample.foreground }}>Aa</span>
              <span className="terminal-appearance-theme-label">{t(`terminal.appearance.${theme}`)}</span>
            </button>;
          })}
        </div>
      </div>
      <div className="terminal-appearance-settings">
        <label className="terminal-appearance-font">
          <span className="form-label">{t('terminal.appearance.fontFamily')}</span>
          <select className="form-input" value={draft.fontFamily ?? 'system'}
            onChange={event => {
              const value = event.target.value as TerminalFontFamily;
              preview({ ...draft, fontFamily: value === 'system' ? undefined : value });
            }}>
            {terminalFontFamilies.map(family => (
              <option key={family} value={family}>{t(`terminal.appearance.font.${family}`)}</option>
            ))}
          </select>
        </label>
        <label className="terminal-appearance-font">
          <span className="form-label">{t('terminal.appearance.fontSize')}</span>
          <span className="terminal-appearance-size">
            <input type="range" min={terminalFontSizeRange.min} max={terminalFontSizeRange.max} value={draft.fontSize}
              onChange={event => preview({ ...draft, fontSize: Number(event.target.value) })} />
            <span>{draft.fontSize} px</span>
          </span>
        </label>
        {colorsToEdit.map(key => <label key={key} className="terminal-appearance-color-field">
          <span className="form-label">{t(`terminal.appearance.${key}`)}</span>
          <span className="terminal-appearance-color">
            <input className="terminal-appearance-swatch" type="color"
              aria-label={t('terminal.appearance.pickColor', { target: t(`terminal.appearance.${key}`) })}
              value={colors[key]}
              onChange={event => pickColor(key, event.target.value)} />
            <input className="form-input" type="text" spellCheck={false} autoComplete="off" maxLength={7}
              aria-invalid={inputs[key] !== undefined && !isHexColor(inputs[key])}
              value={inputs[key] ?? colors[key].toUpperCase()}
              onChange={event => editColor(key, event.target.value)} />
          </span>
        </label>)}
      </div>
      <div className="terminal-appearance-preview" role="region" aria-label={t('terminal.appearance.preview')}
        style={{ color: colors.foreground, backgroundColor: colors.background, fontFamily: terminalFontFamilyCSS(draft.fontFamily),
          fontSize: draft.fontSize, lineHeight: terminalLineHeight }}>
        <div><span style={{ color: colors.cursor }}>ops@edge-01:~$</span> systemctl is-active nginx</div>
        <div style={{ color: colors.theme.green }}>active</div>
        <div><span style={{ color: colors.theme.yellow }}>[WARN]</span> cache is 82% full</div>
        <div><span style={{ color: colors.theme.red }}>[ERROR]</span> upstream timed out</div>
      </div>
      {invalid ? <p className="terminal-appearance-contrast" role="status">{t('terminal.appearance.invalidColor')}</p>
        : terminalContrast(colors.foreground, colors.background) < 4.5 && <p className="terminal-appearance-contrast" role="status">
        {t('terminal.appearance.lowContrast')}
      </p>}
      <div className="form-actions terminal-appearance-actions">
        <button type="button" className="btn btn-secondary" onClick={() => selectTheme(defaultTerminalAppearance)}>{t('terminal.appearance.reset')}</button>
        <button type="button" className="btn btn-secondary" onClick={() => inline ? onClose() : dialog.current?.close()}>{t('common.cancel')}</button>
        <button type="submit" className="btn btn-primary" disabled={invalid}>{t('terminal.appearance.apply')}</button>
      </div>
    </form>;

  const behaviorPanel = preferences ? <div className="terminal-behavior-panel">
      <div className="terminal-behavior-section">
        <label className="terminal-check">
          <input type="checkbox" checked={preferences.copyOnSelect}
            onChange={event => updatePrefs({ copyOnSelect: event.target.checked })} />
          <span>{t('terminal.prefs.copyOnSelect')}</span>
        </label>
        <label>
          <span className="form-label">{t('terminal.prefs.rightClickMode')}</span>
          <select className="form-input" value={preferences.rightClickMode}
            onChange={event => updatePrefs({ rightClickMode: event.target.value as RightClickMode })}>
            <option value="menu">{t('terminal.prefs.rightClickMenu')}</option>
            <option value="paste">{t('terminal.prefs.rightClickPaste')}</option>
          </select>
        </label>
        <label>
          <span className="form-label">{t('terminal.prefs.keepAlive')}</span>
          <select className="form-input" value={preferences.keepAliveSeconds}
            onChange={event => updatePrefs({ keepAliveSeconds: Number(event.target.value) })}>
            {keepAliveOptions.map(sec => (
              <option key={sec} value={sec}>
                {sec === 0 ? t('terminal.prefs.keepAliveOff') : t('terminal.prefs.keepAliveSeconds', { seconds: sec })}
              </option>
            ))}
          </select>
        </label>
        <label className="terminal-check">
          <input type="checkbox" checked={preferences.autoReconnect}
            onChange={event => updatePrefs({ autoReconnect: event.target.checked })} />
          <span>{t('terminal.prefs.autoReconnect')}</span>
        </label>
        {preferences.autoReconnect && <label>
          <span className="form-label">{t('terminal.prefs.autoReconnectMax')}</span>
          <input className="form-input" type="number" min={1} max={10} value={preferences.autoReconnectMaxAttempts}
            onChange={event => updatePrefs({ autoReconnectMaxAttempts: Number(event.target.value) || 1 })} />
        </label>}
        <label className="terminal-check">
          <input type="checkbox" checked={preferences.logTimestamps}
            onChange={event => updatePrefs({ logTimestamps: event.target.checked })} />
          <span>{t('terminal.prefs.logTimestamps')}</span>
        </label>
      </div>

      <div className="terminal-behavior-section">
        <div className="terminal-tools-head">
          <label className="terminal-check">
            <input type="checkbox" checked={preferences.highlightEnabled}
              onChange={event => updatePrefs({ highlightEnabled: event.target.checked })} />
            <strong>{t('terminal.prefs.highlightTitle')}</strong>
          </label>
          <button type="button" className="btn btn-secondary btn-sm"
            onClick={() => updatePrefs({ highlightRules: defaultHighlightRules.map(rule => ({ ...rule })) })}>
            {t('terminal.prefs.resetRules')}
          </button>
        </div>
        <div className="terminal-highlight-list">
          {preferences.highlightRules.map(rule => <div key={rule.id} className="terminal-highlight-item">
            <label className="terminal-check">
              <input type="checkbox" checked={rule.enabled} onChange={() => toggleHighlightRule(rule.id)} />
              <span className="terminal-highlight-chip"
                style={{ color: rule.foreground || 'inherit', backgroundColor: rule.background || 'transparent' }}>
                {rule.name}
              </span>
            </label>
            <button type="button" className="terminal-highlight-remove" aria-label={t('inventory.delete')}
              onClick={() => removeHighlightRule(rule.id)}>×</button>
          </div>)}
        </div>
        <div className="terminal-highlight-add">
          <input className="form-input" type="text" placeholder={t('terminal.prefs.ruleNamePlaceholder')}
            value={newRule.name} onChange={event => setNewRule(prev => ({ ...prev, name: event.target.value }))} />
          <input className="form-input" type="text" placeholder={t('terminal.prefs.rulePatternPlaceholder')}
            value={newRule.pattern} onChange={event => { setNewRule(prev => ({ ...prev, pattern: event.target.value })); setRuleError(''); }} />
          <div className="terminal-highlight-colors">
            <label>
              <span>{t('terminal.prefs.ruleFg')}</span>
              <input className="terminal-appearance-swatch" type="color" value={newRule.foreground}
                onChange={event => setNewRule(prev => ({ ...prev, foreground: event.target.value }))} />
            </label>
            <label>
              <span>{t('terminal.prefs.ruleBg')}</span>
              <input className="terminal-appearance-swatch" type="color" value={newRule.background}
                onChange={event => setNewRule(prev => ({ ...prev, background: event.target.value }))} />
            </label>
            <button type="button" className="btn btn-secondary btn-sm" onClick={addHighlightRule}>
              {t('terminal.prefs.addRule')}
            </button>
          </div>
          {ruleError && <p className="terminal-workspace-error">{ruleError}</p>}
        </div>
      </div>
    </div> : null;

  const content = <>
    {preferences && onPreferencesChange && <div className="terminal-library-segments terminal-appearance-tabs" role="tablist">
      <button type="button" role="tab" aria-pressed={tab === 'appearance'} aria-selected={tab === 'appearance'}
        onClick={() => setTab('appearance')}>{t('terminal.appearance.tabStyle')}</button>
      <button type="button" role="tab" aria-pressed={tab === 'behavior'} aria-selected={tab === 'behavior'}
        onClick={() => setTab('behavior')}>{t('terminal.appearance.tabBehavior')}</button>
    </div>}
    {tab === 'behavior' && behaviorPanel ? behaviorPanel : appearanceForm}
  </>;

  if (inline) return content;
  return <dialog ref={dialog} className="modal inventory-dialog terminal-appearance-dialog" aria-labelledby={titleId} onClose={onClose}>
    <header className="modal-header">
      <h2 className="modal-title" id={titleId}>{t('terminal.appearance.title')}</h2>
      <button type="button" className="modal-close" aria-label={t('projects.close')} onClick={() => dialog.current?.close()}>×</button>
    </header>
    {content}
  </dialog>;
}
