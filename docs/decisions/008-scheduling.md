*[Leia em português](008-scheduling.pt-BR.md)*

# 008: Scheduling without a leader

**Date:** 2026-12-04

## Context

With several runner instances, who fires the 8 a.m. cron? If all of them fire, the accountant gets three reminders. The roadmap planned to solve it with **leader election**: a Postgres advisory lock (the same as the migrations, phase 0) picks one instance, and only that one schedules.

## Decision

**There is no leader.** Every instance runs the scheduler every second, and two independent defenses guarantee one firing per time slot:

1. **Row lock**: `SELECT ... WHERE next_run_at <= now() FOR UPDATE SKIP LOCKED`, and in the same transaction: enqueue the job and advance `next_run_at`. One instance takes the row, the others skip it; after the commit, the row is no longer due.
2. **Job idempotency key**: `schedule:<id>:<time in unix>`. Even if defense 1 failed, a second job for the same time slot cannot exist (phase 5).

Other rules:

- **Schedules are declarative**: `PUT /v1/schedules/{key}` creates or replaces. Repeating the same PUT changes nothing, and **keeps `next_run_at`** if cron and time zone did not change. This allows Lastro's pattern of syncing its routines every minute, without the risk of recomputing "the next time from now" in the exact second a firing was due.
- **Missed firings are not rerun in a burst.** If all instances were down for an hour, **one** job goes out and the schedule goes back to the clock. Sixty late reminders at once would be worse than one.
- **The time zone belongs to the schedule** (`timezone`, default UTC). "0 8 * * *" in `America/Sao_Paulo` is 8 a.m. on the local clock, including on daylight saving change days. The binary embeds the time zone database (`time/tzdata`).
- Five fields (no seconds) and descriptors (`@hourly`, `@daily`), via `robfig/cron`.

## Why not leader election

| | Leader (advisory lock) | Row lock |
|---|---|---|
| Who schedules | one instance | all |
| Instance goes down | another has to notice and take over; the session lock is only released when the connection drops | nothing to do: the others are already scheduling |
| Special state | a dedicated connection holding the lock, detecting loss of leadership | none |
| Cost | 1 query per second | 1 query per second **per instance**, on a small index |

Leader election solves "only one process may do this". Here the problem is smaller: "each time slot may only be fired once", and the database solves that row by row, with the same `SKIP LOCKED` as the claim. Leader election makes sense again for work that does not split into rows (for example, a global maintenance task).

## Known limits

- **Precision**: the scheduler looks every 1 s and the worker every 500 ms with an empty queue. An 8:00:00 cron starts running up to ~1.5 s later.
- **Clocks**: the database's `now()` decides what is due; the application clock computes the next time. Using "after the due time" as the base avoids firing the same time slot twice if the application clock is behind.
