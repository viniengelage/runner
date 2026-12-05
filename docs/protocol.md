# runner ↔ app protocol

This is the contract between the runner and the app that executes the jobs. It is the product: the TypeScript SDK is only the first client, and any language that follows this document works.

> Version 1. New fields (such as `steps`) are additive: an app that does not know them keeps working. Changing the format of the signature or of existing fields is a breaking change.

## Overview

```
app ──POST /v1/jobs (API key)──▶ runner ──writes──▶ Postgres
                                   │
                    worker claims the job (SKIP LOCKED)
                                   │
app ◀──POST <endpoint> (signed)────┘
    └── 2xx = completed · other status, network error or timeout = failed
```

Each project has **one endpoint** (`runner project endpoint <slug> <url>`). All the project's queues go to it; the app decides what to do from the `queue` field.

## The request

```http
POST <endpoint>
Content-Type: application/json
User-Agent: runner
Runner-Job-Id: 01a242d7-a080-7c40-8815-32bb05628aa8
Runner-Attempt: 1
Runner-Signature: t=1733300000,v1=9b35f372...

{
  "id": "01a242d7-a080-7c40-8815-32bb05628aa8",
  "queue": "emails",
  "attempt": 1,
  "payload": { "to": "ana@exemplo.com" },
  "created_at": "2026-12-04T17:56:00.123-03:00"
}
```

