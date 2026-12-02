import { useEffect, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type AuditPolicy } from '../../services/api';
import {
  BUILTIN_AUDIT_CHECKS,
  DEFAULT_AUDIT_POLICY,
  parseAllowedPortsInput,
  validateAuditPolicy,
} from '../../services/security-audit-utils';

interface AuditPolicyModalProps {
  open: boolean;
  onClose: () => void;
  onSaved: (policy: AuditPolicy) => void;
}

export function AuditPolicyModal({ open, onClose, onSaved }: AuditPolicyModalProps) {
  const { t } = useI18n();
  const [policy, setPolicy] = useState<AuditPolicy>(DEFAULT_AUDIT_POLICY);
  const [portsInput, setPortsInput] = useState('');
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
    setLoading(true);
    void api.security
      .getPolicy()
      .then((loaded) => {
        setPolicy(loaded);
        setPortsInput((loaded.allowed_ports ?? []).join(', '));
      })
      .catch((err) => setError(String(err)))
      .finally(() => setLoading(false));
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [open, busy, onClose]);

  if (!open) return null;

  const toggleCheck = (checkId: string) => {
    setPolicy((prev) => {
      const disabled = new Set(prev.disabled_checks ?? []);
      if (disabled.has(checkId)) {
        disabled.delete(checkId);
      } else {
        disabled.add(checkId);
      }
      return { ...prev, disabled_checks: [...disabled] };
    });
  };

  const handleNumberChange = (field: keyof Omit<AuditPolicy, 'disabled_checks' | 'allowed_ports'>, value: string) => {
    const parsed = Number.parseInt(value, 10);
    setPolicy((prev) => ({
      ...prev,
      [field]: Number.isNaN(parsed) ? 0 : parsed,
    }));
  };

  const handleSave = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || loading) return;

    const parsedPorts = parseAllowedPortsInput(portsInput);
    if (parsedPorts.errorKey) {
      setError(t(parsedPorts.errorKey, { port: parsedPorts.errorValue ?? '', max: 128 }));
      return;
    }

    const nextPolicy: AuditPolicy = {
      ...policy,
      allowed_ports: parsedPorts.ports,
    };
    const validation = validateAuditPolicy(nextPolicy);
    if (validation.errorKey) {
      setError(t(validation.errorKey, validation.params));
      return;
    }

    setBusy(true);
    setError('');
    try {
      const saved = await api.security.savePolicy(nextPolicy);
      onSaved(saved);
      onClose();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  };

  const handleReset = async () => {
    if (busy || loading) return;
    setBusy(true);
    setError('');
    try {
      const reset = await api.security.resetPolicy();
      setPolicy(reset);
      setPortsInput((reset.allowed_ports ?? []).join(', '));
      onSaved(reset);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-overlay" onClick={() => { if (!busy) onClose(); }}>
      <section
        className="modal schedule-modal-wide"
        role="dialog"
        aria-modal="true"
        aria-labelledby="security-policy-modal-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="security-policy-modal-title">
            {t('security.policyModalTitle')}
          </h2>
          <button
            type="button"
            className="modal-close"
            disabled={busy}
            aria-label={t('common.close')}
            onClick={onClose}
          >
            ✕
          </button>
        </div>

        <p className="form-hint" style={{ marginTop: 0 }}>
          {t('security.policyEffectiveHint')}
        </p>

        {loading ? (
          <div className="loading" style={{ padding: '32px 0' }}>
            <div className="spinner" />
          </div>
        ) : (
          <form onSubmit={(e) => void handleSave(e)} className="schedule-modal-form">
            <div className="form-group">
              <span className="form-label">{t('security.policyChecksLabel')}</span>
              <div className="security-policy-checks-grid">
                {BUILTIN_AUDIT_CHECKS.map((id) => {
                  const enabled = !(policy.disabled_checks ?? []).includes(id);
                  return (
                    <label key={id} className={`security-chip ${enabled ? 'selected' : ''}`}>
                      <input
                        type="checkbox"
                        disabled={busy}
                        checked={enabled}
                        onChange={() => toggleCheck(id)}
                      />
                      <span>{t(`security.finding.${id}`)}</span>
                    </label>
                  );
                })}
              </div>
            </div>

            <label className="form-group">
              <span className="form-label">{t('security.policyAllowedPortsLabel')}</span>
              <input
                type="text"
                className="form-input"
                disabled={busy}
                placeholder={t('security.policyAllowedPortsPlaceholder')}
                value={portsInput}
                onChange={(e) => setPortsInput(e.target.value)}
              />
              <span className="form-hint">{t('security.policyAllowedPortsHint')}</span>
            </label>

            <div className="security-policy-thresholds-grid">
              <label className="form-group">
                <span className="form-label">{t('security.policyBruteHigh')}</span>
                <input
                  type="number"
                  min={2}
                  className="form-input"
                  disabled={busy}
                  value={policy.ssh_bruteforce_high || ''}
                  onChange={(e) => handleNumberChange('ssh_bruteforce_high', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyBruteMedium')}</span>
                <input
                  type="number"
                  min={1}
                  className="form-input"
                  disabled={busy}
                  value={policy.ssh_bruteforce_medium || ''}
                  onChange={(e) => handleNumberChange('ssh_bruteforce_medium', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyDiskHigh')}</span>
                <input
                  type="number"
                  min={2}
                  max={100}
                  className="form-input"
                  disabled={busy}
                  value={policy.disk_high_percent || ''}
                  onChange={(e) => handleNumberChange('disk_high_percent', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyDiskMedium')}</span>
                <input
                  type="number"
                  min={1}
                  max={99}
                  className="form-input"
                  disabled={busy}
                  value={policy.disk_medium_percent || ''}
                  onChange={(e) => handleNumberChange('disk_medium_percent', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyMemHigh')}</span>
                <input
                  type="number"
                  min={2}
                  max={100}
                  className="form-input"
                  disabled={busy}
                  value={policy.mem_high_percent || ''}
                  onChange={(e) => handleNumberChange('mem_high_percent', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyMemMedium')}</span>
                <input
                  type="number"
                  min={1}
                  max={99}
                  className="form-input"
                  disabled={busy}
                  value={policy.mem_medium_percent || ''}
                  onChange={(e) => handleNumberChange('mem_medium_percent', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyHighCPU')}</span>
                <input
                  type="number"
                  min={1}
                  max={100}
                  className="form-input"
                  disabled={busy}
                  value={policy.high_cpu_percent || ''}
                  onChange={(e) => handleNumberChange('high_cpu_percent', e.target.value)}
                />
              </label>

              <label className="form-group">
                <span className="form-label">{t('security.policyExposedPortsCount')}</span>
                <input
                  type="number"
                  min={1}
                  className="form-input"
                  disabled={busy}
                  value={policy.exposed_ports_medium_count || ''}
                  onChange={(e) => handleNumberChange('exposed_ports_medium_count', e.target.value)}
                />
              </label>
            </div>

            {error && (
              <p className="schedule-form-error" role="alert">
                {error}
              </p>
            )}

            <div className="form-actions" style={{ justifyContent: 'space-between' }}>
              <button
                type="button"
                className="btn btn-secondary"
                disabled={busy}
                onClick={() => void handleReset()}
              >
                {t('security.policyResetBtn')}
              </button>
              <div style={{ display: 'flex', gap: '8px' }}>
                <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>
                  {t('common.cancel')}
                </button>
                <button type="submit" className="btn btn-primary" disabled={busy}>
                  {busy ? t('common.loading') : t('common.save')}
                </button>
              </div>
            </div>
          </form>
        )}
      </section>
    </div>
  );
}
