*[Leia em português](002-postgres-as-queue.pt-BR.md)*

# 002: Postgres as the queue and as the only storage

**Date:** 2026-12-02

## Context

We need to store jobs, distribute them among concurrent workers, schedule runs and keep history for the dashboard. The obvious options are Redis, a broker (RabbitMQ, NATS) or Postgres itself.

## Decision

Use only Postgres. Workers take jobs with `SELECT ... FOR UPDATE SKIP LOCKED`, which lets several transactions compete for rows without blocking each other: each one skips the rows already locked by another.

- Everything lives in a **configurable schema** (`RUNNER_SCHEMA`, default `runner`). This way the runner can use its own Postgres (the `compose.yml` default) or share an existing one, with no name conflicts.
- Migrations run at startup, protected by an **advisory lock** so that several instances starting together do not apply the same migration twice.

## Why

- A single dependency to operate, which matters in a self-hosted product.
- Real transactions: job state, history and scheduling change together or not at all.
- Native uniqueness and locks solve idempotency and leader election with no extra infrastructure.
- It is a proven model (River, Graphile Worker, pg-boss, Solid Queue).

## Known limits

- Lower throughput than Redis at very high volumes (tens of thousands of jobs per second). That is not the target.
- A jobs table with many `UPDATE`s causes bloat: we will need to think about `fillfactor`, vacuum and archiving old jobs. This is also a study topic.
