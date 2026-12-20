'use client';

import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { AlertCircle, ArrowUpRight, RefreshCw, Tag } from 'lucide-react';
import { download } from '@/lib/download-content';
import type { Lang } from '@/lib/i18n';
import { site } from '@/lib/seo';

export const LATEST_RELEASE_API =
  'https://api.github.com/repos/ipadroid/fleetkite/releases/latest';

const REQUEST_TIMEOUT_MS = 8000;

export type ReleaseData = {
  tagName: string;
  publishedAt: string | null;
  url: string;
  body: string;
};

export type ReleaseBlock =
  | { type: 'hr' }
  | { type: 'heading'; text: string }
  | { type: 'list'; items: string[] }
  | { type: 'paragraph'; text: string };

/**
 * 仅允许 http/https 协议的链接，避免 javascript: / data: 等不安全跳转。
 */
export function sanitizeReleaseUrl(raw: unknown, fallback: string): string {
  if (typeof raw !== 'string') return fallback;
  const trimmed = raw.trim();
  if (!trimmed) return fallback;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return parsed.toString();
    }
    return fallback;
  } catch {
    return fallback;
  }
}

/**
 * 校验并提取 GitHub latest release 接口响应。
 * 拒绝 draft、prerelease 或缺少 tag_name 的异常数据。
 */
export function parseLatestRelease(
  payload: unknown,
  releasesUrl: string = site.releases,
): ReleaseData | null {
  if (!payload || typeof payload !== 'object') return null;
  const record = payload as Record<string, unknown>;

  if (record.draft === true || record.prerelease === true) return null;
  if (typeof record.tag_name !== 'string') return null;

  const tagName = record.tag_name.trim();
  if (!tagName) return null;

  const publishedAt =
    typeof record.published_at === 'string' && record.published_at.trim()
      ? record.published_at.trim()
      : typeof record.created_at === 'string' && record.created_at.trim()
        ? record.created_at.trim()
        : null;

  const body = typeof record.body === 'string' ? record.body : '';
  const url = sanitizeReleaseUrl(record.html_url, releasesUrl);

  return { tagName, publishedAt, url, body };
}

/**
 * 按当前站点语言格式化 ISO 发布日期，非法日期返回 null。
 */
export function formatReleaseDate(iso: string | null, lang: Lang): string | null {
  if (!iso) return null;
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return null;
  try {
    return new Intl.DateTimeFormat(lang === 'zh' ? 'zh-CN' : 'en-US', {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      timeZone: 'UTC',
    }).format(date);
  } catch {
    return iso.slice(0, 10);
  }
}

/**
 * 将发布说明纯文本拆分为安全的结构化块，不解析任何 HTML 标签。
 */
export function parseReleaseBlocks(rawBody: string): ReleaseBlock[] {
  const normalized = rawBody.replace(/\r\n?/g, '\n');
  const lines = normalized.split('\n');
  const blocks: ReleaseBlock[] = [];
  let listItems: string[] = [];

  const flushList = () => {
    if (listItems.length > 0) {
      blocks.push({ type: 'list', items: listItems });
      listItems = [];
    }
  };

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line) {
      flushList();
      continue;
    }
    if (/^(?:---|\*\*\*|___)$/.test(line)) {
      flushList();
      if (blocks.length > 0 && blocks[blocks.length - 1].type !== 'hr') {
        blocks.push({ type: 'hr' });
      }
      continue;
    }
    const headingMatch = line.match(/^#{1,6}\s+(.+)$/);
    if (headingMatch) {
      flushList();
      blocks.push({ type: 'heading', text: headingMatch[1].trim() });
      continue;
    }
    const listMatch = line.match(/^[-*]\s+(.+)$/);
    if (listMatch) {
      listItems.push(listMatch[1].trim());
      continue;
    }
    flushList();
    blocks.push({ type: 'paragraph', text: line });
  }

  flushList();
  return blocks;
}

