import React, { useState, useEffect } from 'react';
import { flushSync } from 'react-dom';
import { useI18n } from '../i18n';
import { api, GlobalConfig as ApiGlobalConfig } from '../services/api';
import { useToast } from '../components/common/Toast';
import { VaultSettings } from './VaultSettings';
import '../App.css';
import './GlobalConfig.css';

const configTabs = [
  { id: 'ssh', label: 'global.sshCard' },
  { id: 'become', label: 'global.becomeCard' },
  { id: 'engine', label: 'global.engineCard' },
  { id: 'workspace', label: 'global.workspaceCardTitle' },
] as const;

type ConfigTab = typeof configTabs[number]['id'];

const defaultConfig: ApiGlobalConfig = {
  default_port: 22,
  default_user: 'root',
  default_password: '',
  default_key_path: '',
  default_root_password: '',
  log_level: 'info',
  concurrency: 5,
  timeout_seconds: 60,
  workspace_dir: '',
};

export function GlobalConfig() {
  const { t } = useI18n();
  const { showToast } = useToast();
  const [config, setConfig] = useState<ApiGlobalConfig>(defaultConfig);
  const [defaultWorkspaceDir, setDefaultWorkspaceDir] = useState('');
  const [activeWorkspaceDir, setActiveWorkspaceDir] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [saving, setSaving] = useState(false);
  const [activeTab, setActiveTab] = useState<ConfigTab>('ssh');

  useEffect(() => {
    loadConfig();
  }, []);

  const loadConfig = async () => {
    setLoading(true);
    setLoadError('');
    try {
      const [res, defaultWs, activeWs] = await Promise.all([
        api.config.getGlobalConfig(),
        api.config.getDefaultWorkspaceDir(),
        api.config.getActiveWorkspaceDir(),
      ]);
      if (defaultWs) {
        setDefaultWorkspaceDir(defaultWs);
      }
      if (!res) throw new Error('Wails bridge not available');
      setActiveWorkspaceDir(activeWs || defaultWs);
      setConfig({ ...defaultConfig, ...res });
    } catch (e) {
      setLoadError(String(e));
    } finally {
      setLoading(false);
    }
  };

  const handleSave = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (loadError || loading || saving) return;
    setSaving(true);
    try {
      await api.config.updateGlobalConfig(config);
      setActiveWorkspaceDir(config.workspace_dir?.trim() || await api.config.getActiveWorkspaceDir() || defaultWorkspaceDir);
      showToast(t('global.savedSuccess'), 'success');
    } catch (err: any) {
      showToast(t('global.saveFailed') + (err?.message || err), 'error');
    } finally {
      setSaving(false);
    }
  };

  const handleTabKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>, index: number) => {
    let nextTab: number;
    switch (event.key) {
      case 'ArrowLeft': nextTab = (index + configTabs.length - 1) % configTabs.length; break;
      case 'ArrowRight': nextTab = (index + 1) % configTabs.length; break;
      case 'Home': nextTab = 0; break;
      case 'End': nextTab = configTabs.length - 1; break;
      default: return;
    }
    event.preventDefault();
    const tab = configTabs[nextTab].id;
    setActiveTab(tab);
    document.getElementById(`global-tab-${tab}`)?.focus();
  };

  const handleInvalid = (event: React.FormEvent<HTMLFormElement>) => {
    const field = event.currentTarget.querySelector('input:invalid, select:invalid');
    if (event.target !== field) return;

    const panel = field?.closest<HTMLElement>('[role="tabpanel"]');
    const tab = configTabs.find(({ id }) => panel?.id === `global-panel-${id}`);
    if (tab && tab.id !== activeTab) {
      // Reveal the field before the browser displays its validation message.
      flushSync(() => setActiveTab(tab.id));
    }
  };

  if (loading) {
    return (
      <div className="main-content">
        <div className="page-container" style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', minHeight: '400px' }}>
          <div className="spinner"></div>
        </div>
      </div>
    );
  }

  if (loadError) {
    return (
      <div className="main-content">
        <div className="page-container">
          <h1>{t('global.title')}</h1>
          <p role="alert">{t('global.loadFailed')}{loadError}</p>
          <button className="btn btn-secondary" onClick={loadConfig}>{t('global.retry')}</button>
        </div>
      </div>
    );
  }

  return (
    <div className="main-content">
      <div className="page-container">
        <div className="global-settings-layout">
          <header className="global-settings-header">
            <div>
              <h1 className="page-title">🎛️ {t('global.title')}</h1>
              <p className="page-subtitle">{t('global.subtitle')}</p>
            </div>
            <button className="btn btn-primary" type="submit" form="global-runtime-settings" disabled={saving}>
              <span aria-hidden="true">💾</span>
              {saving ? t('global.saving') : t('global.save')}
            </button>
          </header>

          <form id="global-runtime-settings" className="card global-settings-card"
            onSubmit={handleSave} onInvalid={handleInvalid}>
            <div className="global-settings-tabs" role="tablist" aria-label={t('global.title')}>
              {configTabs.map(({ id, label }, index) => (
                <button key={id} id={`global-tab-${id}`} type="button" role="tab"
                  aria-selected={activeTab === id} aria-controls={`global-panel-${id}`}
                  tabIndex={activeTab === id ? 0 : -1}
                  onClick={() => setActiveTab(id)} onKeyDown={(event) => handleTabKeyDown(event, index)}>
                  {t(label)}
                </button>
              ))}
            </div>

            <section id="global-panel-ssh" role="tabpanel" aria-labelledby="global-tab-ssh" hidden={activeTab !== 'ssh'}>
              <p className="global-settings-description">{t('global.sshCardDesc')}</p>
              <div className="global-settings-fields">
                <div>
                  <label htmlFor="global-default_port" className="form-label">
                    {t('global.defaultPort')}
                  </label>
                  <input
                    id="global-default_port"
                    type="number"
                    min={1}
                    max={65535}
                    className="form-input"
                    value={config.default_port}
                    onChange={(e) => setConfig({ ...config, default_port: parseInt(e.target.value) || 22 })}
                    placeholder="22"
                  />
                </div>
                <div>
                  <label htmlFor="global-default_user" className="form-label">
                    {t('global.defaultUser')}
                  </label>
                  <input
                    id="global-default_user"
                    type="text"
                    className="form-input"
                    value={config.default_user}
                    onChange={(e) => setConfig({ ...config, default_user: e.target.value })}
                    placeholder="root / ubuntu / admin"
                  />
                </div>
              </div>

              <div className="global-settings-fields">
                <div>
                  <label htmlFor="global-default_key_path" className="form-label">
                    {t('global.sshKeyPath')}
                  </label>
                  <input
                    id="global-default_key_path"
                    type="text"
                    className="form-input"
                    value={config.default_key_path || ''}
                    onChange={(e) => setConfig({ ...config, default_key_path: e.target.value })}
                    placeholder="~/.ssh/id_rsa"
                  />
                  <span className="global-settings-hint">{t('global.keyHint')}</span>
                </div>
                <div>
                  <label htmlFor="global-default_password" className="form-label">
                    {t('global.defaultPassword')}
                  </label>
                  <input
                    id="global-default_password"
                    type="password"
                    className="form-input"
                    value={config.default_password || ''}
                    onChange={(e) => setConfig({ ...config, default_password: e.target.value })}
                    placeholder="••••••••"
                  />
                  <span className="global-settings-hint">{t('global.passwordHint')}</span>
                </div>
              </div>
            </section>

            <section id="global-panel-become" role="tabpanel" aria-labelledby="global-tab-become" hidden={activeTab !== 'become'}>
              <p className="global-settings-description">{t('global.becomeCardDesc')}</p>

              <label className="global-settings-toggle">
                <input
                  type="checkbox"
                  checked={!!config.default_become}
                  onChange={(e) => setConfig({ ...config, default_become: e.target.checked })}
                />
                {t('global.enableBecome')}
              </label>

              <div className="global-settings-fields">
                <fieldset className="global-settings-method">
                  <legend className="form-label">{t('global.becomeMethod')}</legend>
                  <div className="global-settings-method-options">
                    {['sudo', 'su'].map(method => (
                      <label key={method}>
                        <input
                          type="radio"
                          name="default_become_method"
                          value={method}
                          checked={(config.default_become_method || 'sudo') === method}
                          onChange={() => setConfig({ ...config, default_become_method: method })}
                        />
                        {method}
                      </label>
                    ))}
                  </div>
                </fieldset>
                <div>
                  <label htmlFor="global-default_become_user" className="form-label">
                    {t('global.becomeUser')}
                  </label>
                  <input
                    id="global-default_become_user"
                    type="text"
                    className="form-input"
                    value={config.default_become_user || ''}
                    onChange={(e) => setConfig({ ...config, default_become_user: e.target.value })}
                    placeholder="root"
                  />
                </div>
              </div>
            </section>

            <section id="global-panel-engine" role="tabpanel" aria-labelledby="global-tab-engine" hidden={activeTab !== 'engine'}>
              <p className="global-settings-description">{t('global.engineCardDesc')}</p>

              <div className="global-settings-fields global-settings-engine-fields">
                <div>
                  <label htmlFor="global-concurrency" className="form-label">
                    {t('global.concurrency')}
                  </label>
                  <input
                    id="global-concurrency"
                    type="number"
                    min={1}
                    max={50}
                    className="form-input"
                    value={config.concurrency}
                    onChange={(e) => setConfig({ ...config, concurrency: parseInt(e.target.value) || 5 })}
                  />
                  <span className="global-settings-hint">{t('global.concurrencyHint')}</span>
                </div>

                <div>
                  <label htmlFor="global-timeout_seconds" className="form-label">
                    {t('global.timeout')}
                  </label>
                  <input
                    id="global-timeout_seconds"
                    type="number"
                    min={5}
                    max={300}
                    className="form-input"
                    value={config.timeout_seconds}
                    onChange={(e) => setConfig({ ...config, timeout_seconds: parseInt(e.target.value) || 60 })}
                  />
                  <span className="global-settings-hint">{t('global.timeoutHint')}</span>
                </div>

                <div>
                  <label htmlFor="global-log_level" className="form-label">
                    {t('global.logLevel')}
                  </label>
                  <div className="global-settings-select">
                    <select
                      id="global-log_level"
                      className="form-input"
                      value={config.log_level}
                      onChange={(e) => setConfig({ ...config, log_level: e.target.value })}
                    >
                      <option value="debug">Debug</option>
                      <option value="info">Info</option>
                      <option value="warn">Warn</option>
                      <option value="error">Error</option>
                    </select>
                  </div>
                  <span className="global-settings-hint">{t('global.logLevelHint')}</span>
                </div>
              </div>
            </section>

            <section id="global-panel-workspace" role="tabpanel" aria-labelledby="global-tab-workspace" hidden={activeTab !== 'workspace'}>
              <p className="global-settings-description">{t('global.workspaceCardDesc')}</p>

              <div>
                <label htmlFor="global-workspace_dir" className="form-label">
                  {t('global.workspaceDir')}
                </label>
                <div className="global-settings-workspace-row">
                  <input
                    id="global-workspace_dir"
                    type="text"
                    className="form-input"
                    value={config.workspace_dir || ''}
                    onChange={(e) => setConfig({ ...config, workspace_dir: e.target.value })}
                    placeholder={activeWorkspaceDir || defaultWorkspaceDir || '~/.fleetkite'}
                  />
                  <button
                    type="button"
                    className="btn btn-secondary btn-sm"
                    onClick={() => setConfig({ ...config, workspace_dir: defaultWorkspaceDir })}
                  >
                    ↺ {t('global.workspaceReset')}
                  </button>
                </div>
                <p className="global-settings-workspace-hint">
                  {t('global.workspaceDirHint')}
                  {defaultWorkspaceDir && (
                    <span>
                      {t('global.workspaceDefault')} <code>{defaultWorkspaceDir}</code>
                    </span>
                  )}
                  {activeWorkspaceDir && activeWorkspaceDir !== defaultWorkspaceDir && <span>
                    {t('global.workspaceActive')} <code>{activeWorkspaceDir}</code>
                  </span>}
                </p>
              </div>
            </section>
          </form>
          <VaultSettings />
        </div>
      </div>
    </div>
  );
}
