*[Leia em português](phase-1.pt-BR.md)*

# Phase 1: queue and workers

## What's in it

- **Projects and API keys** (`internal/projects`). `runner project create <slug>` prints the key only once; the database stores only its SHA-256.
- **`jobs` table** (`migrations/0003_jobs.sql`) with state `pending → running → completed | failed`.
- **Public API**: `POST /v1/jobs` and `GET /v1/jobs/{id}`, authenticated with `Authorization: Bearer <key>`. A project cannot see another project's jobs (it answers `404`, not `403`, so it does not confirm the ID exists).
- **Worker pool** (`internal/worker`): takes jobs with `SKIP LOCKED` and runs each one in a goroutine, with a concurrency limit.
- **`Simulate` handler**: fakes work by reading `sleep_ms`, `fail` and `panic` from the payload. In phase 2 it is replaced by HTTP dispatch.

## The experiment: three ways to take a job

`go test -run TestClaimExperiment -v ./internal/queue/`

8 workers compete for 300 jobs, in batches of 5, with 10 ms of simulated latency inside each claim:

```
strategy                           time   claims  duplicates  empty polls  errors
naive (select, then update)       717ms     2400        2100            0       0
FOR UPDATE                        776ms      300           0            0       0
FOR UPDATE SKIP LOCKED            115ms      300           0            0       0
```

### 1. Naive: `SELECT`, then `UPDATE`

```sql
SELECT id FROM jobs WHERE state = 'pending' LIMIT 5;   -- workers A and B read the same 5
UPDATE jobs SET state = 'running' WHERE id = ANY(...); -- both "take" them
```

It is how almost everyone writes it the first time, and it is the **read-then-write** pattern: between the read and the write, another worker read the same thing. Result: **2,100 duplicate executions for 300 jobs**. In a real system, that would be repeated emails and double charges.

A bonus that actually showed up: in some runs Postgres reported a **deadlock** (`40P01`). Two `UPDATE`s lock the same rows in different orders, each waiting for the other, and Postgres kills one of them.

### 2. `FOR UPDATE`

```sql
WITH next AS (SELECT id ... LIMIT 5 FOR UPDATE)
UPDATE jobs ... FROM next ...
```

`FOR UPDATE` locks the rows it reads until commit. The duplicates are gone, but every worker tries the **same first 5 rows** and **waits** for whoever got there first. The 8 workers become a single-file line: correct, but serial. It is 7x slower than the next one.

### 3. `FOR UPDATE SKIP LOCKED`

The same, but whoever finds a locked row **skips to the next one** instead of waiting. Each worker takes a different batch, in parallel, without duplicates. It is what `queue.Store.Claim` uses.

> Want to see it up close? Open two `psql` sessions, run `BEGIN` and then `SELECT ... FOR UPDATE SKIP LOCKED LIMIT 1` in both: each one gets a different job. Without `SKIP LOCKED`, the second one blocks until the first one runs `COMMIT`.

### The index that goes with it

```sql
CREATE INDEX jobs_claim_idx ON jobs (run_at, id) WHERE state = 'pending';
```

It is a **partial index**: it only contains pending jobs. The table can have millions of completed jobs and the index stays the size of the current queue. It matches the claim's `WHERE` and `ORDER BY`, so Postgres reads only the first entries.

## How the pool works

```
          ┌──────────── fetch loop ───────────────┐
          │ free = free slots                      │
          │ Claim(free) ──▶ for each job:          │
          │                   take slot            │
          │                   go execute(job) ─────┼──▶ goroutine: handler → Complete/Fail → release slot → signal "freed"
          │ wait: ctx.Done | freed | poll          │
          └────────────────────────────────────────┘
```

- **Semaphore with a channel**: `slots := make(chan struct{}, N)`. Taking is sending, releasing is receiving. When it is full, `len(slots) == cap(slots)`. It is the idiomatic way to limit concurrency in Go.
- **Ask only for what it can run.** The claim asks for `free` jobs, not a fixed number. If it asked for more, the extras would sit `running` in the database with nobody executing them.
- **Wake up early.** When a job finishes, the `freed` channel wakes the loop right away, without waiting for the next 500 ms poll. If the batch came back full, it fetches again immediately.
- **One goroutine per job.** Goroutines cost a few KB, so creating one per job is cheap. What limits is the semaphore, not a fixed thread pool.

### Shutdown

1. `ctx` cancelled (Ctrl+C or `docker stop`): the loop stops fetching.
2. In-flight jobs run with **another context** (`context.WithoutCancel`), so they are not interrupted.
3. Waits up to `RUNNER_SHUTDOWN_TIMEOUT` (30 s). If it runs out, it cancels the jobs and exits.

### Panic

In Go, an unrecovered `panic` in **any** goroutine brings down the whole process, taking every other running job with it. `safeHandle` uses `recover()` to turn the panic into an error: the job becomes `failed` with `last_error = "panic: ..."` and the others carry on.

### errgroup

`serve` runs the API and the workers together with `errgroup`. If one breaks (port in use, for example), the group's context is cancelled and the other shuts down too. Neither keeps running alone.

## The hole left for phase 4

Run the server with `RUNNER_SHUTDOWN_TIMEOUT=1s`, enqueue `{"payload":{"sleep_ms":10000}}` and kill the process:

```
 state   | locked_by                         | finished_at
---------+-----------------------------------+-------------
 running | MacBook-...-96422-LBJPSN          |
```

The job stays `running` **forever**, tied to a worker that no longer exists. The same happens with `kill -9`, a power outage or OOM. Nothing in the system notices. Phase 4 solves this with **leases**: the worker rents the job for a while and has to renew it; if it stops renewing, someone else can take over.

## Small decisions

- **`state` as `text` + `CHECK`**, not an enum: new states will come (`retrying`, `cancelled`), and changing a `CHECK` is simpler than changing an enum.
- **SHA-256 for API keys**, not bcrypt: bcrypt exists for weak passwords chosen by people. A random key of 128+ bits has nothing to guess, and the lookup has to be by hash equality on every request.
- **`Complete`/`Fail` check the worker** (column `locked_by`, renamed to `worker` in migration 0004): today it is always true; with leases, a "zombie" worker that comes back after losing the job must not overwrite the result of whoever took over.
