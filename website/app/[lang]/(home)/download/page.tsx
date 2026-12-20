import type { Metadata } from 'next';
import Link from 'next/link';
import { Download } from 'lucide-react';
import { ReleaseNotes } from '@/components/release-notes';
import { download } from '@/lib/download-content';
import { i18n, resolveLang } from '@/lib/i18n';
import { alternates, copy, openGraph, site, twitter } from '@/lib/seo';

export function generateStaticParams() {
  return i18n.languages.map((lang) => ({ lang }));
}

export async function generateMetadata({ params }: PageProps<'/[lang]/download'>): Promise<Metadata> {
  const { lang: raw } = await params;
  const lang = resolveLang(raw);
  const title = download[lang].title;

  return {
    title,
    description: download[lang].description,
    alternates: alternates(lang, '/download'),
    openGraph: openGraph(lang, '/download', title, download[lang].description),
    twitter: twitter(title, download[lang].description),
  };
}

export default async function Page({ params }: PageProps<'/[lang]/download'>) {
  const { lang: raw } = await params;
  const lang = resolveLang(raw);
  const c = download[lang];

  return (
    <main className="mx-auto w-full max-w-3xl flex-1 px-4 py-16">
      <h1 className="text-3xl font-semibold tracking-tight">{c.title}</h1>
      <p className="mt-3 leading-relaxed text-fd-muted-foreground">{c.description}</p>

      <Link
        href={site.releases}
        className="mt-6 inline-flex items-center gap-2 rounded-lg bg-fd-primary px-5 py-2.5 font-medium text-fd-primary-foreground transition-opacity hover:opacity-90"
      >
        <Download className="size-4" />
        {c.releases}
      </Link>

      <div className="mt-12 space-y-8">
        {c.platforms.map((platform) => (
          <section key={platform.id} className="rounded-2xl border bg-fd-card p-5">
            <h2 className="mb-3 text-lg font-medium">{platform.name}</h2>
            <ul className="mb-4 space-y-1">
              {platform.assets.map((asset) => (
                <li key={asset}>
                  <Link
                    href={`${site.releases}/latest/download/${asset}`}
                    className="font-mono text-sm text-fd-primary underline underline-offset-4"
                  >
                    {asset}
                  </Link>
                </li>
              ))}
            </ul>
            <ol className="list-decimal space-y-1.5 pl-5 text-sm leading-relaxed text-fd-muted-foreground">
              {platform.install.map((step) => (
                <li key={step}>{step}</li>
              ))}
            </ol>
          </section>
        ))}
      </div>

      <ReleaseNotes lang={lang} />

      <section className="mt-12 rounded-2xl border bg-fd-card p-5">
        <h2 className="mb-2 text-lg font-medium">{c.cliTitle}</h2>
        <p className="mb-4 text-sm leading-relaxed text-fd-muted-foreground">
          {c.cliDescription}
        </p>
        <pre className="overflow-x-auto rounded-lg border bg-fd-muted p-3 text-sm">
          <code>{c.cliCommand}</code>
        </pre>
      </section>

      <section className="mt-8 rounded-2xl border bg-fd-card p-5">
        <h2 className="mb-2 text-lg font-medium">{c.buildTitle}</h2>
        <p className="mb-4 text-sm leading-relaxed text-fd-muted-foreground">
          {c.buildDescription}
        </p>
        <pre className="overflow-x-auto rounded-lg border bg-fd-muted p-3 text-sm">
          <code>{c.buildSteps.join('\n')}</code>
        </pre>
      </section>
    </main>
  );
}
