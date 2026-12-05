*[Leia em português](phase-7.pt-BR.md)*

# Phase 7: concurrency limit per queue

> Reduced version for the MVP: only the per-queue limit. Per-key limit, rate limit (N per minute) and fairness between projects are left for later.

## What it has

- **Migration 0010**: `queues (project_id, name, concurrency)` table and two partial indexes per queue.
- **`queue.Store.Claim`** became a transaction with a semaphore for limited queues (`internal/queue/claim.go`).
- **API**: `PUT /v1/queues/{name}` with `{"concurrency": 2}` (or `null` to remove the limit) and `GET /v1/queues`.
- **`scripts/lab-limit.sh [n|null]`**: three instances, one limited queue.

## Why limit

The runner's worker has `RUNNER_WORKER_CONCURRENCY` slots (10) per instance, for **all** queues of **all** projects. But the bottleneck is usually on the other side: the NFS-e provider accepts 2 simultaneous requests, the AI API quota is small, the app's database cannot handle 30 heavy reports at once.

In Lastro this is pg-boss's `localConcurrency: 2` on `ai.task` and `invoices.submit`. One important difference: pg-boss's is **per process**. With three Lastro workers running, `2` becomes 6. The runner's is **global**: 2 is 2, however many instances there are. That is what actually protects the provider.

## The experiment: count and take

`go test -run TestQueueConcurrencyLimit -v ./internal/queue/`

Six workers, batches of 5, 120 jobs in a queue limited to 2:

```
naive count in the claim                 limit 2 → peak of 25 running at once
semaphore (lock queue row, then count)   limit 2 → peak of 2 running at once
```

The obvious way is to put the count inside the claim:

```sql
SELECT id FROM jobs j
WHERE state = 'pending'
  AND (SELECT count(*) FROM jobs r WHERE r.state = 'running' AND r.queue = j.queue) < 2
LIMIT 5 FOR UPDATE SKIP LOCKED
```

It goes wrong in two ways at once:

1. **Within the batch itself**: the `count` sees the database as it was at the start of the statement. All 5 candidate rows see "0 running" and all 5 pass. With batches of 5, a queue limited to 2 already starts at 5.
2. **Between workers**: two simultaneous claims see the same `count` and both take. It is read-then-write again, for the fourth time in the project.

Result: 25 running in a queue limited to 2. If it were the NFS-e provider, that would be 23 rejected requests, retried and maybe issued twice.

## The solution: a semaphore using the queue row

```
claim (one transaction):
  1. SELECT ... FROM queues WHERE concurrency IS NOT NULL ... FOR UPDATE SKIP LOCKED
     → locks the limited queues that have due jobs (the lock is the queue's "mutex")
  2. SELECT count(*) FROM jobs WHERE queue = $1 AND state = 'running'   ← new statement
  3. takes at most (limit - running) jobs from that queue
  4. takes the rest of the slots from unlimited queues, as always
COMMIT  → releases the locks
```

**Why the count has to be a separate statement.** At Postgres's default isolation level (READ COMMITTED), each *statement* sees a snapshot taken at its start. If the count were a subquery of the statement that locks the queue, it would use the snapshot from before it got the lock, and might not see the jobs the previous worker just took and committed. A new statement, after the lock, takes a new snapshot that sees everything committed. This is the kind of detail that passes a weak test and fails in production.

**Why `SKIP LOCKED` on the queue.** If another worker is taking jobs from this queue right now, there is no point waiting: we skip it and take from other queues. The skipped queue is served by whoever holds the lock, or in the next round.

**Unlimited queues pay nothing**: they have no locked row and no count, only the `NOT EXISTS` filter on the `queues` table (small, by primary key).

`TestLimitedQueueDoesNotBlockOthers`: one queue with limit 1 and 3 jobs, another unlimited with 3 jobs. A claim of 10 takes 1 and 3. The full queue does not hold back the others.

## With real processes

`scripts/lab-limit.sh`: three instances with 10 slots each, 12 jobs of 1 s.

```
limit 2:      attempts 12 | instances used 1 | peak 2  | total 6.1 s
no limit:     attempts 12 | instances used 3 | peak 12 | total 1.5 s
```

With limit 2 the peak was 2 and the total was 6 s, exactly 12 jobs ÷ 2 at a time. The peak is computed from `job_attempts` (how many attempts overlap the start of each one), not from logs.

