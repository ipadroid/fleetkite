import { useI18n } from '../../i18n';

export function ExecutionPagination({ page, pageCount, onPage, alwaysShow = false }: {
  page: number;
  pageCount: number;
  onPage: (page: number) => void;
  alwaysShow?: boolean;
}) {
  const { t } = useI18n();
  if (pageCount < 2 && !alwaysShow) return null;

  return <nav className="execution-pagination" aria-label={t('console.pagination')}>
    <button type="button" className="btn btn-secondary btn-sm" disabled={page === 0} onClick={() => onPage(page - 1)}>
      {t('console.previousPage')}
    </button>
    <span>{t('console.page', { current: page + 1, total: pageCount })}</span>
    <button type="button" className="btn btn-secondary btn-sm" disabled={page >= pageCount - 1} onClick={() => onPage(page + 1)}>
      {t('console.nextPage')}
    </button>
  </nav>;
}
