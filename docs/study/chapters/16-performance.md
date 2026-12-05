# Performance: from the benchmark to a plan

This chapter starts from the numbers in `bench/` and turns them into a plan. For each improvement it says what to measure first, what to change, which test guards the change and what to study to understand it. The order is the order of work: measure, then the cheap fixes, then the ones that change the architecture.

## 1. Where we are

Same machine (Apple M4, 10 cores, 16 GB), Postgres 18 in Docker with the default config, 10 workers, 10,000 jobs, median of 3 rounds:

| | runner | graphile-worker | pg-boss | River | BullMQ |
|---|---|---|---|---|---|
| enqueue (jobs/s) | 4,488 | 4,815 | 3,372 | 5,935 | 31,339 |
| drain (jobs/s) | **1,836** | 4,698 | 7,739 | 8,151 | 14,427 |
| latency p50 (ms) | 2.3 | 1.3 | 1.6 | 1.6 | 1.0 |
| latency p99 (ms) | 6.1 | 3.0 | 3.8 | 3.3 | 2.1 |

Enqueue is in line with the other Postgres tools. Latency pays a ~1 ms HTTP round trip the others do not pay (they run the handler in the same process). Drain is the problem: 4 times slower than River and pg-boss.

## 2. What one drain run showed

One drain run of 10,000 jobs, looking at the database afterwards (`pg_stat_database`, `pg_stat_user_tables` and the rows themselves):

| Measure | Value | What it says |
|---|---|---|
| Handler time (`took` in the log) | ~1 to 1.6 ms | The HTTP call to the app and its answer |
| Cycle per slot | ~5.5 ms | 10 slots ÷ 1,800 jobs/s |
| Claims that got jobs | 2,006 | `count(DISTINCT (worker, started_at))`: `started_at = now()` is the transaction's start |
| Jobs per claim | ~5 | Out of 10 possible slots |
| Database commits | 48,711 | For 10,000 jobs |
| Commits accounted for | ~22,000 | 10,000 enqueues + 10,000 completes + 2,000 claims |
| HOT updates on `jobs` | 0 | Every state change rewrites every index |

Three conclusions, to be confirmed in step 0:

1. **HTTP is not the bottleneck.** Of 5.5 ms per cycle, ~1 ms is the handler. The other ~4.5 ms are claim, complete and waiting.
2. **The claim is serial.** An instance has a single fetch loop, and it runs one claim at a time. If each claim takes T ms and brings ~5 jobs, throughput cannot pass 5/T per instance. At 1,800 jobs/s, T ≈ 2.8 ms. This is Little's law (section 6).
3. **About 26,000 commits are unexplained.** Candidates: empty claims, the batched `pg_notify` from `notify.Hub`, more than one statement outside a transaction in enqueue. That is the first thing to find out.

## 3. The hot path, line by line

What happens to each job during a drain, and how many database round trips it costs:

```text
fetch loop (1 goroutine)             job goroutine
────────────────────────             ─────────────
BEGIN                         ─┐
SELECT managed queues          │ claim: 4 round trips,
  (EXISTS on jobs)             │ even with no limited queue at all
recursive CTE claimInTurns     │
COMMIT                        ─┘
                                     signed POST to the app (~1 ms)
                                     UPDATE jobs + INSERT job_attempts (1 trip)
                                     slog.Info("job completed")
                                     freed → wakes the loop
```

Where to look in the code:

- `internal/queue/claim.go`, `Claim`: the managed queues query runs on every claim, even when no queue has a limit. It runs an `EXISTS` on `jobs` for each queue. `claimInTurns` is a recursive CTE that lists the (project, queue) pairs before choosing.
- `internal/worker/worker.go`, `Run`: the loop only asks for `free` jobs, the number of free slots. Since jobs finish one at a time, it wakes with 1 or 2 free slots and makes small claims. On average, 5 out of 10.
- `internal/queue/queue.go`, `finish`: a fenced UPDATE (`worker` and `attempts`, decision 011) plus an INSERT into `job_attempts`, per job.
- `internal/dispatch/dispatch.go`, `New`: `&http.Client{}` without a `Transport` uses `http.DefaultTransport`, which keeps only **2** idle connections per host (`DefaultMaxIdleConnsPerHost`). With 10 workers talking to the same app, up to 8 connections are opened and closed every round.

## 4. The plan

Each step has a hypothesis, how to measure it, the change, the test that guards it and a target. Do one step at a time and run `bench/run.sh` before and after. An improvement the benchmark does not show does not go in.

### Step 0. Instrument (before changing anything)

Without this, the other steps are guesses.

