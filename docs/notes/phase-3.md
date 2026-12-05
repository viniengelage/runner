*[Leia em português](phase-3.pt-BR.md)*

# Phase 3: retry, backoff, dead letter

## What's in it

- **Migration 0006**: `max_attempts`, `retry_delay_ms`, `timeout_ms` in `jobs`, the `cancelled` state and the `job_attempts` table.
- **`internal/worker/retry.go`**: `Backoff`, `Permanent` and the "retry or give up" decision.
- **`dispatch.HTTPError`** got `Retryable()` and `RetryAfter()`: the app's status decides.
- **API**: per-job options in `POST /v1/jobs`, `POST /v1/jobs/{id}/cancel` and `POST /v1/jobs/{id}/retry`.
- **Dashboard**: "waiting for retry" card, attempt history in the job detail, cancel and retry buttons.
- **`scripts/lab-retry.sh`**: five scenarios against the Bun receiver.

## The lifecycle now

```
pending ──▶ running ──▶ completed
   ▲           │
   └── retry ──┤
               ├──▶ failed      (dead letter)
               └──▶ cancelled
```

The detail that simplifies everything: **retry is not a new state**. The job goes back to `pending` with `run_at = now() + backoff`. The phase 1 claim already had `WHERE state = 'pending' AND run_at <= now()`, so the worker, the partial index and `SKIP LOCKED` stay the same. The `run_at` that existed "for phase 6" was useful earlier.

## Experiment 1: the thundering herd

`go test -run TestThunderingHerd -v ./internal/worker/`

The app went down and 1,000 jobs failed at the same instant. When do they come back?

```
no jitter    after attempt 1: spread over  1 slots of 100ms, peak 1000 jobs in one slot ████████████████████████████████████████
no jitter    after attempt 3: spread over  1 slots of 100ms, peak 1000 jobs in one slot ████████████████████████████████████████
equal jitter after attempt 1: spread over  5 slots of 100ms, peak  228 jobs in one slot █████████
equal jitter after attempt 3: spread over 20 slots of 100ms, peak   71 jobs in one slot ██
```

Without jitter, exponential backoff **does not help at all** against the herd: everyone waits exactly 1 s, then exactly 2 s, then 4 s. The app comes back, gets 1,000 requests in the same millisecond and goes down again. And this repeats every round.

With jitter, each job draws its own wait. On the third attempt, the peak drops from 1,000 to ~70 per 100 ms window. The draw gets wider with each attempt, because the interval doubles.

**Why "equal jitter" and not "full jitter"?** Full jitter draws between 0 and the exponential. It spreads more, but some jobs come back in 5 ms, practically without waiting. Equal jitter fixes half and draws the other half: it waits at least half of the exponential.

## Experiment 2: the app runs the job three times

`scripts/lab-retry.sh` (the runner uses a 1 s timeout)

| Scenario | The app | Result |
|---|---|---|
| 1-volta-sozinho | 503 on the first 2 attempts | `completed` on the 3rd |
| 2-sempre-fora | always 500 | `failed` after 3 attempts (dead letter) |
| 3-erro-do-pedido | 422 | `failed` on the 1st, **no retry** |
| 4-pede-para-esperar | 503 with `Retry-After: 3` | 2nd attempt **3 s later**, `completed` |
| 5-lento-demais | takes 1.5 s | ... |

Scenario 5 is the one for this phase:

```
runner:  5-lento-demais | failed | 3 | no answer within 1s (the app may still have run the job)

app:     → 5-lento-demais #1 started
         ✓ 5-lento-demais #1 done (but the runner had already hung up)
         → 5-lento-demais #2 started
         ✓ 5-lento-demais #2 done (but the runner had already hung up)
         → 5-lento-demais #3 started
         ✓ 5-lento-demais #3 done (but the runner had already hung up)
```

**The app did the work three times, and the runner records `failed`.** If it were an email, the customer got three. Retry, which should bring reliability, multiplied the side effect. It is the price of **at-least-once**: between losing a job and repeating it, the runner prefers to repeat.

Now with `IDEMPOTENT=1 scripts/lab-retry.sh`, the receiver keeps the `id`s it has already processed:

```
runner:  5-lento-demais | 2 | completed

app:     → 5-lento-demais #1 started
         ✓ 5-lento-demais #1 done (but the runner had already hung up)
         = 5-lento-demais #2 already done, skipping
```

Work done once, job `completed`. This is the honest form of "exactly-once": **at-least-once delivery + idempotent processing** on the receiving side. The runner cannot solve this alone, and that is why the protocol says `id` is the app's idempotency key.

A detail of the idempotent receiver: if the retry arrives **while the first attempt is still running**, it answers `503 Retry-After: 2`, not `409`. A `409` is `4xx` and would be treated as a final failure. Choosing the right status is part of the contract.

In Lastro, the `Map` becomes a table (or a `processed_job_id UNIQUE` column) written **in the same transaction** as the work. If it were written afterwards, a crash between the work and the write would repeat the effect.

## What the lab showed by accident: polling limits precision

In the first run, with `retry_delay_ms: 300`, the waits should have been 150–300 ms and then 300–600 ms. They all came out as **0.5 s**:

```
1-volta-sozinho | 2 | failed    | 0.51
1-volta-sozinho | 3 | completed | 0.51
```

With the queue empty, the worker only looks at the database every `RUNNER_POLL_INTERVAL` (500 ms). A job with `run_at` 150 ms from now is only seen on the next poll. Scheduling has the **resolution of the polling**. With a 1 s base, the right pattern shows up (1.0 s and then 2.0 s), rounded up by the poll.

Two ways out, for future phases: the worker computes the next `run_at` and wakes up at that time, or `LISTEN/NOTIFY` (phase 10). For jobs retrying in seconds, 500 ms of imprecision does not matter; for cron (phase 6) it is worth remembering.

## How the worker decides

```go
switch {
case err == nil:
    Complete
case job.Attempts < job.MaxAttempts && retryable(err):
    Retry(delay = the app's Retry-After, or Backoff)
default:
    Fail  // dead letter
}
```

`retryable` asks the error itself. In Go, any error in the chain (`errors.As`) that has a `Retryable() bool` method answers; without the method, the answer is "yes". `HTTPError` answers based on the status; `worker.Permanent(err)` wraps any error to say "no".

It is an **interface defined by the user, not by the implementer**: the `worker` package declares `interface{ Retryable() bool }` inside the function, and `dispatch` does not know it exists. In TypeScript it would be a type guard (`'retryable' in err`), but checked by the compiler.

## The history in the same operation

`Complete`, `Retry` and `Fail` write the job and the attempt in a single statement:

```sql
WITH j AS (
  UPDATE jobs SET state = $3, ... WHERE id = $1 AND worker = $2 AND state = 'running'
  RETURNING id, attempts, worker, started_at
)
INSERT INTO job_attempts (...) SELECT ... FROM j
```

If the `UPDATE` matches no row (the job was cancelled while running), the `INSERT` inserts nothing either, and `RowsAffected() == 0` tells the worker: `result discarded`. There is no way for the job and the history to disagree, because they are not two operations.

## What was left out

- **A worker that dies midway**: the job stays `running` forever. Phase 4.
- **Cancelling by interrupting the in-flight call**: requires notifying another instance. Phase 10.
- **Per-queue configuration** (`max_attempts` defaults per queue): for now it is per job; the SDK can set per-queue defaults.
- **Cleanup of `job_attempts`**: it grows without limit.
