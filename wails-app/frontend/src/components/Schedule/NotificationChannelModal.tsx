import { useEffect, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import {
  api,
  type NotificationChannel,
  type NotificationChannelInput,
  type NotificationChannelKind,
} from '../../services/api';

interface NotificationChannelModalProps {
  open: boolean;
  channel: NotificationChannel | null;
  onClose: () => void;
  onSaved: () => void;
}

interface HeaderRow {
  key: string;
  value: string;
  existing?: boolean;
}

const CHANNEL_KINDS: NotificationChannelKind[] = [
  'feishu',
  'dingtalk',
  'wecom',
  'telegram',
  'slack',
  'discord',
  'custom',
];

export function NotificationChannelModal({ open, channel, onClose, onSaved }: NotificationChannelModalProps) {
  const { t } = useI18n();
  const [name, setName] = useState('');
  const [kind, setKind] = useState<NotificationChannelKind>('feishu');
  const [enabled, setEnabled] = useState(true);
  const [url, setUrl] = useState('');
  const [secret, setSecret] = useState('');
  const [clearSecret, setClearSecret] = useState(false);
  const [botToken, setBotToken] = useState('');
  const [chatId, setChatId] = useState('');
  const [headers, setHeaders] = useState<HeaderRow[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const isEditingSameKind = Boolean(channel && channel.kind === kind);

  useEffect(() => {
    if (!open) return;
    setError('');
    if (channel) {
      setName(channel.name);
      setKind(channel.kind);
      setEnabled(channel.enabled);
      setUrl('');
      setSecret('');
      setClearSecret(false);
      setBotToken('');
      setChatId(channel.chat_id || '');
      setHeaders(
        (channel.header_keys ?? []).map((key) => ({
          key,
          value: '',
          existing: true,
        })),
      );
    } else {
      setName('');
      setKind('feishu');
      setEnabled(true);
      setUrl('');
      setSecret('');
      setClearSecret(false);
      setBotToken('');
      setChatId('');
      setHeaders([]);
    }
  }, [open, channel]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [open, busy, onClose]);

  if (!open) return null;

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');

    const headerMap: Record<string, string> = {};
    if (kind === 'custom') {
      for (const row of headers) {
        const k = row.key.trim();
        if (!k) continue;
        // 编辑模式中保留已存在但本次留空的 header；新建或新增行需填写非空值
        if (row.value !== '' || (isEditingSameKind && row.existing)) {
          headerMap[k] = row.value;
        }
      }
    }

    const input: NotificationChannelInput = {
      name: name.trim(),
      kind,
      enabled,
      url: url.trim(),
      secret: secret.trim(),
      clear_secret: clearSecret,
      bot_token: botToken.trim(),
      chat_id: chatId.trim(),
      headers: kind === 'custom' ? headerMap : undefined,
    };

    try {
      if (channel) {
        await api.schedules.updateChannel(channel.id, input);
      } else {
        await api.schedules.createChannel(input);
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  };

  const usesURL = kind !== 'telegram';
  const usesSecret = kind === 'feishu' || kind === 'dingtalk';

  return (
    <div className="modal-overlay" onClick={() => { if (!busy) onClose(); }}>
      <section
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="channel-modal-title"
        style={{ maxWidth: '580px' }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="channel-modal-title">
            {channel ? t('schedules.channelEditTitle') : t('schedules.channelCreateTitle')}
          </h2>
          <button type="button" className="modal-close" disabled={busy} aria-label={t('common.close')} onClick={onClose}>
            ✕
          </button>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)}>
          <div className="schedule-form-grid">
            <label className="form-group">
              <span className="form-label">{t('schedules.channelName')}</span>
              <input
                type="text"
                required
                className="form-input"
                disabled={busy}
                placeholder={t('schedules.channelNamePlaceholder')}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>

            <label className="form-group">
              <span className="form-label">{t('schedules.channelKind')}</span>
              <select
                className="form-input"
                disabled={busy}
                value={kind}
                onChange={(e) => setKind(e.target.value as NotificationChannelKind)}
              >
                {CHANNEL_KINDS.map((k) => (
                  <option key={k} value={k}>
                    {t(`schedules.kind.${k}`)}
                  </option>
                ))}
              </select>
            </label>
          </div>

          {usesURL && (
            <label className="form-group" style={{ marginTop: '12px' }}>
              <span className="form-label">{t('schedules.channelWebhookUrl')}</span>
              <input
                type="url"
                required={!isEditingSameKind || !channel?.has_url}
                className="form-input"
                disabled={busy}
                autoComplete="off"
                placeholder={
                  isEditingSameKind && channel?.has_url
                    ? t('schedules.channelKeepExistingPlaceholder')
                    : 'https://...'
                }
                value={url}
                onChange={(e) => setUrl(e.target.value)}
              />
              <div className="form-hint">
                {isEditingSameKind && channel?.url_preview
                  ? t('schedules.channelCurrentMasked', { preview: channel.url_preview })
                  : t('schedules.channelWebhookUrlHint')}
              </div>
            </label>
          )}

          {usesSecret && (
            <div className="form-group" style={{ marginTop: '12px' }}>
              <label>
                <span className="form-label">{t('schedules.channelSecret')}</span>
                <input
                  type="password"
                  className="form-input"
                  disabled={busy || clearSecret}
                  autoComplete="new-password"
                  placeholder={
                    isEditingSameKind && channel?.has_secret
                      ? t('schedules.channelKeepExistingPlaceholder')
                      : ''
                  }
                  value={secret}
                  onChange={(e) => setSecret(e.target.value)}
                />
              </label>
              {isEditingSameKind && channel?.has_secret && (
                <label className="terminal-check" style={{ marginTop: '6px' }}>
                  <input
                    type="checkbox"
                    disabled={busy}
                    checked={clearSecret}
                    onChange={(e) => {
                      setClearSecret(e.target.checked);
                      if (e.target.checked) setSecret('');
                    }}
                  />
                  <span>{t('schedules.channelClearSecret')}</span>
                </label>
              )}
            </div>
          )}

          {kind === 'telegram' && (
            <div className="schedule-form-grid" style={{ marginTop: '12px' }}>
              <label className="form-group">
                <span className="form-label">{t('schedules.channelBotToken')}</span>
                <input
                  type="password"
                  required={!isEditingSameKind || !channel?.has_token}
                  className="form-input"
                  disabled={busy}
                  autoComplete="new-password"
                  placeholder={
                    isEditingSameKind && channel?.has_token
                      ? t('schedules.channelKeepExistingPlaceholder')
                      : '123456:ABC-DEF...'
                  }
                  value={botToken}
                  onChange={(e) => setBotToken(e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('schedules.channelChatId')}</span>
                <input
                  type="text"
                  required
                  className="form-input"
                  disabled={busy}
                  placeholder={t('schedules.channelChatIdPlaceholder')}
                  value={chatId}
                  onChange={(e) => setChatId(e.target.value)}
                />
              </label>
            </div>
          )}

          {kind === 'custom' && (
            <div className="form-group" style={{ marginTop: '12px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '6px' }}>
                <span className="form-label" style={{ margin: 0 }}>{t('schedules.channelHeaders')}</span>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  disabled={busy}
                  onClick={() => setHeaders((prev) => [...prev, { key: '', value: '' }])}
                >
                  + {t('schedules.channelAddHeader')}
                </button>
              </div>
              <div className="schedule-headers-list">
                {headers.map((row, idx) => (
                  <div key={idx} className="schedule-header-row">
                    <input
                      type="text"
                      className="form-input"
                      disabled={busy}
                      placeholder={t('schedules.channelHeaderKeyPlaceholder')}
                      value={row.key}
                      onChange={(e) => {
                        const val = e.target.value;
                        setHeaders((prev) => prev.map((item, i) => (i === idx ? { ...item, key: val, existing: false } : item)));
                      }}
                    />
                    <input
                      type="password"
                      className="form-input"
                      disabled={busy}
                      autoComplete="new-password"
                      placeholder={
                        row.existing ? t('schedules.channelKeepExistingPlaceholder') : t('schedules.channelHeaderValPlaceholder')
                      }
                      value={row.value}
                      onChange={(e) => {
                        const val = e.target.value;
                        setHeaders((prev) => prev.map((item, i) => (i === idx ? { ...item, value: val } : item)));
                      }}
                    />
                    <button
                      type="button"
                      className="btn btn-secondary btn-sm"
                      disabled={busy}
                      aria-label={t('common.delete')}
                      onClick={() => setHeaders((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      ✕
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}

          <div style={{ marginTop: '14px' }}>
            <label className="terminal-check">
              <input type="checkbox" disabled={busy} checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
              <span>{t('schedules.channelEnabled')}</span>
            </label>
          </div>

          {error && (
            <p className="schedule-form-error" role="alert">
              {error}
            </p>
          )}

          <div className="form-actions">
            <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
              {t('common.cancel')}
            </button>
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? t('common.loading') : t('common.save')}
            </button>
          </div>
        </form>
      </section>
    </div>
  );
}
