import { Icon, IconButton } from './ActionIcon';
import { useI18n } from '../../i18n';

export function WorkspaceSearch({ label, value, onChange }: {
  label: string; value: string; onChange: (value: string) => void;
}) {
  const { t } = useI18n();
  return <div className="workspace-search">
    <Icon name="search" />
    <input className="form-input" aria-label={label} placeholder={label}
      value={value} onChange={event => onChange(event.target.value)} />
    {value && <IconButton icon="close" label={t('projects.clearSearch')} onClick={() => onChange('')} />}
  </div>;
}
