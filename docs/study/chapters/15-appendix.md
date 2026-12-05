# Appendix: quick reference

## Environment variables

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | (required) | Postgres 18+ |
| `RUNNER_SCHEMA` | `runner` | Schema for the tables |
| `RUNNER_HTTP_ADDR` | `:8080` | HTTP address |
| `RUNNER_WORKER_CONCURRENCY` | `10` | Simultaneous jobs |
| `RUNNER_POLL_INTERVAL` | `500ms` | Poll with an empty queue |
| `RUNNER_SHUTDOWN_TIMEOUT` | `30s` | Wait on shutdown |

## Public API

```text
POST /v1/jobs
Authorization: Bearer rk_...
{"queue": "emails",
 "payload": {...}}
→ 201 + job

GET /v1/jobs/{id}
Authorization: Bearer rk_...
→ 200 + job | 404
```

## Simulated handler payload

```json
{"sleep_ms": 300,
 "fail": "reason",
 "panic": true}
```

All optional. With none of them, the job completes right away.

## Useful SQL in `make psql`

Jobs by state:

```sql
SELECT state, count(*)
FROM jobs GROUP BY 1;
```

Jobs stuck for more than 1 minute:

```sql
SELECT id, worker, started_at
FROM jobs
WHERE state = 'running'
  AND started_at < now() - interval '1 minute';
```

Average time in the queue and running, last minute:

```sql
SELECT
  avg(started_at - created_at) AS queued,
  avg(finished_at - started_at) AS running
FROM jobs
WHERE finished_at > now() - interval '1 minute';
```

Who is holding locks right now:

```sql
SELECT pid, locktype, mode, granted
FROM pg_locks
WHERE locktype IN ('advisory', 'tuple');
```

## Where everything is

| Subject | File |
|---|---|
| Startup and subcommands | `cmd/runner/main.go` |
| Configuration | `internal/config/config.go` |
| Migrations and advisory lock | `internal/db/migrate.go` |
| Projects and API keys | `internal/projects/projects.go` |
| Queue SQL and claim | `internal/queue/queue.go` |
| Dashboard queries | `internal/queue/stats.go` |
| Worker pool | `internal/worker/worker.go` |
| Simulated handler | `internal/worker/simulate.go` |
| `/v1` routes | `internal/httpapi/jobs.go` |
| `/api` routes | `internal/httpapi/manage.go` |
| Claim experiment | `internal/lab/claim.go` |
| Dashboard | `internal/dashboard/static/index.html` |
| Decisions | `docs/decisions/` |
| Phase notes | `docs/notes/` |

## Rebuilding this guide

```text
make study
```

Generates `dist/runner-study.epub` from `docs/study/`. For the Portuguese edition, run `scripts/build-study.sh pt-BR`, which generates `dist/runner-study.pt-BR.epub`.