/**
 * 渲染行内安全纯文本：仅将合法的 http/https Markdown 链接渲染为 <a>，
 * 其余所有字符（含 HTML 标签、非安全协议）都作为文本节点输出。
 */
function renderInlineText(text: string): ReactNode[] {
  const pattern = /\[([^\]]+)\]\(([^)\s]+)\)/g;
  const nodes: ReactNode[] = [];
  let lastIndex = 0;
  let match: RegExpExecArray | null;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(text.slice(lastIndex, match.index));
    }
    const label = match[1];
    const safeUrl = sanitizeReleaseUrl(match[2], '');
    if (safeUrl) {
      nodes.push(
        <a
          key={`${match.index}-${safeUrl}`}
          href={safeUrl}
          target="_blank"
          rel="noopener noreferrer"
          className="text-fd-primary underline underline-offset-4 break-all hover:opacity-85"
        >
          {label}
        </a>,
      );
    } else {
      nodes.push(match[0]);
    }
    lastIndex = pattern.lastIndex;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }

  return nodes.length > 0 ? nodes : [text];
}

function ReleaseBody({ body, emptyLabel }: { body: string; emptyLabel: string }) {
  const blocks = parseReleaseBlocks(body);
  if (blocks.length === 0) {
    return <p className="text-sm leading-relaxed text-fd-muted-foreground">{emptyLabel}</p>;
  }

  return (
    <div className="space-y-3 text-sm leading-relaxed text-fd-muted-foreground break-words">
      {blocks.map((block, index) => {
        if (block.type === 'hr') {
          return <hr key={`hr-${index}`} className="border-fd-border" />;
        }
        if (block.type === 'heading') {
          return (
            <h3 key={`h-${index}`} className="text-sm font-semibold text-fd-foreground">
              {renderInlineText(block.text)}
            </h3>
          );
        }
        if (block.type === 'list') {
          return (
            <ul key={`ul-${index}`} className="list-disc space-y-1.5 pl-5">
              {block.items.map((item, itemIndex) => (
                <li key={`li-${index}-${itemIndex}`}>{renderInlineText(item)}</li>
              ))}
            </ul>
          );
        }
        return <p key={`p-${index}`}>{renderInlineText(block.text)}</p>;
      })}
    </div>
  );
}

type FetchState =
  | { status: 'loading'; release: null }
  | { status: 'live'; release: ReleaseData }
  | { status: 'fallback'; release: null };

