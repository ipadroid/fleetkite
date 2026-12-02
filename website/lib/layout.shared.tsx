import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';
import { resolveLang } from '@/lib/i18n';

function Logo() {
  return (
    <>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img src="/fleetkite.svg" alt="FleetKite" width={28} height={28} />
      <span className="font-semibold tracking-tight">FleetKite</span>
    </>
  );
}

export function baseOptions(locale: string): BaseLayoutProps {
  const lang = resolveLang(locale);
  return {
    nav: {
      title: <Logo />,
      url: `/${lang}`,
    },
    githubUrl: 'https://github.com/ipadroid/fleetkite',
    links: [
      {
        type: 'main',
        text: lang === 'zh' ? '文档' : 'Docs',
        url: `/${lang}/docs`,
      },
      {
        type: 'main',
        text: lang === 'zh' ? '下载' : 'Download',
        url: `/${lang}/download`,
      },
      {
        type: 'main',
        text: lang === 'zh' ? '快速开始' : 'Get started',
        url: `/${lang}/docs/getting-started`,
      },
    ],
  };
}
