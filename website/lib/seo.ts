import type { Metadata } from 'next';
import { i18n } from '@/lib/i18n';

/**
 * Everything that describes the site to a crawler lives here: the canonical
 * host, the copy that goes into titles and descriptions, and the JSON-LD the
 * pages embed. Pages only decide *which* path they are; this file decides how
 * that path is described, so a domain rename is a one-line change.
 */
export type Locale = 'zh' | 'en';

export const locales = i18n.languages as readonly Locale[];

export const site = {
  url: 'https://fleetkite.pages.dev',
  name: 'FleetKite',
  github: 'https://github.com/ipadroid/fleetkite',
  releases: 'https://github.com/ipadroid/fleetkite/releases',
} as const;

/** hreflang values. Chinese pages are Simplified Chinese, hence zh-CN. */
export const hreflang: Record<Locale, string> = { en: 'en', zh: 'zh-CN' };

export const copy: Record<Locale, { title: string; description: string; keywords: string[] }> = {
  zh: {
    title: 'FleetKite — 轻量原生的 SSH 桌面工作台与无 Agent 批量运维工具',
    description:
      'FleetKite 是一款轻量原生、全本地加密的跨平台 SSH 桌面工作台与无 Agent 批量运维工具。终端、SFTP、批量只读巡检、安全体检、可视化剧本编排与差异预检都在一个窗口里，桌面端与单文件 CLI 共用同一核心引擎。',
    keywords: [
      'SSH 客户端',
      'SSH 终端',
      'SFTP 客户端',
      '批量运维',
      '无 Agent 运维',
      'Ansible 替代',
      '剧本编排',
      '差异预检',
      '安全体检',
      'MCP 服务器',
      '运维自动化',
      'FleetKite',
    ],
  },
  en: {
    title: 'FleetKite — a native SSH workbench with agentless batch operations',
    description:
      'FleetKite is a lightweight, native, fully local-encrypted cross-platform SSH workbench and agentless batch operations tool. Terminal, SFTP, read-only host inspection, security audits, visual playbook authoring and diff previews live in one window; the desktop app and the single-file CLI share one engine.',
    keywords: [
      'SSH client',
      'SSH terminal',
      'SFTP client',
      'batch operations',
      'agentless automation',
      'Ansible alternative',
      'playbook authoring',
      'diff preview',
      'security audit',
      'MCP server',
      'ops automation',
      'FleetKite',
    ],
  },
};

export function absolute(path: string): string {
  return new URL(path, site.url).toString();
}

/** `/zh` for the home page, `/en/docs/terminal` for a doc page. */
export function localePath(lang: Locale, path = ''): string {
  return `/${lang}${path === '/' ? '' : path}`;
}

/**
 * Canonical plus hreflang. `path` is the locale-independent part (`''` for the
 * home page, `/docs/x` for a doc page). Only pass locales whose page exists:
 * a hreflang pointing at a 404 is worse than no hreflang.
 */
export function alternates(
  lang: Locale,
  path = '',
  available: readonly Locale[] = locales,
): NonNullable<Metadata['alternates']> {
  const languages: Record<string, string> = {};
  for (const l of available) languages[hreflang[l]] = absolute(localePath(l, path));
  languages['x-default'] = absolute(localePath('zh', path));
  return { canonical: absolute(localePath(lang, path)), languages };
}

/** Image alt text: the brand once, not "FleetKite — FleetKite — ...". */
function ogAlt(title: string): string {
  return title.startsWith(site.name) ? title : `${site.name} — ${title}`;
}

export function openGraph(
  lang: Locale,
  path: string,
  title: string,
  description: string,
  type: 'website' | 'article' = 'website',
): NonNullable<Metadata['openGraph']> {
  const shared = {
    url: absolute(localePath(lang, path)),
    siteName: site.name,
    locale: lang === 'zh' ? 'zh_CN' : 'en_US',
    alternateLocale: [lang === 'zh' ? 'en_US' : 'zh_CN'],
    title,
    description,
    images: [
      {
        url: '/og.png',
        width: 1200,
        height: 630,
        alt: ogAlt(title),
      },
    ],
  };

  return type === 'article'
    ? { ...shared, type: 'article' }
    : { ...shared, type: 'website' };
}

export function twitter(title: string, description: string): NonNullable<Metadata['twitter']> {
  return {
    card: 'summary_large_image',
    title,
    description,
    images: ['/og.png'],
  };
}

export const robots: NonNullable<Metadata['robots']> = {
  index: true,
  follow: true,
  googleBot: {
    index: true,
    follow: true,
    'max-image-preview': 'large',
    'max-snippet': -1,
  },
};