export function ReleaseNotes({ lang }: { lang: Lang }) {
  const c = download[lang].releaseNotes;
  const fallbackBody = c.fallback.lines.join('\n');

  // 静态导出 HTML 默认渲染已记录的 v0.1.0 摘要（不标为最新），挂载后再动态拉取最新版。
  const [state, setState] = useState<FetchState>({ status: 'fallback', release: null });
  const [hasAttempted, setHasAttempted] = useState(false);

  const requestIdRef = useRef(0);
  const controllerRef = useRef<AbortController | null>(null);

  const fetchLatest = useCallback(async () => {
    const requestId = requestIdRef.current + 1;
    requestIdRef.current = requestId;

    controllerRef.current?.abort();
    const controller = new AbortController();
    controllerRef.current = controller;

    const timeoutId = window.setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS);

    setState({ status: 'loading', release: null });
    setHasAttempted(true);

    try {
      const response = await fetch(LATEST_RELEASE_API, {
        signal: controller.signal,
        headers: {
          Accept: 'application/vnd.github+json',
        },
        cache: 'no-store',
      });

      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }

      const payload: unknown = await response.json();
      const parsed = parseLatestRelease(payload, site.releases);
      if (!parsed) {
        throw new Error('Invalid release payload');
      }

      if (requestIdRef.current === requestId) {
        setState({ status: 'live', release: parsed });
      }
    } catch {
      if (requestIdRef.current === requestId) {
        setState({ status: 'fallback', release: null });
      }
    } finally {
      window.clearTimeout(timeoutId);
      if (requestIdRef.current === requestId) {
        controllerRef.current = null;
      }
    }
  }, []);

  useEffect(() => {
    void fetchLatest();
    return () => {
      requestIdRef.current += 1;
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, [fetchLatest]);

  const isLive = state.status === 'live';
  const isLoading = state.status === 'loading';
  const activeTag = isLive ? state.release.tagName : c.fallback.tagName;
  const activeDate = formatReleaseDate(
    isLive ? state.release.publishedAt : c.fallback.publishedAt,
    lang,
  );
  const activeUrl = isLive ? state.release.url : c.fallback.url;
  const activeBody = isLive ? state.release.body : fallbackBody;

  return (
    <section
      aria-labelledby="release-notes-heading"
      className="mt-12 rounded-2xl border bg-fd-card p-4 sm:p-5"
    >
      <div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 id="release-notes-heading" className="text-lg font-medium">
            {c.title}
          </h2>
          <p className="mt-1 text-sm leading-relaxed text-fd-muted-foreground">{c.subtitle}</p>
        </div>

        <span
          className={
            isLive
              ? 'inline-flex w-fit shrink-0 items-center gap-1.5 rounded-full border border-fd-primary/30 bg-fd-primary/10 px-2.5 py-1 text-xs font-medium text-fd-primary'
              : 'inline-flex w-fit shrink-0 items-center gap-1.5 rounded-full border bg-fd-muted px-2.5 py-1 text-xs font-medium text-fd-muted-foreground'
          }
        >
          <Tag className="size-3.5" aria-hidden />
          {isLoading ? c.loadingLabel : isLive ? c.latestBadge : c.fallbackBadge}
        </span>
      </div>

      {state.status === 'fallback' && hasAttempted && (
        <div
          role="status"
          className="mt-4 flex items-start gap-2 rounded-lg border bg-fd-muted/60 px-3 py-2.5 text-xs leading-relaxed text-fd-muted-foreground"
        >
          <AlertCircle className="mt-0.5 size-4 shrink-0 text-fd-muted-foreground" aria-hidden />
          <span>{c.fallbackNotice}</span>
        </div>
      )}

      <div className="mt-4 rounded-xl border bg-fd-background/60 p-4">
        {isLoading ? (
          <p className="text-sm leading-relaxed text-fd-muted-foreground" aria-live="polite">
            {c.loadingLabel}
          </p>
        ) : (
          <>
            <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1.5">
              <span className="font-mono text-sm font-semibold text-fd-foreground break-all">
                {activeTag}
              </span>
              {activeDate && (
                <span className="text-xs text-fd-muted-foreground">
                  {c.publishedPrefix} {activeDate}
                </span>
              )}
            </div>
            <ReleaseBody body={activeBody} emptyLabel={c.emptyBody} />
          </>
        )}
      </div>

      <div className="mt-4 flex flex-wrap items-center gap-3 text-sm">
        <a
          href={activeUrl}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex items-center gap-1 font-medium text-fd-primary underline underline-offset-4 hover:opacity-85"
        >
          {c.viewRelease}
          <ArrowUpRight className="size-3.5" aria-hidden />
        </a>

        <a
          href={site.releases}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex items-center gap-1 text-fd-muted-foreground underline underline-offset-4 hover:text-fd-foreground"
        >
          {c.viewAllReleases}
          <ArrowUpRight className="size-3.5" aria-hidden />
        </a>

        {state.status === 'fallback' && hasAttempted && (
          <button
            type="button"
            onClick={() => void fetchLatest()}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border bg-fd-background px-3 py-1 text-xs font-medium text-fd-foreground transition-colors hover:bg-fd-accent sm:ml-auto"
          >
            <RefreshCw className="size-3.5" aria-hidden />
            {c.retry}
          </button>
        )}
      </div>
    </section>
  );
}
