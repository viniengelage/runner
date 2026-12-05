*[Leia em português](integration.pt-BR.md)*

# Integration: how to put the runner into an app

> Guide written to be followed by an agent (or a person) integrating the runner into an existing app. Each step has **what to do**, **how to verify** and **what not to do**. The final section covers the concrete case of Lastro (`~/Projects/pbo`, on pg-boss today).
>
> Sources of truth, if anything here disagrees: [`docs/protocol.md`](protocol.md) (HTTP contract) and [`sdks/typescript/README.md`](../sdks/typescript/README.md) (SDK).

## 1. Mental model (read before changing code)

```
 app (producer)                    runner                          app (consumer)
 ──────────────                    ──────                          ──────────────
 runner.enqueue(q, payload) ──►  POST /v1/jobs  ──► jobs table
                                  worker takes the job (lease)
                                  POST <project endpoint> ──►     runner.handler({ [q]: fn })
                                  2xx → completed               ◄── 204
                                  5xx/408/429/timeout → retry   ◄── 500 / 503 + Retry-After
                                  other 4xx → failed            ◄── 422
```

- The runner **does not run app code**. It stores the job and calls the app over HTTP, with a signed request. The app's "worker" becomes an HTTP server.
- **Project** is the unit of isolation. Each project has an API key (`rk_...`, to enqueue), a signing secret (so the app can verify who is calling) and an endpoint (the URL that receives the jobs).
- **Delivery is at least once.** The same job can arrive twice, even at the same time (a timeout followed by a retry, or a runner instance that dies). The handler must be idempotent, and `job.id` is the key for that.

## 2. Invariants (MUST / NEVER)

