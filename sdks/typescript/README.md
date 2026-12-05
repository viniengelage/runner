*[Leia em português](README.pt-BR.md)*

# runner-sdk (TypeScript)

Client and handler for the [runner](../../README.md). It implements the [protocol](../../docs/protocol.md); any language can do the same without an SDK.

Works on Bun, Node 18+, Deno and edge runtimes (Cloudflare Workers): it only uses the Fetch API and Web Crypto, with no dependencies.

## Usage

```ts
import { createRunner, PermanentError, RetryLaterError } from 'runner-sdk';

type Queues = {
  'email.send': { to: string; template: 'welcome' | 'reminder' };
  'invoices.submit': { invoiceId: string };
};

const runner = createRunner<Queues>({
  url: 'http://localhost:8080',
  apiKey: process.env.RUNNER_API_KEY!,             // runner project create <slug>
  signingSecret: process.env.RUNNER_SIGNING_SECRET!, // runner project secret <slug>
});
```

### Enqueue

```ts
await runner.enqueue('email.send', { to, template: 'welcome' }, {
  idempotencyKey: `welcome:${userId}`, // repeating the call returns the same job
  maxAttempts: 5,
  delayMs: 60_000,                      // or runAt: new Date(...)
});
```

With `idempotencyKey`, the client also retries network errors and `5xx` on its own. Without a key it does not retry: if the response was lost, repeating would create a second job.

### Receive

```ts
Bun.serve({
  port: 3000,
  fetch: runner.handler({
    'email.send': async (payload, job) => {
      await sendEmail(payload, { signal: job.signal });
    },
    'invoices.submit': async ({ invoiceId }, job) => {
      if (await alreadySubmitted(job.id)) return;          // idempotent by job id
      const r = await provider.submit(invoiceId);
      if (r.status === 429) throw new RetryLaterError(30); // 503 + Retry-After: 30
      if (r.status === 400) throw new PermanentError(r.message); // 422: no retry
    },
  }),
});
```

| The handler | Response | The runner |
|---|---|---|
| returns | `204` | `completed` |
| throws `PermanentError` | `422` | `failed`, no retry |
| throws `RetryLaterError(s)` | `503` + `Retry-After` | tries again in `s` seconds |
| throws any other error | `500` | tries again with backoff |
| queue without a handler | `503` | tries again (in a gradual deploy, the new version may not have arrived yet) |
| invalid signature | `401` | nothing runs |

`runner.handler()` returns `(req: Request) => Promise<Response>`: it works with `Bun.serve`, Hono (`app.post('/jobs', (c) => handle(c.req.raw))`), Next.js routes and `Deno.serve`.

**The same job can arrive more than once, even at the same time** (timeout, retry, a runner instance that dies). Use `job.id` as the idempotency key, backed by a guarantee from your database (`UNIQUE`), before effects that cannot repeat.

### Durable steps

A long job becomes a sequence of steps. Each step runs once and has its result stored in the runner; if something fails, or the app restarts, only the step that failed runs again:

```ts
'report.build': async ({ officeId }, job) => {
  const rows = await job.step.run('fetch', () => loadRows(officeId));
  await job.step.run('charge', () => billing.charge(officeId, rows.length));
  await job.step.sleep('cool-down', 24 * 3600_000);   // does not hold a worker
  await job.step.run('follow-up', () => remind(officeId));
},
```

- Ids unique within the job and stable across deploys. Renaming a step of a flow in progress makes it run again.
- Code outside `step.run` runs on every call: side effects only inside steps.
- Results go through JSON (a `Date` comes back as a string); up to 1 MiB each.
- `job.attempt` counts the attempts of the current step; `maxAttempts` applies per step.
- `Promise.all` with several steps works, but runs one step per call, in sequence.

### Cron and queues

```ts
await runner.schedule('report:daily', { queue: 'email.send', cron: '0 8 * * 1-5', timezone: 'America/Sao_Paulo', payload: {...} });
await runner.unschedule('report:daily');

// all schedules with the prefix become exactly these: creates/updates and deletes the rest
await runner.syncSchedules('routine:', routines.map((r) => [`routine:${r.id}`, { queue: 'routine.run', cron: r.cron, payload: { routineId: r.id } }]));

await runner.setConcurrency('invoices.submit', 2); // at most 2 at the same time, across all instances

// only the fields passed change; null removes the limit
await runner.configureQueue('ai.generate', {
  keyConcurrency: 1,                          // 1 per concurrencyKey at a time
  rateLimit: { limit: 60, periodMs: 60_000 }, // at most 60 started per minute
});
await runner.enqueue('ai.generate', { officeId: 42 }, { concurrencyKey: 'office:42' });
```

## Migrating from pg-boss

| pg-boss | runner-sdk |
|---|---|
| `boss.send(q, data, { retryLimit: 3, retryDelay: 5, expireInSeconds: 600 })` | `runner.enqueue(q, data, { maxAttempts: 4, retryDelayMs: 5000, timeoutMs: 600_000 })` |
| `boss.sendAfter(q, data, opts, date)` | `runner.enqueue(q, data, { runAt: date })` |
| `boss.schedule(q, cron, data, { tz, key })` | `runner.schedule(key, { queue: q, cron, timezone: tz, payload: data })` |
| `getSchedules` + `unschedule` in a loop | `runner.syncSchedules(prefix, wanted)` |
| `singletonKey` (+ `singletonSeconds`) | `{ dedupKey }` (+ `dedupWindowMs`) |
| `boss.work(q, { localConcurrency: 2 }, fn)` | `runner.setConcurrency(q, 2)` + `runner.handler({ [q]: fn })` (the limit is **global**, not per process) |
| `throw` to retry | `throw` (500); `PermanentError` to not retry |
| `boss.work` pulls jobs (worker process) | the runner calls your app over HTTP: the "worker" becomes a `Bun.serve` |

Differences that matter:

- **retryLimit counts retries, maxAttempts counts attempts**: `retryLimit: 3` = `maxAttempts: 4`.
- **Backoff is always exponential with jitter.** There is no fixed delay.
- **One job per request.** pg-boss's `batchSize` does not exist: the runner controls concurrency.

## Example and tests

```sh
bun test                       # unit tests (no runner)
bunx tsc --noEmit              # types
bun examples/app.ts --produce  # against a local runner (see the file header)
```
