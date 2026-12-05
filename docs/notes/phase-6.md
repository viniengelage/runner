*[Leia em português](phase-6.pt-BR.md)*

# Phase 6: delayed jobs and cron

## What it has

- **Delayed jobs**: `POST /v1/jobs` accepts `run_at` (RFC 3339) or `delay_ms`. The claim already filtered on `run_at <= now()` since phase 1; what was missing was letting the client choose.
- **Migration 0009**: `schedules` table and `jobs.schedule_id`.
- **`internal/schedule`**: `Store` (declarative upsert, get, list, delete), `Next` (cron + time zone) and the `Scheduler`.
- **API**: `PUT/GET/DELETE /v1/schedules/{key}` and `GET /v1/schedules`.
- **`scripts/lab-cron.sh`**: three real instances and a cron that fires every minute.

## The problem: three instances, one 8am cron

Chapter 12 of the guide announced it: *with three instances, who fires the 8am cron? If all of them fire, the accountant gets three reminders.*

## The experiment: each defense on its own

`go test -run TestSchedulerFiresOnce -v ./internal/schedule/`

Three schedulers tick at the same instant, for the same due schedule. The `labNoLock` and `labNoKey` fields turn each defense off:

```
naive: no lock, no key   3 instances → 3 job(s) for the 8:00 run
row lock only            3 instances → 1 job(s) for the 8:00 run
idempotency key only     3 instances → 1 job(s) for the 8:00 run
both (production)        3 instances → 1 job(s) for the 8:00 run
```

**Naive**: each instance reads "due", enqueues and advances `next_run_at`. All three read before any of them advanced. It is read-then-write for the third time in the project (the claim in phase 1, idempotency in phase 5).

**Lock only**: `FOR UPDATE SKIP LOCKED` lets the first instance lock the row; the others skip it. It enqueues and advances `next_run_at` **in the same transaction**: when the lock is released, the row is no longer due.

**Key only**: all three enqueue, but with the same key `schedule:<id>:<time>`. The unique index from phase 5 lets one through. The other two get the existing job.

Production keeps both. They are **independent** defenses: one is about who processes the schedule row, the other is about what can exist in the jobs table. A future bug in one is not enough to create a duplicate.

## Why not leader election

That was the roadmap plan. The full comparison is in [`docs/decisions/008-scheduling.md`](../decisions/008-scheduling.md). In short: leader election solves "only one process may do this", and it has a cost: someone has to notice the leader died and take over. Here the real problem is "each time slot may only fire once", and the database solves that row by row, with no leader and no failover. If one instance goes down, the others are already scheduling.

## The details that are expensive to get wrong

### Syncing must not postpone the run

Lastro syncs its routines every minute (`boss.schedule` for each one). If the PUT recomputed `next_run_at` from now, a sync arriving at 8:00:00.3, before the scheduler's tick, would push the 8:00 run to tomorrow. Silently. That is why the upsert **keeps `next_run_at` when the cron and time zone did not change** (`TestUpsertKeepsNextRunWhenCronIsUnchanged`).

### Down for an hour: 1 job, not 60

With `next_run_at` an hour in the past, the tick enqueues **one** job and computes the next time from now. For reminders and sweeps, running 60 times in a burst would be worse than missing 59. If some case ever needs the opposite (catch-up), it becomes a schedule option.

### Daylight saving time

```
"0 8 * * *" in America/New_York
  2026-03-07 → 13:00 UTC   (EST, UTC-5)
  2026-03-08 → 12:00 UTC   (EDT, UTC-4, the clock changed that day)
```

The cron is evaluated in the schedule's time zone, so 8am is always 8am on the clock of whoever set it up. Storing only UTC ("every day at 11:00 UTC") would break twice a year in countries with daylight saving time. Brazil does not have it today, but it used to, and other runner clients may be somewhere else.

### The application clock running behind

The database's `now()` decides what is due; Go computes the next time. If the application clock is 1 s behind the database, "next time after now" would give the **same** time that just fired. The base is the later of now and the due time. (And if that failed, the idempotency key would still prevent the duplicate job.)

## The experiment with real processes

`scripts/lab-cron.sh 2`: three instances, a `* * * * *` cron in `America/Sao_Paulo`, two minutes.

```
== jobs per scheduled minute
 due      | jobs | states
 18:36:00 |    1 | completed
 18:37:00 |    1 | completed

== which instance fired each minute
  18:36:00 instance 3 fired the 18:36:00 run (new job: true)
  18:37:00 instance 3 fired the 18:37:00 run (new job: true)
```

One job per minute, with three instances ticking every second. Instance 3 fired both times only because it ticked first after the time: the others arrived milliseconds later and the row was no longer due. There is no fixed owner. If instance 3 dies, the next one to tick fires, without anyone needing to notice the failure.

The script removes the schedule on exit. The first version did not, and schedules from earlier runs kept firing in the dev database every minute, to a receiver that already had a different secret (the rejected signatures in the log). A forgotten schedule is an eternal job: in Lastro, `syncRoutines` removes schedules for routines that no longer exist for the same reason.

## The bonus bug: logs on stdout

The first run of the lab failed with `400 Bad Request` on the `PUT`. The second passed. It had happened once before in the phase 4 lab, and had also gone away by itself.

Instead of rerunning until it passed, the script started printing the response body. The clue: the body was `400 Bad Request` in plain text, not the runner's JSON error. So the request never even reached our code: Go's HTTP server rejected it first.

The cause:

```sh
KEY=$(bin/runner project create meu-app ...)
```

`project create` applies pending migrations before creating the project, and the logger wrote to **stdout**. On the first run after a new migration, `$KEY` captured:

```
time=... msg="migration applied" version=0009_schedules ...
rk_3Z4W2AYZCGWKYQIL4M727SFFLY
```

The header `Authorization: Bearer time=...\nrk_...` contains a line break, and Go rejects headers with line breaks (that is how a fake header gets injected, *header injection*). On later runs there was no migration to apply, nothing was logged, and the key came out clean. That is why it "went away by itself".

The fix is one line: the logger writes to **stderr**. It is the Unix convention: stdout is the program's output (data, what you capture with `$(...)` or `|`), stderr is diagnostics. Containers and systemd capture both, so the logs still show up.

The process lesson is worth more than the fix: **a test that fails sometimes is telling you something**. Rerunning until it passed would have hidden a bug that would show up in production on the first deploy with a migration, in the script that provisions Lastro's key.

## From pg-boss to the runner

| Lastro today (pg-boss) | Runner |
|---|---|
| `boss.schedule(q, cron, data, { tz, key })` | `PUT /v1/schedules/{key}` with `{queue, cron, timezone, payload}` |
| `boss.getSchedules(q)` | `GET /v1/schedules` |
| `boss.unschedule(q, key)` | `DELETE /v1/schedules/{key}` |
| `boss.sendAfter(q, data, opts, date)` | `POST /v1/jobs` with `run_at` or `delay_ms` |

The pg-boss key is per queue; the runner's is per project. In Lastro: `routine:<id>`, `sweep:ai`, `sweep:invoices`, `sync:routines`.
