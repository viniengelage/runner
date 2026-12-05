*[Leia em português](006-retry.pt-BR.md)*

# 006: Retry with backoff, jitter and dead letter

**Date:** 2026-12-04

## Context

In phase 2 every failure was final. But most failures are transient: the app restarting, a timeout, a rate limit. And the runner never knows whether a "real" failure happened: a timeout can hide a job that ran (phase 2).

## Decision

- **Retry is not a state**: the job goes back to `pending` with `run_at` in the future. The claim already filtered `run_at <= now()`, so the same partial index and the same query work. `failed` becomes final (the dead letter).
- **Exponential backoff with "equal jitter"**: waits between `base × 2^(n-1) / 2` and `base × 2^(n-1)`, capped at 1 h. The fixed half avoids near-immediate retries (the problem with full jitter); the random half spreads the herd.
- **The error decides whether a retry is worth it.** Errors are retryable by default; an error that implements `Retryable() bool` can say no. For HTTP: `5xx`, `408`, `429`, timeout and network errors retry; other `4xx` are final. The app controls this through the status it returns.
- **The app's `Retry-After` beats the backoff.** The app is the one that knows when it will be ready.
- **Per-job options** (`max_attempts`, `retry_delay_ms`, `timeout_ms`), not per queue. They cover what Lastro uses from pg-boss without a queue configuration table, which may come later as a default.
- **`job_attempts`**: one row per attempt, written in the same statement that changes the job (a `WITH ... UPDATE ... INSERT`). The job keeps only the last attempt; the history shows what happened.
- **Cancel does not interrupt** an attempt in progress, it only discards the result and prevents retries. Interrupting would require notifying the right worker in another instance (phase 10, `LISTEN/NOTIFY`).

## Why

- At-least-once is the most that can be guaranteed; retry is what turns "at least once" into "almost always works", and the app's idempotency (protocol) closes the gap.
- Using the HTTP status as the signal requires nothing new from the app: it is what any framework already returns.

## Known limits

- **Scheduling precision is the polling interval** (500 ms with an empty queue). A retry set for 150 ms from now goes out within 500 ms. Phase 10 (`LISTEN/NOTIFY`) or waking the worker at the next `run_at` solve it.
- **A job canceled while running holds the slot** until the HTTP call ends.
- **`job_attempts` grows without limit.** Archiving and cleaning up old jobs is a future topic, together with the bloat of the `jobs` table.
