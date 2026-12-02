import { useState, useEffect } from 'react';
import { useI18n } from '../i18n';
import '../App.css';

interface DashboardStats {
  total_hosts: number;
  online_hosts: number;
  failed_hosts: number;
  success_rate: number;
  avg_duration: number;
  total_executions: number;
}

export function Dashboard() {
  const { t } = useI18n();
  const [stats, setStats] = useState<DashboardStats>({
    total_hosts: 12,
    online_hosts: 10,
    failed_hosts: 1,
    success_rate: 92.5,
    avg_duration: 45.2,
    total_executions: 156,
  });
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    setTimeout(() => setLoading(false), 500);
  }, []);

  if (loading) {
    return (
      <div className="main-content">
        <div className="page-container">
          <div className="loading">
            <div className="spinner"></div>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="main-content">
      <div className="page-container">
        <div className="page-header">
          <div>
            <h1 className="page-title">{t('dashboard.title')}</h1>
            <p className="page-subtitle">{t('dashboard.subtitle')}</p>
          </div>
          <button className="btn btn-primary">
            <span>🚀</span> {t('dashboard.runPlaybook')}
          </button>
        </div>

        <div className="stats-grid">
          <div className="stat-card">
            <div className="stat-icon blue">🖥️</div>
            <div className="stat-value">{stats.total_hosts}</div>
            <div className="stat-label">{t('dashboard.totalHosts')}</div>
            <div className="stat-trend up">↑ 2 {t('dashboard.thisWeek')}</div>
          </div>

          <div className="stat-card success">
            <div className="stat-icon green">✓</div>
            <div className="stat-value">{stats.online_hosts}</div>
            <div className="stat-label">{t('dashboard.online')}</div>
            <div className="stat-trend up">↑ 85% {t('dashboard.uptime')}</div>
          </div>

          <div className="stat-card danger">
            <div className="stat-icon red">✗</div>
            <div className="stat-value">{stats.failed_hosts}</div>
            <div className="stat-label">{t('dashboard.failed')}</div>
            <div className="stat-trend down">↓ {t('dashboard.needsAttention')}</div>
          </div>

          <div className="stat-card">
            <div className="stat-icon blue">📈</div>
            <div className="stat-value">{stats.success_rate}%</div>
            <div className="stat-label">{t('dashboard.successRate')}</div>
            <div className="stat-trend up">↑ 5% {t('dashboard.fromLastMonth')}</div>
          </div>
        </div>

        <div style={{ display: 'grid', gridTemplateColumns: '2fr 1fr', gap: '24px' }}>
          <div className="card">
            <div className="card-header">
              <h3 className="card-title">{t('dashboard.recentExecutions')}</h3>
              <button className="btn btn-secondary btn-sm">{t('history.view')}</button>
            </div>
            <div className="activity-timeline">
              <div className="activity-item">
                <div className="activity-icon" style={{ background: '#ecfdf5' }}>✓</div>
                <div className="activity-content">
                  <div className="activity-title">Deploy App v2.1.0</div>
                  <div className="activity-time">2 minutes ago • 10 hosts • 45s</div>
                </div>
                <span className="badge badge-success">{t('history.success')}</span>
              </div>
              <div className="activity-item">
                <div className="activity-icon" style={{ background: '#fffbeb' }}>⚠</div>
                <div className="activity-content">
                  <div className="activity-title">Update Security Patches</div>
                  <div className="activity-time">1 hour ago • 12 hosts • 2m 30s</div>
                </div>
                <span className="badge badge-warning">Partial</span>
              </div>
              <div className="activity-item">
                <div className="activity-icon" style={{ background: '#fef2f2' }}>✗</div>
                <div className="activity-content">
                  <div className="activity-title">Restart Services</div>
                  <div className="activity-time">3 hours ago • 5 hosts • 12s</div>
                </div>
                <span className="badge badge-danger">{t('history.failed')}</span>
              </div>
              <div className="activity-item">
                <div className="activity-icon" style={{ background: '#eff6ff' }}>ℹ</div>
                <div className="activity-content">
                  <div className="activity-title">Collect System Info</div>
                  <div className="activity-time">5 hours ago • 12 hosts • 18s</div>
                </div>
                <span className="badge badge-info">{t('history.running')}</span>
              </div>
            </div>
          </div>

          <div className="card">
            <div className="card-header">
              <h3 className="card-title">{t('dashboard.quickActions')}</h3>
            </div>
            <div className="quick-actions">
              <div className="quick-action">
                <div className="quick-action-icon">🚀</div>
                <div className="quick-action-title">{t('dashboard.runPlaybook')}</div>
                <div className="quick-action-desc">{t('projects.noProjectsDesc')}</div>
              </div>
              <div className="quick-action">
                <div className="quick-action-icon">➕</div>
                <div className="quick-action-title">{t('dashboard.addHost')}</div>
                <div className="quick-action-desc">{t('inventory.getStartedDesc')}</div>
              </div>
              <div className="quick-action">
                <div className="quick-action-icon">📁</div>
                <div className="quick-action-title">{t('dashboard.newProject')}</div>
                <div className="quick-action-desc">{t('projects.noProjectsDesc')}</div>
              </div>
              <div className="quick-action">
                <div className="quick-action-icon">🔄</div>
                <div className="quick-action-title">{t('dashboard.syncInventory')}</div>
                <div className="quick-action-desc">{t('inventory.getStartedDesc')}</div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}