| # | Rule | Why |
|---|---|---|
| I1 | **MUST** make every side effect of the handler idempotent, using `job.id` (a `UNIQUE` in the database or the provider's `Idempotency-Key`). | At-least-once delivery. The labs in phases 3 and 4 showed the job running 3 times without it. |
| I2 | **MUST** derive the `enqueue` `idempotencyKey` from what caused the job (`invoice:42:submit`), never from a random value generated on each call. | A random key deduplicates nothing. |
| I3 | **NEVER** expose the runner port (8080) to the internet without HTTPS in front. | The dashboard requires login (decision 010), but the password and the session cookie are only protected with TLS. Prefer an internal network or a tunnel. |
| I4 | **NEVER** publicly expose the endpoint that receives jobs without verifying the signature. `runner.handler` already verifies it, so do not build a handler by hand. | Anyone could trigger jobs. |
| I5 | **MUST** throw `PermanentError` for failures a retry will not fix (invalid payload, deleted record), and a plain error for the rest. | A plain error is retried up to `maxAttempts`. |
| I6 | **NEVER** make the handler wait longer than the job's `timeoutMs` (default `RUNNER_DISPATCH_TIMEOUT`, 30 s). Pass `job.signal` to `fetch` and check it in long loops. | When time runs out, the runner gives up and retries, but the handler keeps running. Together with I1, this avoids doing the work twice. |
| I7 | **MUST** keep the same `Queues` type map in the producer and the consumer. | The types only exist in the app: the runner treats the payload as opaque JSON. |
| I8 | **NEVER** create schedules with keys that collide across features. Use one prefix per feature (`routine:`, `sweep:`) and `syncSchedules(prefix, ...)`. | `syncSchedules` deletes everything under the prefix that is not in the list it receives. |

## 3. Prerequisites

- **Postgres 18+** (because of `uuidv7()`). It can be the app's own Postgres, in a separate schema (`RUNNER_SCHEMA`, default `runner`).
- **Runner image:** `docker build -t runner:<version> .` at the root of this repository (22 MB, distroless, nonroot). There is no registry configured yet.
- **SDK:** no npm for now. The SDK is in `sdks/typescript/src`, with no dependencies; see step 5.

## 4. Generic step by step

### Step 1: database

With the `postgres` role (or the DBA), once per environment:

```sql
CREATE ROLE app_runner LOGIN PASSWORD '...';
GRANT CONNECT ON DATABASE app TO app_runner;
CREATE SCHEMA runner AUTHORIZATION app_runner;
```

Owning the schema is enough: the runner creates and migrates its own tables, and does not need `CREATE` on the database. It does not read or write outside that schema.

**Verify:** `docker run --rm -e DATABASE_URL=postgres://app_runner:...@db:5432/app runner:<v> migrate` ends with `migration applied version=0010_queue_limits` (or no message at all, if it was already migrated). `serve` also migrates on startup, and several instances at the same time are safe thanks to an advisory lock.

### Step 2: compose service

```yaml
runner:
  image: runner:<version>
  restart: unless-stopped
  environment:
    DATABASE_URL: postgres://app_runner:${DB_RUNNER_PASSWORD:?}@db:5432/app
    # optional, with reasonable defaults (runner README)
    RUNNER_DISPATCH_TIMEOUT: 30s
  expose: ["8080"]          # internal network only (I3); no "ports:"
  depends_on:
    db: { condition: service_healthy }
```

The image already has a `HEALTHCHECK` (the `runner health` subcommand).

**Verify:** `docker compose ps runner` shows `healthy`.

### Step 3: project, key and secret

Once per environment:

```sh
docker compose run --rm runner project create app --endpoint http://worker:3001/jobs   # prints the API key, only once
docker compose run --rm runner project secret app                                       # prints the signing secret (can be read again)
docker compose run --rm runner project endpoint app http://worker:3001/jobs             # change the endpoint later
```

The API key is only shown at this moment. If you lose it, create a new project.

**Verify:** `curl -H "Authorization: Bearer $KEY" http://runner:8080/v1/queues`, from inside the network, responds `200`.

### Step 4: app variables

| Variable | Process | Value |
|---|---|---|
| `RUNNER_URL` | producer and consumer | `http://runner:8080` |
| `RUNNER_API_KEY` | whoever enqueues or schedules | output of `project create` |
| `RUNNER_SIGNING_SECRET` | whoever receives jobs | output of `project secret` |
| receiver port (e.g. `JOBS_PORT=3001`) | whoever receives jobs | must match the project endpoint |

### Step 5: SDK in the app

While there is no npm release: **copy `sdks/typescript/src/` into the app** as an internal package (e.g. `packages/runner-sdk/src/`), with a minimal `package.json`, and note at the top of the package README the source commit of this repository. It is five files, with no dependencies, and they use only the Fetch API and Web Crypto (no `node:`).

To update, copy again and run the SDK tests (`sdks/typescript/test/`, which you can copy too).

### Step 6: types and client

```ts
import { createRunner } from 'runner-sdk';

export type Queues = { 'email.send': EmailMessage /* ... */ };

export const runner = createRunner<Queues>({
  url: config.runner.url,
  apiKey: config.runner.apiKey,
  signingSecret: config.runner.signingSecret, // only in the consumer process
});
```

### Step 7: consumer

```ts
Bun.serve({
  port: config.runner.jobsPort,
  fetch: runner.handler(
    {
      'email.send': async (msg, job) => {
        await sendEmail(msg, { idempotencyKey: job.id, signal: job.signal }); // I1, I6
      },
    },
    { onError: (e, job) => console.warn(`[${job.queue}] attempt ${job.attempt} failed`, e) },
  ),
});
```

How the handler result maps to the HTTP response and the effect in the runner:

| Handler result | Response | Effect in the runner |
|---|---|---|
| returns | `204` | `completed` |
| throws `PermanentError` | `422` | `failed`, no retry |
| throws `RetryLaterError(s)` | `503` + `Retry-After` | tries again after `s` seconds |
| throws another error | `500` | tries again with exponential backoff and jitter |

**Verify:** enqueue a test job and watch the `runner.jobs` table (section 6) reach `completed` with `attempts = 1`.

### Step 8: producer

```ts
await runner.enqueue('email.send', msg, { maxAttempts: 6, idempotencyKey: `welcome:${userId}` });
```

- Without `idempotencyKey`, the SDK does **not** retry network errors, because repeating could create a duplicate job. With the key, it retries up to 2 times.
- A repeated key with the same payload returns the original job (`200`). With a different payload, it throws `RunnerError` with `code: 'idempotency_key_reused'` (`409`).

### Step 9: limits and cron (when migrating those queues)

```ts
await runner.setConcurrency('ai.task', 2);   // GLOBAL limit, summing all instances
await runner.syncSchedules('routine:', rows.map((r) => [`routine:${r.id}`, { queue: 'routine.run', cron: r.cron, timezone: TZ, payload: {...} }]));
await runner.schedule('sweep:invoices', { queue: 'invoices.sweep', cron: '* * * * *', timezone: TZ });
```

Both are idempotent, so they can run on every boot or in a periodic sync. A schedule with no change to `cron` and `timezone` keeps its `next_run_at`.

## 5. pg-boss translation

| pg-boss | runner |
|---|---|
| `boss.send(q, d, { retryLimit: N })` | `runner.enqueue(q, d, { maxAttempts: N + 1 })` (**attempts, not retries**) |
| `retryDelay: s`, `retryBackoff` | `retryDelayMs: s * 1000`. Backoff is always exponential with jitter; there is no fixed delay. |
| `expireInSeconds: s` | `timeoutMs: s * 1000` |
| `boss.sendAfter(q, d, o, date)` / `startAfter` | `{ runAt: date }` or `{ delayMs }` |
| `singletonKey` | `dedupKey`: one job per key in the queue while it waits or runs |
| `singletonKey` + `singletonSeconds` | `dedupKey` + `dedupWindowMs`: also counts the ones created within the window, even if already finished |
| (does not exist) | `idempotencyKey`: repeating the same request returns the same job, forever; a different payload is a `409` error |
| `boss.schedule(q, cron, d, { tz, key })` | `runner.schedule(\`prefix:${key}\`, { queue: q, cron, timezone: tz, payload: d })` |
| `getSchedules` + `unschedule` in a loop | `runner.syncSchedules(prefix, list)` |
| `boss.work(q, { localConcurrency: n })` | `runner.setConcurrency(q, n)`, which is **global** and not per process |
| `boss.work(q, { batchSize })` | does not exist: one job per request |
| job throws an error → retry | handler throws an error → retry; `PermanentError` to not retry |
| jobs in the `pgboss` schema | jobs in the `runner` schema (`jobs`, `job_attempts`, `schedules`, `queues`) |

## 6. Observe

The dashboard is at `http://runner:8080/` and requires login. Create the account with `docker compose exec runner runner user add <email>`; the generated password is shown only once. From the database:

```sql
-- state per queue in the last hour
SELECT queue, state, count(*) FROM runner.jobs WHERE created_at > now() - interval '1 hour' GROUP BY 1, 2 ORDER BY 1, 2;
-- recent final failures, with the reason
SELECT id, queue, attempts, last_error, finished_at FROM runner.jobs WHERE state = 'failed' ORDER BY finished_at DESC LIMIT 20;
-- attempt history of a job
SELECT attempt, worker, outcome, error, finished_at - started_at AS took FROM runner.job_attempts WHERE job_id = '<id>' ORDER BY attempt;
```

To give a `failed` job one more attempt, after fixing the cause: `runner.retry(id)` or `POST /v1/jobs/{id}/retry`.

## 7. Migrate without a big bang

1. Bring up the runner and the HTTP receiver **next to** pg-boss. No behavior changes yet.
2. Migrate **one queue**. Switch that queue's producer to `runner.enqueue` and keep the old `boss.work`, to drain what was already in the pg-boss queue.
3. Observe for a few days (section 6). The criterion is no unexpected `failed` and `attempts` staying at 1 for most jobs.
4. Remove the `boss.work` of the migrated queue when the pg-boss queue is empty.
5. Next queue.

**Rollback** of a queue: switch the producer back to `boss.send`. Jobs already in the runner finish normally, because the receiver stays up.

## 8. Known pitfalls

- **A queue without a handler responds `503`**, which is retryable (so jobs are not killed during a gradual deploy). A misspelled queue name only shows up as `failed` after `maxAttempts`, with `last_error: no handler for queue X`.
- **Cancelling does not interrupt the HTTP call already sent.** Its result is discarded.
- **Scheduling precision:** about 1 s for cron. A new job is picked up in milliseconds (notification between instances, phase 10); without the notification, within `RUNNER_POLL_INTERVAL` (2 s).
- **`job_attempts` grows without limit.** There is no automatic cleanup yet.
- **Clock:** the signature tolerates 5 minutes of difference between clocks. Beyond that, the receiver responds `401` and the job is retried until it fails.

---

## Appendix: Lastro (`~/Projects/pbo`)

State surveyed on 2026-12-04. Check again before acting, because the repository changes.

**Read first:** Lastro's `AGENTS.md` and `CONSTITUICAO.md`. Rules that affect this integration:
- only `packages/config` reads `process.env`;
- a new variable becomes a section in `packages/config/src/sections/`, goes into `PROCESSES`, `docs/infra/mapa-de-ligacao.md`, `docker-compose.yml` and `.env.example`;
- layers: `config` ← `queue` ← `core` ← `apps`;
- comments are the exception;
- technical decisions go in `docs/decisoes/NNN-nome.md`;
- before saying it works, run `format`, `lint`, `typecheck`, `test` and `smoke`.

### Where pg-boss is today

| File | Role |
|---|---|
| `packages/queue/src/index.ts` | `QUEUES`, `QueuePayloads`, `SEND_OPTIONS`, `sendJob`, `createBoss` |
| `apps/api/src/shared/queue.ts` | `enqueueEmail` (no `await`, with `retryLimit: 5` and `retryBackoff`) and `sendJobs` (the core's job sink) |
| `apps/worker/src/index.ts` | all `boss.work` and `boss.schedule` calls; `syncRoutines` |
| `infra/postgres/init/01-roles.sh` | creates `lastro_owner`, `lastro_app` and the `pgboss` schema. **Only runs when the volume is created.** |
| `docker-compose.yml` | `worker` service (`./lastro worker`), no exposed ports |

### Plan for the first queue: `email.send`

1. **Database:**
   - In `01-roles.sh`, create the `lastro_runner` role and the schema `runner AUTHORIZATION lastro_runner` (step 1), with the password from `DB_RUNNER_PASSWORD`. This covers new volumes.
   - For databases that already exist (dev and production), run the same SQL once by hand and document this step in the decision.
2. **Compose:**
   - Add the `runner` service (step 2) and `expose: ["3001"]` on `worker`.
   - The image source (build from `../runner`, or an image published on the server) is a **decision to confirm with the user**. The server uses Openship (Lastro decision 015).
3. **Config:**
   - Create the `runner` section in `packages/config/src/sections/runner.ts` with `RUNNER_URL` and `RUNNER_API_KEY`, and `RUNNER_SIGNING_SECRET` and `JOBS_PORT` only for the worker.
   - Put this section in `PROCESSES.api` and `PROCESSES.worker`.
   - Add placeholder values in `PLACEHOLDER_ENV`.
4. **SDK:** copy it into `packages/runner-sdk` (step 5) and import it in `packages/queue`. The `runner` lives in the `queue` package, next to `createBoss`, reusing `QueuePayloads` as the `Queues` map (I7).
5. **Producer:**
   - In `enqueueEmail`, replace `boss.send(...)` with `runner.enqueue(QUEUES.sendEmail, m, { maxAttempts: 6 })`, because `retryLimit: 5` equals 6 attempts.
   - Keep the call without `await` and the `.catch` (the response time must not reveal whether the email exists).
   - Idempotency key: there is no natural one (the same email can be resent on purpose), so it goes without a key.
6. **Consumer:**
   - In `apps/worker`, a `Bun.serve({ port: JOBS_PORT, fetch: runner.handler({ [QUEUES.sendEmail]: ... }) })`.
   - Idempotency (I1): pass `job.id` as the `Idempotency-Key` header to Resend in `sendWithResend` (`packages/emails/src/transports.ts`, which already accepts headers). **Confirm in the Resend documentation** whether the header is supported and for how long it is valid. Mailpit, in dev, ignores the header.
   - Keep `boss.work(QUEUES.sendEmail)` until the pg-boss queue is empty (section 7).
7. **Decision:** write `docs/decisoes/NNN-runner.md` in Lastro: why use the runner, how the schema and the database role are set up, the order in which queues migrate and the rollback.
8. **Verify:**
   - the verification commands in `AGENTS.md`;
   - an end-to-end test that triggers an email (e.g. an OTP) and sees it arrive in Mailpit;
   - in `runner.jobs`, the job `completed` with `attempts = 1`.

### Next queues (after a few stable days)

| Queue | How it migrates |
|---|---|
| `routine.run` + `routine.sync` | `syncRoutines` becomes `runner.syncSchedules('routine:', ...)`. The sync runs on a cron in the runner itself (`runner.schedule('sweep:routines', { queue: 'routine.sync', cron: '* * * * *' })`) or at worker boot. `DomainError` is still swallowed with a log, as today (no retry). |
| `ai.task` | `SEND_OPTIONS` → `{ maxAttempts: 4, retryDelayMs: 5000, timeoutMs: 600_000 }`. `localConcurrency: 2` → `setConcurrency('ai.task', 2)`. Today the handler throws when `runAiTask` returns `'retry'`, and that stays the same. |
| `invoices.submit` | `{ maxAttempts: 3, retryDelayMs: 10_000, timeoutMs: 120_000 }`, `setConcurrency(…, 2)`, `idempotencyKey: \`invoice:${invoiceId}:submit\``. If the NFS-e provider says to wait, use `RetryLaterError`. |
| `ai.sweep`, `invoices.sweep` | `runner.schedule('sweep:ai', ...)` and `runner.schedule('sweep:invoices', ...)` every minute, with `timezone: TIMEZONE`. |
| job sink (`setJobSink`) | `sendJob` uses `runner.enqueue` with the `SEND_OPTIONS` translated. Once that is done, `createBoss` can go. |
