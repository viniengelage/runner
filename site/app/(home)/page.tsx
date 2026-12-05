import Link from 'next/link';
import { DynamicCodeBlock } from 'fumadocs-ui/components/dynamic-codeblock';

const code = `const runner = createRunner<Queues>({ url, apiKey, signingSecret });

// enfileirar: para agora, para uma data, sem duplicar
await runner.enqueue('invoices.remind', { invoiceId: 42 }, {
  runAt: new Date('2026-12-12T09:00:00-03:00'),
  idempotencyKey: 'invoice:42:remind',
});

// executar: o runner chama o seu app por HTTP, assinado
Bun.serve({
  fetch: runner.handler({
    'invoices.remind': async ({ invoiceId }, job) => {
      const inv = await job.step.run('load', () => loadInvoice(invoiceId));
      await job.step.run('email', () => sendReminder(inv));
    },
  }),
});`;

const features = [
  ['Retries que funcionam', 'Backoff exponencial com jitter, Retry-After, falhas finais e um dead letter para rever no painel.', '/docs/guias/receber'],
  ['Agendar para depois', 'runAt, delayMs e cron com fuso horário, sem disparo duplicado entre instâncias.', '/docs/guias/agendar'],
  ['Limites globais', 'Concorrência por fila e por chave e rate limit, somando todas as instâncias.', '/docs/guias/limites'],
  ['Fluxos duráveis', 'step.run e step.sleep: um job longo sobrevive a falhas e deploys sem refazer o que terminou.', '/docs/guias/passos'],
  ['Sem duplicar', 'Idempotency keys para o mesmo pedido e dedup keys para pedidos parecidos.', '/docs/guias/deduplicacao'],
  ['Painel e métricas', 'Jobs ao vivo, tentativas, passos e limites editáveis; /metrics para o Prometheus.', '/docs/operacao/painel'],
] as const;

export default function HomePage() {
  return (
    <main className="flex flex-1 flex-col">
      <section className="mx-auto grid w-full max-w-6xl gap-10 px-6 py-16 lg:grid-cols-2 lg:items-center lg:py-24">
        <div className="flex flex-col gap-6">
          <h1 className="text-4xl font-bold leading-tight tracking-tight md:text-5xl">
            Jobs em segundo plano com um binário e um Postgres
          </h1>
          <p className="text-lg text-fd-muted-foreground">
            Filas, retries, cron, limites de concorrência e fluxos duráveis para os seus apps. Self-hosted, sem Redis nem broker, e com um
            protocolo HTTP que qualquer linguagem segue.
          </p>
          <div className="flex flex-wrap gap-3">
            <Link href="/docs/comecar" className="rounded-lg bg-fd-primary px-5 py-2.5 font-medium text-fd-primary-foreground">
              Primeiros passos
            </Link>
            <Link href="/docs/como-funciona" className="rounded-lg border px-5 py-2.5 font-medium">
              Como funciona
            </Link>
          </div>
        </div>
        <div className="min-w-0 text-sm">
          <DynamicCodeBlock lang="ts" code={code} />
        </div>
      </section>
      <section className="mx-auto grid w-full max-w-6xl gap-4 px-6 pb-24 sm:grid-cols-2 lg:grid-cols-3">
        {features.map(([title, text, href]) => (
          <Link key={href} href={href} className="rounded-xl border bg-fd-card p-5 transition-colors hover:bg-fd-accent">
            <h2 className="mb-2 font-semibold">{title}</h2>
            <p className="text-sm text-fd-muted-foreground">{text}</p>
          </Link>
        ))}
      </section>
    </main>
  );
}
