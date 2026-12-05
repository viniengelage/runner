# The plan

## Small phases, each with one lesson

The project was split into phases. Each one delivers something that **works** and tackles **one** study topic. In every phase there is a test or script that provokes the failure before showing the fix.

![The project phases. The gray ones are done.](img/roadmap.png)

| Phase | What it delivers | What you learn |
|---|---|---|
| 0 | Skeleton, migrations, `/health` | `context`, shutdown, advisory lock |
| 1 | Queue and worker pool | goroutines, channels, `SKIP LOCKED` |
| 2 | Signed HTTP dispatch | Protocol contract, timeouts |
| 3 | Retry, backoff, dead letter | *At-least-once* delivery |
| 4 | Leases, heartbeat, reaper | Worker that dies in the middle of a job |
| 5 | Idempotency keys | Why *exactly-once* is an illusion |
| 6 | Delay, cron, leader election | Scheduling without firing twice |
| 7 | Concurrency per key | Semaphores, *starvation*, fairness |
| 8 | TypeScript SDK | SDK design, end-to-end types |
| 9 | React dashboard | Management API, embedded SPA |
| 10 | Real time and metrics | `LISTEN/NOTIFY`, SSE |
| 11 | Login and teams | Sessions, roles |
| 12 | Workflows with steps | *Durable execution* |
| 13 | Docs site and release | Open source distribution |

## Why this order

The order follows the dependencies between the problems:

- **HTTP dispatch (2) before retry (3)**: trying again only makes sense once there is something real that can fail, like an endpoint that is down.
- **Retry (3) before leases (4)**: with retry, a job can already run more than once. Leases raise that chance, and it is good to have thought about it already.
- **Leases (4) before idempotency (5)**: after watching a job run twice because of a worker that "came back from the dead", the need for idempotency becomes obvious.
- **SDK (8) after the core**: the SDK is a thin layer over a stable contract. Writing it earlier would mean rewriting it later.
- **Final dashboard (9) after the SDK**: by then you already know everything worth showing.

## The temporary dashboard

Between phase 1 and phase 2 an extra step came in: a **temporary dashboard**. The motivation was simple: reading tables in `psql` does not show concurrency happening. Watching bars move on a timeline does. Chapter 11 explains how it works.

## How each phase is worked on

1. Write the minimum code that delivers the phase.
2. Write a test that **proves** the main property (example: "no job runs twice").
3. Whenever possible, an experiment that **removes** the protection and shows the failure.
4. Record the why in `docs/decisions/` and the lesson in `docs/notes/`.
