import Link from 'next/link';
import {
  Boxes,
  ClipboardList,
  Terminal,
  Workflow,
  type LucideIcon,
} from 'lucide-react';
import { landing } from '@/lib/landing-content';
import { resolveLang } from '@/lib/i18n';

const icons: Record<(typeof landing.zh.features)[number]['icon'], LucideIcon> = {
  terminal: Terminal,
  inventory: Boxes,
  playbook: Workflow,
  cli: ClipboardList,
};

export function Landing({ lang }: { lang: string }) {
  const l = resolveLang(lang);
  const c = landing[l];

  return (
    <main className="flex-1">
      <section className="relative isolate overflow-hidden px-4 pt-20 pb-10 text-center">
        {/* The same blue the app icon is built from, as a soft wash behind
            the headline. */}
        <div
          aria-hidden
          className="pointer-events-none absolute -top-32 left-1/2 -z-10 h-96 w-[52rem] -translate-x-1/2 rounded-full bg-fd-primary/12 blur-3xl"
        />
        <span className="mb-6 inline-block rounded-full border bg-fd-secondary px-3.5 py-1.5 text-sm font-medium text-fd-secondary-foreground">
          {c.badge}
        </span>
        <h1 className="mx-auto max-w-3xl text-4xl font-semibold tracking-tight text-balance sm:text-6xl">
          {c.title}
        </h1>
        <p className="mx-auto mt-6 max-w-3xl text-lg leading-relaxed text-balance text-fd-muted-foreground">
          {c.subtitle}
        </p>
        <div className="mt-9 flex flex-wrap items-center justify-center gap-3">
          <Link
            href={`/${l}/docs/getting-started`}
            className="rounded-lg border bg-fd-background px-6 py-2.5 font-medium transition-colors hover:bg-fd-accent"
          >
            {c.start}
          </Link>
          <Link
            href={`/${l}/download`}
            className="rounded-lg bg-fd-primary px-6 py-2.5 font-medium text-fd-primary-foreground transition-opacity hover:opacity-90"
          >
            {c.install}
          </Link>
        </div>
      </section>

      <section className="relative isolate mx-auto max-w-5xl px-4 py-16">
        <h2 className="mb-10 text-center text-2xl font-semibold tracking-tight">
          {c.featuresTitle}
        </h2>
        <div className="grid gap-4 sm:grid-cols-2">
          {c.features.map((f) => {
            const Icon = icons[f.icon];
            return (
              <div
                key={f.title}
                className="group rounded-2xl border bg-fd-card p-5 shadow-[inset_0_1px_0_rgba(255,255,255,0.05)] transition-colors hover:border-fd-primary/30"
              >
                <div className="mb-4 flex size-10 items-center justify-center rounded-xl bg-fd-primary/10 ring-1 ring-fd-primary/20 transition-colors group-hover:bg-fd-primary/15">
                  <Icon className="size-5 text-fd-primary" />
                </div>
                <h3 className="mb-1.5 font-medium">{f.title}</h3>
                <p className="text-sm leading-relaxed text-fd-muted-foreground">{f.body}</p>
              </div>
            );
          })}
        </div>
      </section>

      <section className="mx-auto max-w-5xl px-4 py-16">
        <h2 className="mb-10 text-center text-2xl font-semibold tracking-tight">
          {c.stepsTitle}
        </h2>
        <ol className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {c.steps.map((s, index) => (
            <li key={s.title} className="rounded-2xl border bg-fd-card p-5">
              <span className="mb-3 inline-flex size-7 items-center justify-center rounded-full bg-fd-primary/10 text-sm font-semibold text-fd-primary">
                {index + 1}
              </span>
              <h3 className="mb-1.5 font-medium">{s.title}</h3>
              <p className="text-sm leading-relaxed text-fd-muted-foreground">{s.body}</p>
            </li>
          ))}
        </ol>
      </section>

      <section className="mx-auto max-w-3xl px-4 py-16">
        <p className="text-lg leading-relaxed">{c.about}</p>
      </section>

      <section className="mx-auto max-w-3xl px-4 py-16">
        <h2 className="mb-8 text-center text-2xl font-semibold tracking-tight">{c.faqTitle}</h2>
        <div className="space-y-6">
          {c.faq.map((item) => (
            <div key={item.q} className="rounded-2xl border bg-fd-card p-5">
              <h3 className="mb-2 font-medium">{item.q}</h3>
              <p className="text-sm leading-relaxed text-fd-muted-foreground">{item.a}</p>
            </div>
          ))}
        </div>
      </section>

      <footer className="mx-auto max-w-5xl px-4 py-12 text-center text-sm text-fd-muted-foreground">
        <p>
          {c.footer.copyright} · {c.footer.platforms}
        </p>
      </footer>
    </main>
  );
}
