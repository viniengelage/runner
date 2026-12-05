import Link from 'next/link';
import { DynamicCodeBlock } from 'fumadocs-ui/components/dynamic-codeblock';

const code = `const runner = createRunner<Queues>({ url, apiKey, signingSecret });

// enqueue: now, at a date, without duplicates
await runner.enqueue('invoices.remind', { invoiceId: 42 }, {
  runAt: new Date('2026-12-12T09:00:00-03:00'),
  idempotencyKey: 'invoice:42:remind',
});

// run: the runner calls your app over signed HTTP
Bun.serve({
  fetch: runner.handler({
    'invoices.remind': async ({ invoiceId }, job) => {
      const inv = await job.step.run('load', () => loadInvoice(invoiceId));
      await job.step.run('email', () => sendReminder(inv));
    },
  }),
});`;

const copy = {
  pt: {
    title: 'Jobs em segundo plano com um binário e um Postgres',
    lead: 'Filas, retries, cron, limites de concorrência e fluxos duráveis para os seus apps. Self-hosted, sem Redis nem broker, e com um protocolo HTTP que qualquer linguagem segue.',
    start: 'Primeiros passos',
    how: 'Como funciona',
    features: [
      ['Retries que funcionam', 'Backoff exponencial com jitter, Retry-After, falhas finais e um dead letter para rever no painel.', 'guides/receive'],
      ['Agendar para depois', 'runAt, delayMs e cron com fuso horário, sem disparo duplicado entre instâncias.', 'guides/schedule'],
      ['Limites globais', 'Concorrência por fila e por chave e rate limit, somando todas as instâncias.', 'guides/limits'],
      ['Fluxos duráveis', 'step.run e step.sleep: um job longo sobrevive a falhas e deploys sem refazer o que terminou.', 'guides/steps'],
      ['Sem duplicar', 'Idempotency keys para o mesmo pedido e dedup keys para pedidos parecidos.', 'guides/deduplication'],
      ['Painel e métricas', 'Jobs ao vivo, tentativas, passos e limites editáveis; /metrics para o Prometheus.', 'operations/dashboard'],
    ],
  },
  en: {
    title: 'Background jobs with one binary and a Postgres',
    lead: 'Queues, retries, cron, concurrency limits and durable workflows for your apps. Self-hosted, no Redis or broker, and an HTTP protocol any language can follow.',
    start: 'Get started',
    how: 'How it works',
    features: [
      ['Retries that work', 'Exponential backoff with jitter, Retry-After, final failures and a dead letter to review in the dashboard.', 'guides/receive'],
      ['Schedule for later', 'runAt, delayMs and cron with time zones, never fired twice across instances.', 'guides/schedule'],
      ['Global limits', 'Per-queue and per-key concurrency and rate limits, counted across all instances.', 'guides/limits'],
      ['Durable workflows', 'step.run and step.sleep: a long job survives failures and deploys without redoing finished work.', 'guides/steps'],
      ['No duplicates', 'Idempotency keys for the same request and dedup keys for similar ones.', 'guides/deduplication'],
      ['Dashboard and metrics', 'Live jobs, attempts, steps and editable limits; /metrics for Prometheus.', 'operations/dashboard'],
    ],
  },
} as const;

export default async function HomePage({ params }: PageProps<'/[lang]'>) {
  const { lang } = await params;
  const t = copy[lang === 'pt' ? 'pt' : 'en'];
  const docs = `/${lang}/docs`;
  return (
    <main className="flex flex-1 flex-col">
      <section className="mx-auto grid w-full max-w-6xl gap-10 px-6 py-16 lg:grid-cols-2 lg:items-center lg:py-24">
        <div className="flex flex-col gap-6">
          <h1 className="text-4xl font-bold leading-tight tracking-tight md:text-5xl">
            {t.title}
          </h1>
          <p className="text-lg text-fd-muted-foreground">
            {t.lead}
          </p>
          <div className="flex flex-wrap gap-3">
            <Link href={`${docs}/getting-started`} className="rounded-lg bg-fd-primary px-5 py-2.5 font-medium text-fd-primary-foreground">
              {t.start}
            </Link>
            <Link href={`${docs}/how-it-works`} className="rounded-lg border px-5 py-2.5 font-medium">
              {t.how}
            </Link>
          </div>
        </div>
        <div className="min-w-0 text-sm">
          <DynamicCodeBlock lang="ts" code={code} />
        </div>
      </section>
      <section className="mx-auto grid w-full max-w-6xl gap-4 px-6 pb-24 sm:grid-cols-2 lg:grid-cols-3">
        {t.features.map(([title, text, href]) => (
          <Link key={href} href={`${docs}/${href}`} className="rounded-xl border bg-fd-card p-5 transition-colors hover:bg-fd-accent">
            <h2 className="mb-2 font-semibold">{title}</h2>
            <p className="text-sm text-fd-muted-foreground">{text}</p>
          </Link>
        ))}
      </section>
    </main>
  );
}
