'use client';
import Link from 'fumadocs-core/link';
import { useI18n } from 'fumadocs-ui/contexts/i18n';
import type { ComponentProps } from 'react';

/**
 * A link that stays inside the current language.
 *
 * The documents are written once and served under every locale, so a link
 * written as `/docs/plugins` would leave the Chinese site for a path that
 * only exists in English. Prefixing the locale keeps the reader on the page
 * they asked for; a link that already names the locale is left alone.
 */
export function LocaleLink({ href, ...props }: ComponentProps<typeof Link>) {
  const { locale } = useI18n();

  const resolved = locale && href?.startsWith('/') && !href.startsWith(`/${locale}/`) && href !== `/${locale}`
    ? `/${locale}${href}`
    : href;

  return <Link href={resolved} {...props} />;
}
