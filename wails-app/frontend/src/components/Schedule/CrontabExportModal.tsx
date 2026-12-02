import { useEffect } from 'react';
import { ClipboardSetText } from '../../../wailsjs/runtime/runtime';
import { useI18n } from '../../i18n';
import type { ScheduledTask } from '../../services/api';
import { useToast } from '../common/Toast';

interface CrontabExportModalProps {
  task: ScheduledTask | null;
  onClose: () => void;
}

export function CrontabExportModal({ task, onClose }: CrontabExportModalProps) {
  const { t } = useI18n();
  const toast = useToast();

  useEffect(() => {
    if (!task) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [task, onClose]);

  if (!task) return null;

  const slug = (task.target_name || 'playbook').replace(/[^a-zA-Z0-9_-]+/g, '-').toLowerCase();
  const checkFlag = task.check_mode ? ' --check' : '';
  const crontabLine = `${task.cron_expr} /usr/local/bin/fleetkite run --config /opt/fleetkite/${slug}/playbook.yml${checkFlag} >> /var/log/fleetkite-${task.id}.log 2>&1`;

  const handleCopy = async () => {
    try {
      const ok = await ClipboardSetText(crontabLine);
      if (!ok) throw new Error('clipboard rejected');
      toast.success(t('schedules.crontabCopied'));
    } catch {
      try {
        await navigator.clipboard.writeText(crontabLine);
        toast.success(t('schedules.crontabCopied'));
      } catch {
        toast.error(t('schedules.crontabCopyFailed'));
      }
    }
  };

  return (
    <div className="modal-overlay" onClick={onClose}>
      <section
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="crontab-export-title"
        style={{ maxWidth: '640px' }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="modal-header">
          <h2 className="modal-title" id="crontab-export-title">
            {t('schedules.crontabTitle')} · {task.name}
          </h2>
          <button type="button" className="modal-close" aria-label={t('common.close')} onClick={onClose}>
            ✕
          </button>
        </div>
        <div className="modal-body" style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <p className="page-subtitle" style={{ margin: 0, lineHeight: 1.6 }}>
            {t('schedules.crontabHint')}
          </p>
          <pre className="crontab-code-block">{crontabLine}</pre>
        </div>
        <div className="modal-footer form-actions">
          <button type="button" className="btn btn-secondary" onClick={onClose}>
            {t('common.close')}
          </button>
          <button type="button" className="btn btn-primary" onClick={() => void handleCopy()}>
            {t('schedules.crontabCopy')}
          </button>
        </div>
      </section>
    </div>
  );
}
