# Exercises and walkthroughs

Each exercise takes 5 to 15 minutes. The answer, or what to expect, is right below.

## 1. The semaphore in practice

Run the server with concurrency 3:

```text
RUNNER_WORKER_CONCURRENCY=3 make dev
```

In the dashboard, fire "30 slow". How many lanes does the worker show? And the "Running" card?

*What to expect*: at most 3 lanes and "3 / 3". The queue shrinks 3 at a time.

## 2. Two instances

In another terminal:

```text
RUNNER_HTTP_ADDR=:8081 make dev
```

Fire a burst of 200. Do both workers show up on the timeline? Does any job show up in both?

*What to expect*: two workers, each with up to 10 lanes, splitting the queue. No repeated job: it is `SKIP LOCKED` between different processes.

## 3. SKIP LOCKED by hand

Do the two-`psql` experiment from chapter 9, with and without `SKIP LOCKED`.

*Extra question*: with `FOR UPDATE` without `SKIP LOCKED`, does the second terminal get the **same** job after the first one's `ROLLBACK`? And after a `COMMIT` that changed the state to `running`?

*Answer*: after the `ROLLBACK`, yes, because the job is still `pending`. After the `COMMIT` with `running`, Postgres re-evaluates `WHERE state = 'pending'` on the new version of the row, discards that row and may return **fewer** rows than the `LIMIT`.

## 4. Playing with the lab

In the Lab tab, run with 0 ms latency and then with 50 ms.

*What to expect*: with 0 ms, the differences shrink and the naive strategy duplicates less, because the window between `SELECT` and `UPDATE` is smaller. The window never reaches zero: with real network latency, the problem always shows up in production.

Now run with **1 worker**. The three strategies tie. Why?

*Answer*: without concurrency, there is no contention. Many concurrency bugs are invisible in development precisely because only one process exists there.

## 5. Isolated panic

Fire the "1 panic" preset together with a burst. Open the job that failed.

*What to expect*: `last_error = "panic: simulated panic"`. The other jobs carried on normally. The stack trace shows up in the server log.

## 6. Break the lock on purpose

In `internal/db/migrate.go`, replace `pg_advisory_lock(hashtext($1))` with `$1::text` and run:

```text
go test -count=5 ./internal/db/
```

*What to expect*: failures with `duplicate key value`. Undo the change afterwards.

## 7. The zombie

Reproduce the zombie job (chapter 12). Then answer: if you simply put back to `pending` every job that has been `running` for more than 1 minute, what could go wrong?

*Answer*: a legitimate job that takes 2 minutes would be picked up by another worker while the first one is still running it. That is why phase 4 uses a **heartbeat**: the criterion is not "how long it has been running", but "how long since the worker last showed signs of life".

## 8. Read the code

Open `internal/worker/worker.go` and answer:

1. What would happen if `freed` were created without capacity (`make(chan struct{})`)?
2. Why does `execute` receive `jobCtx`, and not `ctx`?

*Answers*:

1. Without a buffer, a non-blocking send (`select` with `default`) only works if the loop is stopped in the waiting `select` **at that exact instant**. A job that finishes while the loop is busy (in the middle of a `Claim`, for example) would lose the signal, and the slot would sit idle until the next poll. With capacity 1, the signal is kept until the loop goes back to waiting.
2. Because `ctx` is canceled on shutdown. The jobs need to keep running until they finish or until the timeout, so they use a separate context.
