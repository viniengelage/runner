// An app that both enqueues and runs jobs with the SDK. Run against a local runner:
//
//   KEY=$(go run ./cmd/runner project create example --endpoint http://localhost:3000/jobs)
//   RUNNER_API_KEY=$KEY RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret example) \
//     bun sdks/typescript/examples/app.ts
import { PermanentError, RetryLaterError, createRunner } from '../src/index.ts';

// One type map for producer and consumer: payloads are checked on both ends.
type Queues = {
  'email.send': { to: string; template: 'welcome' | 'reminder' };
  'invoices.submit': { invoiceId: string };
  'routine.run': { routineId: string };
};

const runner = createRunner<Queues>({
  url: process.env.RUNNER_URL ?? 'http://localhost:8080',
  apiKey: process.env.RUNNER_API_KEY!,
  signingSecret: process.env.RUNNER_SIGNING_SECRET!,
});

const sent = new Set<string>(); // in a real app: a table with a UNIQUE job id

Bun.serve({
  port: Number(process.env.PORT ?? 3000),
  fetch: runner.handler(
    {
      'email.send': async (p, job) => {
        // Idempotent by job id: a repeated delivery does not send twice.
        if (sent.has(job.id)) return;
        if (!p.to.includes('@')) throw new PermanentError(`invalid address ${p.to}`);
        sent.add(job.id);
        console.log(`[email] ${p.template} → ${p.to} (attempt ${job.attempt})`);
      },
      'invoices.submit': async (p, job) => {
        if (job.attempt === 1) throw new RetryLaterError(2, 'provider busy');
        console.log(`[invoice] ${p.invoiceId} submitted on attempt ${job.attempt}`);
      },
      'routine.run': async (p) => {
        console.log(`[routine] ${p.routineId} ran`);
      },
    },
    { onError: (e, job) => console.warn(`[${job.queue}] attempt ${job.attempt} failed: ${(e as Error).message}`) },
  ),
});
console.log('app listening');

if (process.argv.includes('--produce')) {
  await runner.setConcurrency('invoices.submit', 2);
  await runner.enqueue('email.send', { to: 'ana@example.com', template: 'welcome' }, { idempotencyKey: 'welcome:ana' });
  await runner.enqueue('email.send', { to: 'ana@example.com', template: 'welcome' }, { idempotencyKey: 'welcome:ana' }); // same job
  await runner.enqueue('email.send', { to: 'not-an-email', template: 'welcome' });
  await runner.enqueue('invoices.submit', { invoiceId: 'inv-42' }, { retryDelayMs: 500 });
  const r = await runner.syncSchedules('routine:', [
    ['routine:daily', { queue: 'routine.run', cron: '0 8 * * *', timezone: 'America/Sao_Paulo', payload: { routineId: 'daily' } }],
  ]);
  console.log(`produced 4 enqueue calls, schedules ${JSON.stringify(r)}`);

  // @ts-expect-error: 'template' must be 'welcome' | 'reminder'. Payloads are typed per queue.
  if (false) await runner.enqueue('email.send', { to: 'x', template: 'promo' });
  // @ts-expect-error: unknown queue.
  if (false) await runner.enqueue('email.sned', { to: 'x' });
}
