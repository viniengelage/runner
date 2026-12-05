*[Leia em português](phase-4.pt-BR.md)*

# Phase 4: leases, heartbeat and reaper

## What's in it

- **Migration 0007**: `jobs.lease_until` and a partial index for `running` jobs. Zombies from earlier phases get an already expired lease and are recovered in the reaper's first cycle.
- **`queue.Store`**: `Claim` with a lease, `Heartbeat`, `ReapExpired`, and per-attempt fencing in `Complete`/`Retry`/`Fail`.
- **`worker.Pool`**: two more goroutines, the heartbeat and the reaper, and a map of in-flight jobs with the function that cancels each one.
- **`RUNNER_LEASE_DURATION`** (default 30 s).
- **`scripts/lab-crash.sh kill|pause`**: two real instances, one dies or freezes.

## The problem

```text
 state   | worker              | finished_at
---------+---------------------+------------
 running | MacBook-...-LBJPSN  |
```

Since phase 1 this has been the "zombie job" (chapter 12 of the guide). Killing the process in the middle of a job left the row `running` forever. Nothing in the system noticed.

## The idea: rent instead of own

```
claim ──▶ lease_until = now + 30s
             │
   heartbeat every 10s: lease_until = now + 30s   (while the worker is alive)
             │
   worker dies: nobody renews
             │
   reaper (any instance, every 10s): lease_until < now? → back to pending
```

The runner cannot know whether a worker died or is just slow. Nobody can, over a network: a process that does not respond may be dead, stuck or on a partitioned network. The lease swaps that impossible question for a time rule: **whoever did not renew within 30 s lost the job**.

## Experiment 1: `kill -9`

`scripts/lab-crash.sh kill`: instance A takes 3 jobs of 5 s and gets `kill -9`. Instance B starts right after.

```
18:19:21 kill -9 A
18:19:24 B: reaped jobs with expired leases count=3
18:19:29 B: job completed ×3 (attempt=2)

 job   | attempt | worker | outcome   | started  | finished | error
 job-1 |       1 | KHUIRP | failed    | 18:19:20 | 18:19:24 | worker lost: lease expired with no heartbeat
 job-1 |       2 | QZDLV5 | completed | 18:19:24 | 18:19:29 |
```

Recovered in 3 s, which is the lab's lease. Now look at the app:

```
→ job-1 #1 started
→ job-1 #2 started          ← while #1 was still running
✓ job-1 #1 done (but the runner had already hung up)
✓ job-1 #2 done
```

`kill -9` killed the runner, **not the work**: the request was already at the app, which carried on. When B resent it, the job ran twice **at the same time**. Until now, duplicates were sequential (retry after timeout); now they can be parallel. A `SELECT` before acting is not enough for the app to protect itself: it needs a `UNIQUE` or a lock in its own database.

## Experiment 2: the zombie

`scripts/lab-crash.sh pause`: instead of killing, it **freezes** A with `kill -STOP` (what a long GC pause, a migrating VM or a sleeping laptop do) and wakes it up after 9 s.

```
18:19:55 kill -STOP A
18:19:58 B: reaped jobs with expired leases count=3
18:20:03 B: job completed ×3 (attempt=2)
18:20:04 kill -CONT A: the zombie wakes up
18:20:04 A: lease lost, stopping job ×3
18:20:04 A: job no longer ours (cancelled or lease lost): result discarded ×3
```

A wakes up thinking it still owns the jobs: the app's responses arrived during the freeze and are in the buffer. It tries to write `completed`... and the database refuses.

### Why the database refuses: the fencing token

```sql
UPDATE jobs SET state = 'completed' ...
WHERE id = $1 AND worker = $2 AND attempts = $6 AND state = 'running'
```

Each claim increments `attempts`. A wrote with `attempts = 1`; the job is at `attempts = 2` (from B). No match, no write.

Why is `worker = $2` not enough? Because the job may have been returned and taken again **by the same worker**. `TestStaleAttemptIsFencedOff` (in `internal/queue`) sets up this case: worker `w1`, attempt 1, lease expires, reaper returns it, `w1` takes it again as attempt 2. Without `attempts` in the `WHERE`, the late attempt 1 would match (`worker = w1`, `state = running`) and write over attempt 2.

The name comes from Martin Kleppmann's article on distributed locks: every lock with a deadline needs a number that only grows, and whoever guards the resource refuses old numbers. Here, the resource is the row and the guard is the `WHERE`.

### And the lying log

In the first version, A logged `job completed` **before** writing, and only then `result discarded`. Anyone reading the log would think A completed the job. Now the worker decides, writes, and only then logs, according to the result of the write.

## The heartbeat also cancels

If the heartbeat's `UPDATE` does not return a job (it was reaped or cancelled through the API), the worker cancels that job's context. The HTTP request is aborted and the app, if it watches `req.signal`, stops working. `TestLostLeaseCancelsTheHandler`: cancelled through the API, the handler stops in ~100 ms, the next heartbeat tick.

A care point in the code: the heartbeat takes a snapshot of the ids, queries the database and then cancels the ones that disappeared. A job taken **between** the snapshot and the cancellation was not in the query, and its absence means nothing. That is why only the ids that were in the snapshot are judged.

## Go concepts that showed up

**`sync.Mutex`**: the `running` map is read by the heartbeat and written by the job goroutines. Maps in Go are not safe for concurrent access: `-race` flags it, and in production you get `fatal error: concurrent map writes`. The mutex protects each access. It is the project's first shared state that is not a channel.

**Two contexts, two fates**: the reaper stops along with the shutdown `ctx` (it makes no sense to reap after deciding to leave). The heartbeat uses a context that lives until the end of `Run`: during shutdown the jobs are still running and need renewed leases.

**Struct as a map key**: `runKey{id, attempt}`. In Go, any struct with comparable fields works as a key. In TypeScript you would have to build a string `${id}:${attempt}`.

## What was left out

- **Interrupting the job in the app** when the lease is lost: the runner aborts the request, but the app only stops if it watches for cancellation.
- **Per-job lease** (for very long jobs with a heartbeat from the app itself): for now, the heartbeat belongs to the worker and covers any duration.
- **Seeing live workers** in the dashboard from the leases: today the list comes from job history.
