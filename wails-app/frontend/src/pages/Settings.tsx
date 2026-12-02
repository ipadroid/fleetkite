import React, { useState } from 'react';
import { useI18n } from '../i18n';
import { WorkspaceBackup } from '../components/Settings/WorkspaceBackup';
import '../App.css';

declare const __FLEETKITE_VERSION__: string;

export function Settings() {
  const { t, language, setLanguage } = useI18n();
  const [notifications, setNotifications] = useState(true);

  return (
    <div className="main-content">
      <div className="page-container">
        <div className="page-header" style={{ marginBottom: '24px' }}>
          <div>
            <h1 className="page-title" style={{ fontSize: '22px', fontWeight: 700, color: '#0f172a', margin: '0 0 4px 0' }}>
              ⚙️ {t('settings.title')}
            </h1>
            <p className="page-subtitle" style={{ fontSize: '13px', color: '#64748b', margin: 0 }}>
              {t('settings.subtitle')}
            </p>
          </div>
        </div>

        <div style={{ maxWidth: '760px', display: 'flex', flexDirection: 'column', gap: '20px' }}>
          {/* 1. 语言与外观 */}
          <div className="card" style={{ padding: '24px', background: '#ffffff', borderRadius: '12px', border: '1px solid #e2e8f0' }}>
            <h3 className="card-title" style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: '0 0 16px 0' }}>
              🎨 {t('settings.appearance')}
            </h3>
            <div className="form-group" style={{ marginBottom: 0 }}>
              <label className="form-label" style={{ fontSize: '13px', fontWeight: 600, color: '#475569', marginBottom: '8px' }}>
                {t('settings.theme')}
              </label>
              <div style={{ display: 'flex', gap: '12px' }}>
                <button
                  type="button"
                  className={`btn ${language === 'zh' ? 'btn-primary' : 'btn-secondary'}`}
                  onClick={() => setLanguage('zh')}
                  style={{ minWidth: '100px', padding: '8px 16px' }}
                >
                  🇨🇳 简体中文
                </button>
                <button
                  type="button"
                  className={`btn ${language === 'en' ? 'btn-primary' : 'btn-secondary'}`}
                  onClick={() => setLanguage('en')}
                  style={{ minWidth: '100px', padding: '8px 16px' }}
                >
                  🇺🇸 English
                </button>
              </div>
            </div>
          </div>

          {/* 2. 桌面执行通知 */}
          <div className="card" style={{ padding: '24px', background: '#ffffff', borderRadius: '12px', border: '1px solid #e2e8f0' }}>
            <h3 className="card-title" style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: '0 0 16px 0' }}>
              🔔 {t('settings.notifications')}
            </h3>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div>
                <div style={{ fontSize: '14px', fontWeight: 600, color: '#1e293b', marginBottom: '2px' }}>
                  {t('settings.notificationsEnabled')}
                </div>
                <div style={{ fontSize: '12px', color: '#64748b' }}>
                  {t('settings.notificationsHint')}
                </div>
              </div>
              <button
                type="button"
                className={`btn btn-sm ${notifications ? 'btn-primary' : 'btn-secondary'}`}
                onClick={() => setNotifications(!notifications)}
                style={{ width: '70px', padding: '6px 12px' }}
              >
                {notifications ? t('settings.on') : t('settings.off')}
              </button>
            </div>
          </div>

          {/* 3. 数据与存储 */}
          <div className="card" style={{ padding: '24px', background: '#ffffff', borderRadius: '12px', border: '1px solid #e2e8f0' }}>
            <h3 className="card-title" style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: '0 0 16px 0' }}>
              📂 {t('settings.dataStorage')}
            </h3>
            <WorkspaceBackup />
          </div>

          {/* 4. 关于应用 */}
          <div className="card" style={{ padding: '24px', background: '#ffffff', borderRadius: '12px', border: '1px solid #e2e8f0' }}>
            <h3 className="card-title" style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', margin: '0 0 16px 0' }}>
              ℹ️ {t('settings.about')}
            </h3>
            <div style={{ display: 'flex', gap: '16px', alignItems: 'center' }}>
              <div
                style={{
                  width: '56px',
                  height: '56px',
                  borderRadius: '12px',
                  background: 'linear-gradient(135deg, #2563eb 0%, #1d4ed8 100%)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: '24px',
                  fontWeight: 700,
                  color: 'white',
                  boxShadow: '0 4px 12px rgba(37, 99, 235, 0.25)',
                }}
              >
                M
              </div>
              <div>
                <div style={{ fontSize: '16px', fontWeight: 700, color: '#0f172a', marginBottom: '2px' }}>
                  FleetKite Web Platform
                </div>
                <div style={{ fontSize: '13px', color: '#64748b', marginBottom: '2px' }}>
                  {t('settings.version')} {__FLEETKITE_VERSION__}
                </div>
                <div style={{ fontSize: '12px', color: '#94a3b8' }}>
                  {t('settings.lightweight')}
                </div>
              </div>
            </div>
            <div style={{ marginTop: '18px', paddingTop: '16px', borderTop: '1px solid #f1f5f9' }}>
              <a
                href="https://github.com/ipadroid/fleetkite"
                target="_blank"
                rel="noopener noreferrer"
                className="btn btn-secondary btn-sm"
                style={{ textDecoration: 'none', display: 'inline-flex', alignItems: 'center', gap: '6px' }}
              >
                <span>📦</span>
                <span>{t('settings.viewOnGithub')}</span>
              </a>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
