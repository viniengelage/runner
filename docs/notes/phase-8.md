*[Leia em português](phase-8.pt-BR.md)*

# Phase 8: TypeScript SDK

> MVP version: client, handler and types. No npm build yet (the package exports the `.ts`, which Bun and bundlers consume directly).

## What it has

`sdks/typescript`, with no runtime dependencies:

- **`src/signature.ts`**: `sign`/`verify`, the same scheme as Go, checked against the same protocol test vector.
- **`src/client.ts`**: `enqueue`, `getJob`, `cancel`, `retry`, `schedule`, `unschedule`, `schedules`, `syncSchedules`, `setConcurrency`.
- **`src/handler.ts`**: a Fetch API handler that verifies, routes by queue and translates exceptions into status codes.
- **`examples/app.ts`**: producer and consumer in the same app, run against the real runner.

## Decisions

### The handler is `(Request) => Promise<Response>`

It is the Fetch API signature, which Bun, Deno, Hono, Next.js and Cloudflare Workers adopted. The SDK depends on no framework and needs no adapters. In Lastro, the worker process stops being a `boss.work` loop and becomes a `Bun.serve({ fetch: runner.handler({...}) })`.

### The error type decides the retry

The phase 3 contract is HTTP: `5xx` retries, `4xx` does not. Whoever writes a handler should not have to think about status codes. The SDK translates:

```
return             → 204
PermanentError     → 422 (final failure)
RetryLaterError(s) → 503 + Retry-After: s
any throw          → 500 (retry with backoff)
```

The default is to **retry**, as in the runner: an unknown error is more often transient than a bug. To not retry, you have to say so explicitly.

### Queue without a handler: 503, not 404

In a gradual deploy, the old app instance may receive a job from a queue only the new one knows. With `404` (a 4xx), the runner would kill the job on the first attempt. With `503`, the job comes back and lands on a new instance. The price is that a wrong queue name only fails after `max_attempts`, with the message `no handler for queue X` in `last_error`.

### The client only retries what is safe to repeat

```ts
#call(method, path, body, safe)
```

Reads, `PUT`, `DELETE` and `enqueue` **with idempotencyKey** are retried on network errors and `5xx`. An `enqueue` without a key is not: if the response was lost, repeating it would create a second job (phase 5). The test `retries a 5xx only when the enqueue has an idempotency key` pins this down.

### End-to-end types

```ts
type Queues = { 'email.send': { to: string; template: 'welcome' | 'reminder' } };
const runner = createRunner<Queues>(...)
runner.enqueue('email.send', { to, template: 'promo' })  // compile error
runner.handler({ 'email.send': (p) => p.template })      // p has the right type
```

The same map serves the producer and the consumer, like Lastro's `QueuePayloads`. The runner still treats the payload as opaque JSON: the types exist only in the app. `examples/app.ts` has two `@ts-expect-error` that break `tsc` if the check stops working.

### `syncSchedules`

Lastro's `syncRoutines` calls `schedule` for each active routine and `unschedule` for the ones that disappeared. It became one call: everything with the `routine:` prefix becomes exactly the given list. The prefix protects the project's other schedules (`sweep:ai` is not deleted by a routine sync).

## End to end

`examples/app.ts --produce` against a local runner:

```
[email.send] attempt 1 failed: invalid address not-an-email
[email] welcome → ana@example.com (attempt 1)
[invoices.submit] attempt 1 failed: provider busy
[invoice] inv-42 submitted on attempt 2

 queue           | state     | attempts | err
 email.send      | completed |        1 |
 email.send      | failed    |        1 | app answered 422: invalid address not-an
 invoices.submit | completed |        2 |
```

Four `enqueue` calls produced three jobs: the second call for the welcome email used the same key and got the first job. The invalid address became `PermanentError`, `422` and a final failure with no retry. The invoice asked to wait 2 s (`RetryLaterError`) and went through on the second attempt.

## What was left out

- **Build and npm publishing** (ESM + `.d.ts` for Node without a bundler).
- **Idempotency helper** on the consumer side (for example, an adapter that writes `job.id` to a table in the same transaction).
- **Types generated from the protocol** (OpenAPI).