- **pprof:** expose `net/http/pprof` behind a flag (`RUNNER_PPROF_ADDR`, localhost only). During a drain: `go tool pprof -http=: http://localhost:6060/debug/pprof/profile?seconds=5`. See how much CPU time goes to pgx, `encoding/json`, `crypto/hmac` and `log/slog`.
- **trace:** `curl -o trace.out localhost:6060/debug/pprof/trace?seconds=2` and `go tool trace trace.out`. This is what shows the fetch loop goroutine parked, waiting for the database.
- **pg_stat_statements:** turn it on in `compose.yml` (`command: postgres -c shared_preload_libraries=pg_stat_statements`), run `CREATE EXTENSION pg_stat_statements` and, after a drain, sort by `total_exec_time` and by `calls`. It answers where the 26,000 commits come from.
- **New metrics:** a histogram of claim duration and a counter of jobs per claim in `internal/metrics`. They are useful in production too, and feed the Resources screen (`design/exports/06-resources.png`).

Target: a table with the cost of each stage of the 5.5 ms cycle.

### Step 1. Reused HTTP connections

- **Hypothesis:** part of the handler's ~1 ms is TCP being opened and closed.
- **Measure:** during a drain, `netstat -an | grep 8096 | grep -c TIME_WAIT`. Hundreds or thousands confirm it.
- **Change:** a dedicated `http.Transport` with `MaxIdleConnsPerHost` at least `RUNNER_WORKER_CONCURRENCY` and an explicit `IdleConnTimeout`.
- **Test:** an `httptest.Server` test that counts new connections (`ConnState`) and fails if 100 jobs open more connections than the concurrency.
- **Target:** TIME_WAIT near zero and `took` going down.

### Step 2. Per-job logging

- **Hypothesis:** one `slog.Info` per job, with 6 attributes, costs CPU in the hot loop.
- **Measure:** the share of `log/slog` in pprof.
- **Change:** "job completed" moves to Debug. Failures, retries and discarded results stay at Info or above, because that is where the log helps.
- **Target:** only worth it if pprof shows more than ~5%.

### Step 3. A plain claim when there are no limits

- **Hypothesis:** without managed queues, the claim makes 4 round trips where 1 would do.
- **Change:** when no managed queue has due jobs, skip `BEGIN`, the queues query and `COMMIT`, and run `claimInTurns` as a single statement (autocommit). Two ways:
  1. keep "are there managed queues?" in memory, updated by `ConfigureQueue` and by the `notify.Changed` signal from other instances;
  2. fold the check into the statement itself.

  The first is faster; the second has no cache to go stale. Start with the second and measure.
- **Careful:** the semaphore's correctness depends on the fresh snapshot after the lock (the comment on `Claim`). The shortcut is only valid when *no* queue in the batch is managed.
- **Test:** the limit tests in `internal/queue/claim_test.go` must keep passing, and a new test makes sure a queue that *becomes* managed in the middle of a drain starts respecting its limit.
- **Target:** the claim from ~2.8 ms to under 1 ms.

### Step 4. Bigger claims (low watermark)

- **Hypothesis:** claims of 1 or 2 jobs waste the round trip.
- **Change:** the loop only fetches when free slots pass a mark (half the concurrency, say), or when it would otherwise go idle. More aggressive: a small local buffer of already claimed jobs, like graphile-worker's `localQueue` and River's producer.
- **Cost:** with a buffer, one instance holds jobs that another, idle one could run, and the lease counts from the claim, not from the start of the job. Keep the buffer small and the lease far from the limit.
- **Test:** with two instances and slow jobs, neither sits idle while the other holds buffered jobs beyond its concurrency (the `TestQueuesTakeTurns` pattern).
- **Target:** jobs per claim from 5 to near 10.

### Step 5. Batched completes

