# Phase 1, part B: the claim

The **claim** is the moment a worker says "this job is mine". It is the most important operation in a queue, and the easiest one to get wrong.

The requirement looks simple: **each job goes to exactly one worker**, and workers must not get in each other's way. Let's look at three attempts.

![The three strategies, with two workers.](img/claim_strategies.png)

## Attempt 1: SELECT, then UPDATE

This is what almost everyone writes the first time:

```sql
SELECT id FROM jobs
WHERE state = 'pending'
ORDER BY run_at, id LIMIT 5;

-- (the app receives the ids)

UPDATE jobs SET state = 'running'
WHERE id = ANY($1);
```

The problem is **between** the two commands. Worker A reads jobs 1 to 5. Before it runs the `UPDATE`, worker B reads... the same 1 to 5, because they are still `pending`. Both "take" them. The jobs run twice.

This pattern has a name: **read-then-write**. Whenever a decision is made based on a read and the write comes in a separate step, there is a window for another process to read the same thing.

### A deadlock thrown in

In the experiment, this strategy sometimes produced an unexpected error:

```text
ERROR: deadlock detected (SQLSTATE 40P01)
```

![How two UPDATEs lock each other.](img/deadlock.png)

Two `UPDATE`s lock the same rows in **different orders**. Transaction A locked row 3 and wants row 7; B locked row 7 and wants row 3. Each one waits for the other forever. Postgres detects the cycle and kills one of them.

## Attempt 2: FOR UPDATE

```sql
WITH next AS (
  SELECT id FROM jobs
  WHERE state = 'pending'
  ORDER BY run_at, id LIMIT 5
  FOR UPDATE
)
UPDATE jobs j SET state = 'running'
FROM next WHERE j.id = next.id
RETURNING j.*;
```

Two changes:

1. Read and write became **a single command** (a CTE with `UPDATE`).
2. `FOR UPDATE` **locks** the rows it read until the end of the transaction.

Now, when B tries to read rows 1 to 5, they are locked by A. B **waits**. When A finishes, the rows are already `running`, and B moves on to the next ones.

Correct: no duplicates. But all workers try **the same first rows** and wait for whoever got there first. With 8 workers, they line up single file. The work becomes serial.

## Attempt 3: FOR UPDATE SKIP LOCKED

```sql
WITH next AS (
  SELECT id FROM jobs
  WHERE state = 'pending' AND run_at <= now()
  ORDER BY run_at, id
  LIMIT $1
  FOR UPDATE SKIP LOCKED
)
UPDATE jobs j
SET state = 'running',
    attempts = j.attempts + 1,
    worker = $2,
    started_at = now()
FROM next
WHERE j.id = next.id
RETURNING ...;
```

Two more words: **`SKIP LOCKED`**. Whoever finds a locked row **skips to the next one** instead of waiting.

A locks 1 to 5. B finds 1 to 5 locked, skips them, and takes 6 to 10. At the same time. No duplicates and no waiting.

This is the real query in `queue.Store.Claim`. It also increments `attempts`, records the `worker` and sets `started_at`, all atomically.

> `SKIP LOCKED` was made for this: Postgres added it in version 9.5 (2016) with queues exactly in mind.

## The experiment with real numbers

The `internal/lab` package puts 8 workers competing for 300 jobs, in batches of 5, with 10 ms of simulated latency inside each claim (the network round trip, which always exists in production).

![Real result of the experiment.](img/lab_results.png)

| Strategy | Time | Claims | Duplicates |
|---|---|---|---|
| SELECT, then UPDATE | 740 ms | 2,365 | 2,065 |
| FOR UPDATE | 803 ms | 300 | 0 |
| SKIP LOCKED | 127 ms | 300 | 0 |

Read the first row slowly: **300 jobs became 2,365 executions**. In a real system, those would be repeated emails and double charges. And it was not even fast, because the workers fight over the same rows in the `UPDATE`.

`FOR UPDATE` fixes the duplication, but it is 6x slower than `SKIP LOCKED`, which does both: it is correct and it is parallel.

### Experiment: see it with your own eyes

Open two terminals with `make psql`. In both:

```sql
BEGIN;
SELECT id FROM jobs WHERE state = 'pending'
ORDER BY run_at, id LIMIT 1
FOR UPDATE SKIP LOCKED;
```

Each terminal gets a **different** job. Now repeat without `SKIP LOCKED`: the second terminal **hangs** until the first one runs `COMMIT`. Finish with `ROLLBACK` in both.

To run the full experiment:

```text
go test -run TestClaimExperiment -v \
  ./internal/lab/
```

Or in the dashboard's **Lab** tab.

## A note about the batch

The claim asks for `LIMIT $1` jobs, and the pool passes as `$1` the number of **free slots**, not a fixed number. If it asked for 50 with only 3 free slots, 47 jobs would be marked `running` in the database with nobody running them. The next chapter shows how the pool computes this.
