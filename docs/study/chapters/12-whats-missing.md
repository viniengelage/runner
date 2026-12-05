# What is still broken (on purpose)

The runner today works, but it has holes. Each one is the subject of a future phase. Knowing them is as important as understanding what already exists.

## 1. The zombie job → phase 4

**Experiment**: start the server with `RUNNER_SHUTDOWN_TIMEOUT=1s`, enqueue `{"payload":{"sleep_ms":10000}}` and kill the process.

```text
 state   | worker              | finished_at
---------+---------------------+------------
 running | MacBook-...-LBJPSN  |
```

The job stays `running` **forever**, stuck to a worker that no longer exists. The same happens with `kill -9`, a power outage or running out of memory. Nothing in the system notices.

In the dashboard, it shows up as the **ghost worker**.

**The solution (phase 4): leases.** The worker does not "take" the job forever: it **leases** it for, say, 30 seconds, and renews the lease while it works (**heartbeat**). A process called the **reaper** looks for expired leases and puts those jobs back in the queue.

This solution creates a new problem: what if the worker did not die, but only froze for 40 seconds and then comes back? Now two workers run the same job. That is why `Complete` and `Fail` already check `worker = $2`, and that is why phase 5 (idempotency) comes right after.

## 2. Failed means done → phase 3

Today an error sends the job straight to `failed`. But most failures are transient: timeout, a service restarting, a rate limit.

**The solution (phase 3): retry with exponential backoff and jitter.**

- **Exponential backoff**: wait 1s, 2s, 4s, 8s... between attempts, so you do not hammer a service that is already in trouble.
- **Jitter**: add a random value to the wait. Without it, a thousand jobs that failed together retry together, in the same second, and take the service down again. This is the **thundering herd**.
- **Dead letter**: after N attempts, the job goes to a final state, for someone to look at.

## 3. Nobody calls your app → phase 2

The simulated handler only sleeps. In phase 2, the worker will make a `POST` to the project's endpoint, **signed with HMAC**, so the app can be sure the call came from the runner. This is where the protocol contract (`docs/protocol.md`) is born, along with the timeout questions: how long to wait? What if the app processed it but the response got lost?

## 4. Same request, twice → phase 5

If the app calls `POST /v1/jobs`, the network drops before the response and the app tries again, **two jobs** are created. Phase 5 introduces **idempotency keys**: the client sends a unique key per request, and a `UNIQUE` constraint in the database ensures the second attempt returns the original job.

## 5. Everything now, nothing later → phase 6

`run_at` already exists in the table and the claim already filters `run_at <= now()`, but there is no way to schedule yet. Phase 6 brings delayed jobs and **cron**. The challenge: with three instances, who fires the 8 a.m. cron? If all of them fire, the accountant gets three notices. The answer reuses the advisory lock from phase 0, now as **leader election**.

## 6. The noisy one blocks everyone → phase 7

A project that enqueues 100 thousand jobs takes all the slots, and another project's jobs wait for hours. The dashboard already shows this ("30 slow" followed by a "burst"). Phase 7 brings limits per queue, per key and per project.

## 7. Polling → phase 10

The dashboard asks the server every second, and the workers ask the database every 500 ms when the queue is empty. Phase 10 replaces this with **push**: Postgres announces when something changes (`LISTEN/NOTIFY`), and the server forwards it to the browser with **Server-Sent Events**.

## 8. Open dashboard → phase 11

Partly solved: phase 11 brought login and sessions (decision 010). Roles and teams are still missing.