**One instance did all the limited work** (before phase 10; with notifications between instances, all three started sharing it: `instances used 3`, same peak of 2). When a job finishes, the `freed` channel wakes that instance's loop immediately (phase 1), and it takes the slot before the others do their 500 ms poll. For the limit this does not matter; for spreading load between instances, it does. It is a topic for the full fairness phase.

## What was left out

- **Per-key limit** (for example, at most 1 job per office at a time).
- **Rate limit** (N jobs per minute, not N at once): a different structure (token bucket).
- **Fairness between projects**: a project that enqueues 100 thousand jobs still takes all the unlimited slots.

# Part two: per-key limit, rate limit and round robin between queues

The three items that had been left out. The two new limits use the same queue lock from part one. The round robin is a change only to the query for unlimited queues.

## One lock, three limits

Migration `0013` adds `jobs.concurrency_key` and, in `queues`, `key_concurrency`, `rate_limit`/`rate_period_ms` and the bucket state (`rate_tokens`, `rate_refilled_at`). The generated column `managed` says whether the queue has any limit. The claim locks `WHERE managed`, and the query for free queues excludes `managed`. Because Postgres computes it, a new kind of limit cannot be left out of one of the two queries.

With the queue row locked, nobody else takes jobs from it. Within that window:

- **Per key**: one statement ranks the waiting jobs by key (`row_number() OVER (PARTITION BY concurrency_key)`) and keeps the ones that fit: `position + running with that key ≤ key_concurrency`. The batch does not count the same slot twice, and another worker does not see the same count, because it is waiting for the lock or skipped the queue.
- **Rate limit**: the bucket lives in the queue row itself. The tokens are what was left plus what accumulated since the last refill, capped at `rate_limit`. The claim takes at most the whole tokens, subtracts and saves. When the bucket runs empty, the runner arms a `Ready` notification for when the next token arrives (phase 10). Without it, jobs would wait for the 2 s poll.

The tests follow the pattern of part one, with the naive way alongside:

```
TestKeyConcurrencyLimit  (6 workers, batches of 5, 4 keys × 20 jobs, 1 per key)
  per-key count in the claim         → peak of 10 running on one key (30 in total)
  queue lock + position per key      → peak of 1 per key, 4 keys side by side

TestRateLimit  (bucket of 5 per second, 20 jobs)
  six parallel claims with a full bucket take 5 in total; right after, 0;
  one second later, 4 or 5
```

**Known limitation:** only the 1000 oldest jobs in the queue go into the per-key ranking. If one key has a huge backlog ahead of the others, they may wait a few rounds. A permanent block does not happen, because the big key's jobs keep being consumed.

## Round robin between unlimited queues

Before, free queues came out in `run_at` order: a queue that received 20 thousand jobs made another, which received 20 right after, wait for all of them. Now the claim takes the oldest from each queue, then the second from each, and so on:

1. Lists the (project, queue) pairs with pending jobs by "skipping" through the `jobs_pending_queue_idx` index: one descent into the index per pair, without reading the pending rows. This is the *loose index scan* technique (recursive CTE).
2. Takes up to 4n jobs from each pair and numbers each one's turn.
3. Locks the ones with the best turn with `SKIP LOCKED`. The 4n slack lets concurrent claimers, which number the same jobs, skip each other's and still fill the batch.

Measured with 8 workers draining 20 thousand jobs from one queue and 20 from another. The worker only marks the job completed, to isolate the cost of the claim:

```
                 throughput     the 20 jobs of the small queue finish in
oldest first     ~40–46k/s      435–528 ms (after almost the whole big queue)
round robin      ~34–36k/s      11–19 ms
```

The claim got about 20% more expensive in a scenario that only claims. With real work, from milliseconds to seconds per job, that difference disappears. The small queue's wait dropped from half a second, a number that grows with the size of the other queue's backlog, to the first round. `TestQueuesTakeTurns` guarantees this: with 2000 jobs in one queue and 5 in each of two others, a claim of 12 takes 4 from each.

The round robin is **per queue**, not per project, and without weights. A project with 10 queues gets 10 times as many turns as one with a single queue. Weights wait until there is a real case.

## Dashboard

The queues screen shows the per-key limit and the rate below the total limit ("1 per key", "60 per minute"). The sheet still edits only the concurrency. Since `PUT` now changes only the fields sent, saving the sheet does not erase what the app defined. The sheet also says which of the app's limits remain in effect.
