import { useI18n } from '../../i18n';

export function ProjectBundlePanel({ roles, roleLoadError, bundleDirectory, onOpenRole }: {
  roles?: Record<string, string>;
  roleLoadError: boolean;
  bundleDirectory?: string;
  onOpenRole?: (name: string) => void;
}) {
  const { t } = useI18n();
  return <>
    <section>
      <h3>{t('projects.projectRoles')}</h3>
      {roleLoadError ? <p role="alert">{t('projects.projectRolesLoadFailed')}</p> : roles === undefined
        ? <p role="status">{t('common.loading')}</p>
        : Object.keys(roles).length === 0 ? <p>{t('projects.projectRolesEmpty')}</p>
          : <ul className="project-information-roles">
            {Object.entries(roles).map(([name, file]) => (
              <li key={name}>
                {onOpenRole ? <button type="button" className="role-file-link" onClick={() => onOpenRole(name)}>{name}</button>
                  : <strong>{name}</strong>}
                <code>{file}</code>
              </li>
            ))}
          </ul>}
    </section>
    {bundleDirectory && <section>
      <h3>{t('projects.bundleDirectory')}</h3>
      <code className="project-information-path">{bundleDirectory}</code>
    </section>}
  </>;
}
