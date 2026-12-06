*[Leia em português](README.pt-BR.md)*

# runner

A self-hosted background job runner, inspired by trigger.dev, at a smaller scale: queues, retries, idempotency, scheduled tasks and a dashboard to follow it all. One Go binary and one Postgres.

Documentation: https://viniengelage.github.io/runner

It is also a study lab: every decision is in [`docs/decisions`](docs/decisions) and every phase has notes in [`docs/notes`](docs/notes). See the [roadmap](docs/roadmap.md).

## Running

Requires Go 1.27+ and Docker.

```sh
make dev     # starts Postgres, applies migrations and serves on :8080
echo -n "a-long-password" | go run ./cmd/runner user add you@company.com --password-stdin
open http://localhost:8080   # dashboard
make test    # tests (with -race)
make psql    # shell in the runner schema
```

## Install

- **Docker:** `ghcr.io/viniengelage/runner:<version>` (linux amd64 and arm64), with `DATABASE_URL` pointing to a Postgres.
- **Binary:** download the `.tar.gz` for your platform from the GitHub releases page; `runner version` confirms the version.
- **SDK:** `npm install runner-sdk` (or `bun add runner-sdk`).

How to publish a version: `docs/release.md`.

## Using

```sh
# creates a project pointing to your app and prints the API key (shown only once)
KEY=$(go run ./cmd/runner project create my-app --endpoint http://localhost:3000/jobs)

# example Bun app that verifies the signature and runs the jobs
RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret my-app) bun scripts/receiver.ts

curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue": "emails", "payload": {"sleep_ms": 300}}'

# with retry and timeout options (docs/protocol.md)
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue": "emails", "payload": {}, "max_attempts": 5, "retry_delay_ms": 5000, "timeout_ms": 60000}'

# safe to repeat: the same key returns the same job
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" -H "Idempotency-Key: invoice-42-submit" \
  -d '{"queue": "invoices", "payload": {"id": 42}}'

# 10 minutes from now
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" -d '{"queue": "emails", "payload": {}, "delay_ms": 600000}'

# cron: weekdays at 8am Brasília time
curl -X PUT localhost:8080/v1/schedules/daily-reminder -H "Authorization: Bearer $KEY" \
  -d '{"queue": "reminders", "cron": "0 8 * * 1-5", "timezone": "America/Sao_Paulo", "payload": {}}'

# at most 2 jobs from this queue at the same time, across all instances
curl -X PUT localhost:8080/v1/queues/invoices -H "Authorization: Bearer $KEY" -d '{"concurrency": 2}'

curl localhost:8080/v1/jobs/<id> -H "Authorization: Bearer $KEY"
curl -X POST localhost:8080/v1/jobs/<id>/cancel -H "Authorization: Bearer $KEY"
curl -X POST localhost:8080/v1/jobs/<id>/retry  -H "Authorization: Bearer $KEY"   # takes it out of the dead letter

scripts/demo.sh 200        # enqueues 200 varied jobs (some fail)
scripts/lab-retry.sh       # retry scenarios against a real app (IDEMPOTENT=1 to compare)
scripts/lab-crash.sh kill  # one instance dies mid-jobs; another recovers (or: pause)
scripts/lab-cron.sh        # three instances, one cron per minute: how many jobs are born?
scripts/lab-limit.sh 2     # queue limited to 2 with three instances: what is the peak?
```

The runner delivers each job with a signed `POST` to the project's endpoint: see the [protocol](docs/protocol.md). The special endpoint `simulate://` uses a fake handler that reads `sleep_ms`, `fail` and `panic` from the payload (it is what the dashboard and `demo.sh` use).

## TypeScript SDK

[`sdks/typescript`](sdks/typescript): typed client (enqueue, cron, limits) and a Fetch API handler that verifies the signature and routes by queue. It has a migration guide from pg-boss.

```ts
const runner = createRunner<Queues>({ url, apiKey, signingSecret });
await runner.enqueue('email.send', { to }, { idempotencyKey: `welcome:${userId}` });
Bun.serve({ fetch: runner.handler({ 'email.send': (p, job) => send(p) }) });
```

## Dashboard

At `http://localhost:8080/`: overview, jobs (with the attempt history and "Retry"), queues (with an editable limit), schedules and projects, in light and dark. The code is in `web/` (Preact, decision 009). To work on it: `cd web && bun run dev`, which rebuilds on every change, and `go run` serves the result. The old dashboard, with the labs, lives at `/lab.html`.

**Login:** accounts are created from the terminal (decision 010). Without `--password-stdin`, a password is generated and printed only once:

```sh
runner user add ana@empresa.com "Ana Souza"     # in Docker: docker compose exec runner runner user add ...
runner user add bia@empresa.com --role viewer   # read only: sees everything, changes nothing
runner user role bia@empresa.com operator       # operator: retries, cancels, changes limits
runner user password ana@empresa.com            # new password; ends open sessions
runner user list
runner user remove ana@empresa.com
```

## Metrics

`GET /metrics` in Prometheus format: attempts by outcome, duration, worker occupancy and, read from the database, ready jobs, running jobs, jobs with a final failure and the age of the oldest ready job. Set `RUNNER_METRICS_TOKEN` to require `Authorization: Bearer`. Details and suggested alerts: `docs/notes/phase-10.md`.

## Integrating into an app

[`docs/integration.md`](docs/integration.md): step by step (database, compose, project, SDK, producer, consumer), invariants, pg-boss translation and a plan for Lastro. Written to be followed by an agent.

## Configuration

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | — | Postgres 18+ |
| `RUNNER_SCHEMA` | `runner` | Schema that holds the tables. Lets you share an existing Postgres. |
| `RUNNER_HTTP_ADDR` | `:8080` | HTTP server address |
| `RUNNER_WORKER_CONCURRENCY` | `10` | Concurrent jobs per instance |
| `RUNNER_POLL_INTERVAL` | `2s` | Claim polling when the queue is empty. New jobs and retries wake the workers right away (phase 10); polling covers delays over 10 min and a dropped `LISTEN` |
| `RUNNER_METRICS_TOKEN` | empty | If set, `/metrics` requires `Authorization: Bearer <token>` |
| `RUNNER_LOG_LEVEL` | `info` | `debug` also logs every completed job |
| `RUNNER_PPROF_ADDR` | empty | If set (say `127.0.0.1:6060`), serves Go's profiler there, apart from the API (`bench/profile.sh`) |
| `RUNNER_SHUTDOWN_TIMEOUT` | `30s` | How long to wait for running jobs on shutdown |
| `RUNNER_DISPATCH_TIMEOUT` | `30s` | How long to wait for the app's response on each job |
| `RUNNER_LEASE_DURATION` | `30s` | How long a job belongs to a worker without a heartbeat. If the instance dies, its jobs go back to the queue after this. |
