*[Leia em português](phase-5.pt-BR.md)*

# Phase 5: idempotency keys

> Reduced version for the MVP: only the key on enqueue. Key expiration and time-window deduplication are left for later.

## What's in it

- **Migration 0008**: `jobs.idempotency_key` and a partial `UNIQUE (project_id, idempotency_key)` index.
- **`POST /v1/jobs`** accepts `idempotency_key` in the body or the `Idempotency-Key` header.

| Situation | Response |
|---|---|
| New key | `201`, job created |
| Same key, same queue and payload | `200` with the **original job** and `Idempotent-Replayed: true` |
| Same key, different queue or payload | `409 idempotency_key_reused` |
| No key | `201`, always a new job |

## The problem, seen from the other side

Phases 2 to 4 were about the runner delivering twice to the app. This one is the mirror: **the app asking the runner twice**.

```
app ──POST /v1/jobs──▶ runner   writes the job
app ◀──── 201 ──────╳ runner    the response gets lost (timeout, deploy, network)
app ──POST /v1/jobs──▶ runner   the app tries again: second job
```

The app has no way of knowing whether the first request went through. It is the same silence as in phase 2, now in the other direction. Without a key, the client's retry creates a duplicate charge, a duplicate email or two reminders.

## The experiment: check before inserting

`go test -run TestIdempotencyRace -v ./internal/queue/`

20 copies of the same request arrive at the same time.

```
naive select then insert:  20 requests → 20 jobs
unique index:              20 requests → 1 job, 1 created
```

The naive way is the first one that comes to mind:

```sql
SELECT exists(SELECT 1 FROM jobs WHERE key = 'order-42');  -- everyone sees "does not exist"
INSERT INTO jobs ...;                                       -- everyone inserts
```

It is the **read-then-write** of the naive claim from phase 1, again. Between reading and writing, the others also read. No amount of care in application code closes that window; only the database can, because it is the only place that sees all writes in order.

The right way:

```sql
INSERT INTO jobs (..., idempotency_key) VALUES (...)
ON CONFLICT (project_id, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
RETURNING ...;
```

The unique index decides who arrived first, atomically. The loser does not get an error, it gets zero rows, and then fetches the job that won.

## Why compare the payload

If the same key arrives with a different payload, the client is reusing keys by mistake (a counter that reset, a fixed key in a test). Answering `200` with the old job would hide the bug: the client would think it enqueued `{"valor": 200}` and the job has `{"valor": 100}`. That is why it is `409`, as Stripe does.

The comparison uses `jsonb`, so `{"a":1,"b":2}` and `{ "b": 2, "a": 1 }` are equal: what matters is the content, not the formatting.

## Why "exactly-once" is an illusion

Putting phases 2 to 5 together:

| Leg | What can duplicate | Who solves it |
|---|---|---|
| app → runner (`POST /v1/jobs`) | the client's retry | idempotency key, in the runner |
| runner → app (delivery) | timeout, retry, worker that dies | the job's `id`, in the app |

Neither end can guarantee on its own that something happens exactly once. What exists is **at-least-once** on each leg, plus **deduplication** on the receiving side. Kafka, SQS FIFO and Temporal, which advertise "exactly-once", do the same thing internally: repeated delivery plus deduplication by key, inside a boundary they control.

## How Lastro will use it

- Routines and cron (phase 6): the key will be `schedule:<id>:<time>`. If two instances fire the same minute, only one job is created.
- User-initiated actions: the key comes from the record that originated the job (`invoice:<id>:submit`), not from a random UUID per request. A new UUID on every attempt deduplicates nothing.

## What was left out

- **Expiration**: the key is valid as long as the job exists. Stripe expires it after 24 h; here it goes away when the job is deleted (purge).
- ~~**Window deduplication**~~: done, see the second part below.

# Second part: deduplication by key and by window

The idempotency key solves "the same request arrived twice". The neighboring case is missing: **different requests that do not each need a job.** A user saves their profile five times in ten seconds, and each save asks to "recalculate the report for office 42". One job is enough, whichever one is waiting. It is pg-boss's `singletonKey`.

```
dedup_key        → while a job in the queue with the key is pending/running, return that job
dedup_window_ms  → also return one created within the window, even if finished (cancelled ones do not count)
```

Differences from the idempotency key: the scope is **project + queue**, the payload can change without an error, and the key has a deadline (the end of the job, or the window).

## Why not a unique index

The idempotency key relies on a unique index: the database alone decides who arrived first. "Unique among unfinished ones" would fit in a partial index. But "unique among those created in the last hour" does not, because an index does not know what `now()` is.

So enqueue with `dedup_key` opens a transaction and:

1. Takes `pg_advisory_xact_lock(space, hashtext(project/queue/key))`, which holds until commit. Whoever enqueues the same key waits here; different keys do not touch each other, except on a hash collision, which only makes two keys wait for each other.
2. In a **new statement**, looks for the job to return. It is the same care as in the claim with limits (phase 7): under READ COMMITTED, the snapshot is taken at the start of each statement. Looking inside the statement that locks would use a snapshot from before the wait and would not see the job the other one just committed.
3. If it found nothing, it inserts. The commit releases the lock.

The two-part key space (`int4, int4`) does not overlap the one-part space (`bigint`), which is the one used by the migrations lock.

```
TestDedupCannotBeRaced (30 enqueues of the same key at the same time)
  look, then insert        → 24 jobs
  lock the key, look       → 1 job
```

The response is `200` with `Deduplicated: true`, to tell it apart from idempotency's `Idempotent-Replayed: true`. The SDK sends `dedupKey`/`dedupWindowMs`, but does **not** retry on its own because of them: if the first job finishes between two attempts, the second creates another. Only the idempotency key makes enqueue safe to repeat.

## What is still left out

- **Idempotency key expiration**: it stays valid as long as the job exists.
- **Debounce** ("wait for 30 s of silence and run the last payload"): dedup keeps the **first** job and discards the following payloads. If the handler needs the most recent state, it should read from the app's database, not from the payload.
