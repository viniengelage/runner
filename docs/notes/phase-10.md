*[Leia em português](phase-10.pt-BR.md)*

# Phase 10: real time and metrics

> Reduced version: notifications between instances, dashboard over SSE and `/metrics`. No percentile latency in the dashboard, no tracing.

## What it has

- **`internal/notify`**: the hub that announces "job ready" (workers fetch right away) and "something changed" (the dashboard refreshes).
- **Workers wake up** on the notification (`worker.Config.Wake`). Polling (`RUNNER_POLL_INTERVAL`) stays, but only as a fallback.
- **Dashboard over SSE**: `GET /api/events` sends `changed` at most every 250 ms. The dashboard only fetches data when an event arrives, or every 10 s to update "2 s ago". Without the stream, it falls back to 1 s polling.
- **`GET /metrics`** in Prometheus format, written by hand (`internal/metrics`). With `RUNNER_METRICS_TOKEN`, it requires `Authorization: Bearer <token>`.
- **Migration 0012**: partial index on `failed` jobs, so the dead letter metric does not scan the table.

## The experiment: NOTIFY inside the transaction

The obvious way is a trigger on `jobs` that calls `pg_notify` when a job becomes ready. Measured with 16 goroutines enqueueing and consuming 3,000 jobs:

```
triggers in the database      enqueue     claim+complete
none                          12,900/s    2,870/s
job ready notification         7,300/s    2,600/s
ready + "something changed"    7,400/s    2,230/s
```

The "ready" notification alone cut enqueue throughput by 43%. `NOTIFY` goes into a global queue, and Postgres serializes the commit of every transaction that notified: 16 parallel enqueues become 16 commits in a line.

**The solution**: no `NOTIFY` inside the job's transaction.

1. **On the same instance**, the `Store` publishes to the hub after the commit. The workers and the dashboard of that same process get it right away, without going through the database.
2. **For the other instances**, each topic sends at most one `pg_notify` every 25 ms ("ready") or 250 ms ("changed"), in its own tiny transaction. That is at most 44 commits with the lock per second per instance, against one per job.
3. **Ready without a write**: a retry or a job with `run_at` in the future becomes ready without anyone writing anything. Whoever schedules it arms a timer to notify on time (up to 10 minutes; beyond that, polling is enough).

Each instance listens on its own connection, outside the pool, and reconnects with backoff. The `NOTIFY` payload carries the schema and the hub id: several runners can share the same database (the tests do this), and each ignores the others' notifications and its own.

`go test -run 'TestNewJobsWakeWorkers|TestRetryWakesWhenDue' -v ./internal/worker/`, with polling at **1 hour**:

```
same instance        job ran 13 ms after the enqueue
other instance       job ran 28 ms after the enqueue (via NOTIFY)
no hub               did not run in 2 s (it would wait the hour)
300 ms retry         second attempt ~210 ms after the first (the backoff has jitter)
```

## Metrics

| Metric | Type | Source |
|---|---|---|
| `runner_job_attempts_total{queue,outcome}` | counter | this instance: `completed`, `retried`, `failed`, `discarded` |
| `runner_job_duration_seconds{queue}` | histogram | this instance, from claim to result |
| `runner_worker_busy`, `runner_worker_capacity` | gauge | this instance |
| `runner_jobs{project,queue,state}` | gauge | database: ready, running and final failures |
| `runner_jobs_scheduled{project,queue}` | gauge | database: pending jobs that are not due yet |
| `runner_queue_oldest_ready_seconds{project,queue}` | gauge | database: how long the oldest ready job has been waiting |

The database metrics only read states with a partial index (`pending`, `running`, `failed`), so collection stays cheap with millions of completed jobs. Every instance reports the same database metrics: in Prometheus, use `max by (project, queue)`, not `sum`.

Alerts worth having:

```promql
# the queue is falling behind: the oldest ready job has been waiting for more than 5 min
max by (project, queue) (runner_queue_oldest_ready_seconds) > 300
# final failures increasing
max by (project, queue) (runner_jobs{state="failed"}) - max by (project, queue) (runner_jobs{state="failed"} offset 1h) > 0
```

## What was left out

- The dashboard still shows throughput per window, without p50/p95 duration. The `/metrics` histogram already has that data for Grafana.
- `LISTEN` requires a session connection. Behind PgBouncer in *transaction* mode, the listener receives nothing. In that case the runner keeps working, just at the polling pace.
