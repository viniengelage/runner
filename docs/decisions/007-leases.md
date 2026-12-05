*[Leia em português](007-leases.pt-BR.md)*

# 007: Leases, heartbeat, reaper and fencing token

**Date:** 2026-12-04

## Context

Up to phase 3, a `running` job belonged to the worker forever. If the process died (`kill -9`, OOM, a deploy that exceeded the shutdown timeout, a machine that went down), the job stayed `running` forever. In a Lastro deploy, every restart could leave jobs stuck.

## Decision

- **Lease**: the claim writes `lease_until = now() + RUNNER_LEASE_DURATION` (30 s). The job belongs to the worker only until then.
- **Heartbeat**: every 1/3 of the lease, the worker renews the leases of all jobs it is running, in an `UPDATE ... WHERE id = ANY(...)`. Three beats per lease: missing one or two (slow database, network) does not cost the job.
- **Reaper**: on every instance, every 1/3 of the lease, an `UPDATE` with `SKIP LOCKED` takes `running` jobs with an expired lease and returns them to `pending` (or `failed`, if no attempts are left), recording the attempt as `worker lost` in `job_attempts`. There is no "leader" reaper: several reapers running together do not compete for rows.
- **Return without backoff**: a dead worker says nothing about the app's health. The attempt counts toward `max_attempts`, which limits a job that brings the worker down (OOM) in a loop.
- **Fencing token**: `Complete`/`Retry`/`Fail` require `attempts = <the worker's attempt>`, in addition to `worker` and `state`. A worker coming back from a pause does not write over whoever took over, not even when the "other" is itself in a new attempt.
- **A heartbeat that loses the lease cancels the work**: if the heartbeat `UPDATE` does not return a job, its context is canceled. This also applies to jobs canceled through the API.

## Why

- The runner has no way to tell "dead" from "slow". The lease turns this into a time rule: whoever does not renew, loses.
- Everything in Postgres, with the same pattern as the claim (`SKIP LOCKED`, partial index). No coordinator or registry of live workers.

## Costs

- **Duplicates**: a worker frozen for longer than the lease comes back and finds its job running somewhere else. Fencing prevents it from writing, but does not prevent the app from running twice, **including in parallel**. The app's idempotency (protocol) is what solves it.
- **Recovery time ≈ lease + 1/3 of the lease**. A short lease recovers fast, but any GC pause or slow database becomes a duplicate; a long lease is tolerant, but leaves jobs stalled for longer. 30 s is a common middle ground.
- More writes: one `UPDATE` per instance every 10 s, with all of its jobs in progress.