| Field | |
|---|---|
| `id` | Job ID. **It is the app's idempotency key**: the same job can arrive more than once (see below). |
| `queue` | Queue name, as it was enqueued. |
| `attempt` | Starts at 1 and goes up on each retry. With steps, it counts the attempts of the current step. |
| `payload` | The JSON sent in `POST /v1/jobs`, with its content unchanged. |
| `created_at` | When the job was enqueued. |
| `steps` | Only in jobs with [steps](#durable-steps): the completed ones, `{"<id>": {"result": ...}}`. |

## The response

| The app answers | The runner does |
|---|---|
| `2xx` | `completed`. The body is ignored. |
| `2xx` with `Runner-Step` | A new step finished: it stores it and calls again (see below). |
| `5xx`, `408`, `429` | **Retryable** failure: tries again with backoff, up to `max_attempts`. |
| Other `4xx` | **Final** failure, no retry. This is how the app says "this request will never work" (invalid payload, deleted record). |
| `3xx` | Final failure. **Redirects are not followed.** |
| Nothing within the timeout | Retryable, with `no answer within ...`. The app may have done the work. |
| Connection error (DNS, refused, TLS) | Retryable. |

`last_error` stores `app answered <status>: <first 1 KB of the body>`, and each attempt is recorded in `job_attempts`.

### Retry-After

If the app answers with `Retry-After` (in seconds, `120`, or an HTTP date), the runner waits that long instead of the backoff, up to a maximum of 1 hour. Use it for "I am overloaded, come back in 30 s" and for third-party rate limits.

### Backoff

Without `Retry-After`, the wait after attempt *n* is picked at random between `retry_delay_ms × 2^(n-1) / 2` and `retry_delay_ms × 2^(n-1)`, capped at 1 hour. With the default of 1 s: 0.5–1 s, 1–2 s, 2–4 s...

## Durable steps

A job can be a multi-step flow that survives failures, deploys and long waits without redoing what already finished (decision 011). An app that does not use steps changes nothing.

On each call, the envelope carries the steps already completed in `steps`. The app skips those (it uses the stored result), runs **the first new step** and answers:

```http
HTTP/1.1 200 OK
Runner-Step: 1
Content-Type: application/json

{"id": "charge", "result": {"charged": 3}}
```

The runner stores the step and calls again right away, now with `charge` in `steps`. To sleep, `{"id": "cool-down", "sleep_until": "2026-12-06T08:00:00Z"}`: the job goes back to the queue at that time, without holding a worker, and the step appears in `steps` with `"result": null` only after that time has passed. When all steps are done, the app answers `2xx` **without** the header, and the job becomes `completed`.

| Rule | |
|---|---|
| `id` | 1 to 255 characters, unique in the job and stable across deploys. |
| `result` | Any JSON, up to 1 MiB. Without `result`, it is `null`. |
| `result` and `sleep_until` | One or the other, never both. |
| Steps per job | Up to 1000. |
| Invalid report | Final failure: the same call would bring the same report. |
| The same `id` twice | The first result wins. |
| Failure in a step | Normal retry, but `attempt` and `max_attempts` count **per step**: each step has its own attempts. |

Code outside the steps runs on every call; effects that must not repeat go inside a step. A step can still run twice if the app dies after the effect and before answering (at least once, see below).

The shared test vector is in `internal/protocol/testdata/steps.json`.

## Options per job

In `POST /v1/jobs`, next to `queue` and `payload`:

| Field | Default | |
|---|---|---|
| `max_attempts` | `3` | Total attempts, including the first (1–100). |
| `retry_delay_ms` | `1000` | Backoff base (0–3600000). `0` retries immediately. |
| `timeout_ms` | `RUNNER_DISPATCH_TIMEOUT` | How long to wait for the response on each attempt (100–900000). |
| `idempotency_key` | none | Up to 255 characters. Repeating the request with the same key returns the original job (`200`, header `Idempotent-Replayed: true`) instead of creating another. Same key with a different queue or payload: `409`. Also accepted in the `Idempotency-Key` header. |
| `run_at` | now | RFC 3339. The job does not run before this (up to 1 year ahead; in the past = right away). |
| `delay_ms` | none | Shortcut for `run_at = now + delay`. Not together with `run_at`. |
| `dedup_key` | none | Up to 255 characters. While there is a job **in the same queue** with this key in `pending` or `running`, the request returns that job (`200`, header `Deduplicated: true`) instead of creating another. The payload can differ, and the key is free again when the job finishes. |
| `dedup_window_ms` | none | With `dedup_key`: also returns a job with the key created within the window, even if it already finished (cancelled ones do not count). 1000 ms to 1 year. This is "at most one per hour". |
| `concurrency_key` | none | Up to 255 characters. Groups jobs in the queue for its `key_concurrency` (see below). Comes back on the job as `concurrency_key`. |

**Idempotency × deduplication.** The `idempotency_key` protects against the *same request* arriving twice (network retry): it lasts forever, and a different payload is an error. The `dedup_key` merges *different requests* that do not each need a job ("recalculate the report for office 42" fired five times in a row). With both in the same request, deduplication is checked first.

Equivalence with pg-boss: `singletonKey` → `dedup_key`; `singletonSeconds` → `dedup_window_ms`; `retryLimit: 3` → `max_attempts: 4`; `retryDelay: 5` → `retry_delay_ms: 5000`; `expireInSeconds: 600` → `timeout_ms: 600000`. Backoff is always exponential.

## Schedules (cron)

```http
PUT /v1/schedules/{key}
{"queue": "reminders", "cron": "0 8 * * 1-5", "timezone": "America/Sao_Paulo", "payload": {...},
 "max_attempts": 3, "retry_delay_ms": 1000, "timeout_ms": 30000}
```

- Creates (`201`) or replaces (`200`) the schedule for the key. Repeating with the same definition changes nothing and does not delay the next run.
- `cron`: 5 fields (minute hour day month day-of-week) or `@hourly`, `@daily`... `timezone`: IANA name, default `UTC`.
- Each run is a regular job in the given queue, with the schedule's payload. Runs missed while the runner was down become **one** job, not several.
- `GET /v1/schedules`, `GET /v1/schedules/{key}`, `DELETE /v1/schedules/{key}` (`204`; jobs already created stay).
- Key: 1–255 characters among letters, digits, `.`, `_`, `:` and `-`.

## Limits per queue

```http
PUT /v1/queues/{name}
{"concurrency": 2, "key_concurrency": 1, "rate_limit": {"limit": 60, "period_ms": 60000}}
```

All of them apply **across all runner instances combined**:

| Field | |
|---|---|
| `concurrency` | At most N jobs of the queue running at the same time (1–10000). |
| `key_concurrency` | At most N running at the same time **per `concurrency_key`** (1–10000). Jobs without a key only respect the other limits. |
| `rate_limit` | At most `limit` jobs **started** every `period_ms` (`limit` 1–1000000, `period_ms` 1000–86400000). It is a token bucket: it accepts bursts of up to `limit` and refills gradually. Retries also spend tokens. |

Only the fields sent change; the others stay as they are. `null` removes that limit (`{"concurrency": null}`), and changing the `rate_limit` starts with a full bucket. The response and `GET /v1/queues` return `name`, `concurrency`, `key_concurrency`, `rate_limit`, `rate_period_ms` and `updated_at`. The queue does not need to exist beforehand: the configuration and the jobs only refer to it by name.

Across queues without limits, the runner claims jobs **in rotation**: the oldest of each queue, then the second of each one, and so on. A queue with 100 thousand jobs does not make another wait for them.

## States

```
pending ──▶ running ──▶ completed
   ▲           │
   └── retry ──┤ (retryable failure with attempts left: goes back with run_at in the future)
               ├──▶ failed      (no attempts left or final failure: the "dead letter")
               └──▶ cancelled   (POST /v1/jobs/{id}/cancel)
```

- `POST /v1/jobs/{id}/cancel`: for `pending` or `running` jobs. A running job **is not interrupted** (the HTTP call already went out), but the result is discarded and there is no retry.
- `POST /v1/jobs/{id}/retry`: for `failed` or `cancelled` jobs. Gives **one more attempt**, now.
- Outside these states, both answer `409`.

## Signature

```
Runner-Signature: t=<unix seconds>,v1=<hex(HMAC-SHA256(secret, "<t>.<body>"))>
```

To verify, the app:

1. Reads the **raw body**, before any `JSON.parse`. Reserializing changes whitespace and key order, and the signature does not match.
2. Splits `t` and the `v1` values from the header. There can be more than one `v1` (secret rotation): one match is enough.
3. Rejects if `|now - t| > 5 minutes`. This prevents **replay**: a captured request stops being valid.
4. Computes `HMAC-SHA256(secret, t + "." + body)` and compares it with a **constant-time comparison** (`timingSafeEqual`, `hmac.Equal`).
5. If it fails, answers `401` and runs nothing.

The secret is per project: `runner project secret <slug>`.

### Test vector

Every implementation must produce exactly this:

```
secret:  rs_test
t:       1733300000
body:    {"hello":"world"}
header:  t=1733300000,v1=9b35f37294880b680ba64870b54ef94b134dbdd7d8f14cf154d88e2992b3224e
```

```sh
echo -n '1733300000.{"hello":"world"}' | openssl dgst -sha256 -hmac rs_test -hex
```

Reference implementations: `internal/protocol` (Go) and `scripts/receiver.ts` (TypeScript).

## At least once delivery

The runner **cannot guarantee** that the job ran only once. The classic case: the app finished the work, but the response did not arrive (timeout, dropped connection). The runner records a retryable failure and **sends it again**.

The same applies when a runner instance dies or freezes in the middle of a job: another instance resends it after the lease (30 s), and the two deliveries can be **running at the same time** in the app.

So: **the app must treat `id` as an idempotency key**, with a guarantee from the database (`UNIQUE`, lock), not just a `SELECT` before acting, which does not protect against two simultaneous deliveries. Before irreversible side effects (sending an email, charging, issuing an invoice), check whether that `id` was already processed.

Other rules for the app:

- Answer fast. Long work must finish within the timeout; phase 4 brings heartbeat for long jobs.
- Watch for request cancellation (`req.signal` in Bun, `r.Context()` in Go) to stop working when the runner gives up.