- **Hypothesis:** one UPDATE + INSERT per job is most of the remaining commits.
- **Change:** a "completer" gathers results for up to ~1 ms or N jobs and writes them in one statement: `UPDATE jobs ... FROM unnest($ids, $workers, $attempts)`, returning the ids that applied. This is what River does (batch completer) and what graphile-worker offers (`completeJobBatchDelay`).
- **Correctness:** the fence (decision 011) is still per row, because each `(id, worker, attempts)` triple is checked in the `WHERE`. If the process dies with results in the buffer, the jobs come back through the reaper and run again. At-least-once already allows that, but the window grows: write it down in `docs/notes/`.
- **Test:** the lost-lease test (a reaped job's result is discarded) must hold for a batch too: put a valid job and one whose `attempts` changed in the same batch, and only the valid one may apply. Turn the fence off and the test must break (the AGENTS.md rule).
- **Target:** commits per job from ~4.9 to near 1.5.

### Step 6. HOT updates and indexes

- **Hypothesis:** at 0% HOT, every state change writes a new row version and updates every index. There are 11 indexes on `jobs` (counting the primary key), several of them partial on `state`. In one drain run, 5 of them were never used (`idx_scan = 0`), which is expected for dedup and schedules, but worth checking.
- **Measure:** `pg_stat_user_tables` (`n_tup_hot_upd`, `n_dead_tup`) and index sizes before and after a drain.
- **Paths to study, in this order:**
  1. Check whether any index stopped being useful (`pg_stat_user_indexes.idx_scan = 0` after a full round of tests and labs).
  2. A lower `fillfactor` on `jobs` (90 or 80). On its own it does not enable HOT, because `state` is in the partial indexes, but it reduces page spread.
  3. The big one: split the hot part (the queue) from the cold part (history). Finished jobs move to `job_history` or to a partition, and the queue stays small. This is what pg-boss does with archiving. It means a new migration and a new decision (`docs/decisions/`).
- **Target:** fewer bytes written per job (`pg_stat_wal`) and a calmer autovacuum under long load.

### Step 7. Enqueue

- **Hypothesis:** at 4,488/s, enqueue pays one transaction per job, plus the dedup lookup when there is a key.
- **Change:** the SDK exposes `enqueueBatch`, and the server uses `COPY` or `INSERT ... SELECT FROM unnest` for the batch. The benchmark gets an `enqueue-batch` scenario. BullMQ (31,000/s) is Redis and not the target; River is.
- **Target:** batch above 20,000/s; single enqueue unchanged.

### Step 8. Latency

- **Hypothesis:** a 2.3 ms p50 is ~1 ms of HTTP plus the claim from step 3. The 6 ms p99 comes from the loop being busy in a claim when the signal arrives.
- **Change:** steps 1 and 3 should already bring p50 to ~1.8 ms. The rest is inherent to the HTTP model, and the bench README must say so, not hide it.

## 5. Targets

| Milestone | Drain | p50 | How to tell |
|---|---|---|---|
| Today | 1,836/s | 2.3 ms | `bench/results/20261205-010959.jsonl` |
| After steps 0 to 3 | 4,500/s (graphile-worker) | 1.8 ms | `TOOLS=runner bench/run.sh` |
| After steps 4 and 5 | 8,000/s (River) | 1.8 ms | same |
| After step 6 | steady under long load (1 million jobs) | same | a new `soak` scenario |

Remember the runner makes one HTTP call per job that the others do not. Matching River on drain while paying for HTTP is already a strong result.

## 6. What to study

In the order each topic shows up in the plan.

**Measuring**

- **Little's law** (L = λ·W). A queue with N servers has a maximum throughput of N ÷ service time. It is the math in section 2. Read about the *utilization law* and why latency blows up near 100% utilization.
- **Benchmark methodology:** warm-up, variance between rounds, median instead of mean, and *coordinated omission*: why a load generator that waits for each answer before sending the next hides the tail. The bench's latency scenario uses a fixed rate for this reason.
- **pprof and trace in Go:** CPU, heap and block profiles (`runtime.SetBlockProfileRate`), and `go tool trace` to see goroutines waiting on the network.

**Postgres**

- **`EXPLAIN (ANALYZE, BUFFERS)`** and **`pg_stat_statements`**: read a plan, find the expensive node, know how many pages each query touches.
- **MVCC:** every UPDATE creates a new row version. That is where dead tuples, VACUUM and bloat come from.
- **HOT updates:** when Postgres skips updating the indexes (no indexed column changed and the new version fits in the same page), and why a partial index on `state` prevents it.
- **`FOR UPDATE SKIP LOCKED`** under concurrency: chapter 9 explains the guarantee; now the cost. How many rows each claimer reads and skips.
- **Commits and WAL:** every commit waits for the WAL `fsync`. `synchronous_commit`, *group commit*, and why batches win so much.
- **pgx:** `pgx.Batch` (several statements in one round trip), `CopyFrom`, the extended protocol and the statement cache.

**Go and the network**

- **`net/http.Transport`:** connection pooling, keep-alive, `MaxIdleConnsPerHost`, TIME_WAIT. Why the default (2) is bad for a client that talks a lot to few hosts.
- **Allocation cost:** `encoding/json` and `slog` in the hot loop, `go test -bench` with `-benchmem`.

**Reading other people's code**

- **River** (`riverqueue/river`): the producer (how much it fetches and when), the batch completer, and how it uses `LISTEN/NOTIFY`. Worth reading how FetchCooldown changes throughput, since you saw it in the benchmark.
- **graphile-worker:** `localQueue` and the batch delay on completes.
- **pg-boss:** archiving and the split between queue and history.

## 7. Exercises

1. **The cycle math.** With the numbers from section 2, work out the maximum throughput if the claim drops to 1 ms and still brings 5 jobs. And if it brings 10? *What to expect:* ~5,000/s and ~10,000/s, until the next bottleneck, which should be the complete.
2. **Where the commits come from.** Turn on `pg_stat_statements`, run `TOOLS=runner SCENARIOS=drain REPEAT=1 bench/run.sh` and explain the 48,000 commits statement by statement.
3. **TIME_WAIT.** Count connections in TIME_WAIT during a drain, swap the Transport (step 1) and count again.
4. **HOT by hand.** In a test database, create a table with a partial index `WHERE state = 'pending'`, change `state` on 1,000 rows and look at `n_tup_hot_upd`. Drop the index and repeat.
5. **The test that breaks.** Before writing the batch completer, write the step 5 test and watch it fail against a completer that ignores `attempts`.
