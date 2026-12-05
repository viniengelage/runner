# The architecture

## Overview

![The runner's components. The dashed ones do not exist yet.](img/architecture.png)

The runner is **a single Go binary** that holds everything:

- **Public API** (`/v1/...`): where apps enqueue jobs. Authenticated by a project API key.
- **Management API** (`/api/...`): what the dashboard queries. No authentication yet (phase 11).
- **Dashboard**: an HTML page embedded in the binary.
- **Worker pool**: goroutines that pick jobs from the queue and run them.
- **Scheduler** (phase 6) and **Reaper** (phase 4): coming later.

And **one Postgres**, where everything lives: projects, keys, jobs and history.

Deploying is a Docker image and a database. No Redis, RabbitMQ or separate front-end server.

## Decision 1: an independent product

The runner was born for Lastro, but it **does not belong** to Lastro. This was decided early and changes a lot:

- **Opaque payload.** The runner stores JSON and does not know what an "invoice" or a "reminder" is.
- **Several projects from the start.** One instance serves Lastro and any other app. Each project has its own API key.
- **The product is the HTTP contract.** Both ends (how to enqueue and how the runner calls your app) will be specified in a protocol document. The TypeScript SDK is just the first client of that contract. Someone can write one in Python without reading the Go code.
- **Own database by default.** Sharing Lastro's Postgres is just a deploy option: point `DATABASE_URL` at it and pick the schema name.

## Decision 2: Postgres as a queue

The obvious alternative would be Redis. The runner uses **only Postgres**:

- **A single dependency.** In a self-hosted product, every extra piece is one more piece for someone to operate.
- **Real transactions.** Job state, history and scheduling change together or not at all.
- **Native locks and uniqueness.** They solve contention between workers, idempotency and leader election without extra infrastructure.
- **Proven model.** River (Go), Graphile Worker (Node), pg-boss (Node) and Solid Queue (Rails) do the same.

The price: lower throughput than Redis at huge volumes (tens of thousands of jobs per second). That is not the target.

Chapter 6 goes into the details.

## Decision 3: the runner calls your app (phase 2)

There are two execution models:

1. **Library**: tasks are Go functions registered in the runner itself. This is the model of asynq and River. It only works for Go apps.
2. **HTTP dispatch**: the runner sends a signed `POST` to an endpoint in your app, and the app runs the task. This is the model of Inngest and QStash. It works for any language.

The runner uses the second, because Lastro is TypeScript and the goal is to serve any project. Until phase 2, a **simulated handler** plays the part of the app.

## Decision 4: Postgres 18

The runner requires Postgres 18 to use `uuidv7()` as the primary key. A UUID v7 starts with a timestamp, so:

- New IDs are always "greater" than old ones and go **at the end** of the B-tree index, instead of scattered. On a table that takes many inserts, this reduces I/O.
- Sorting by `id` is sorting by creation. The dashboard uses this to list the most recent jobs.

## Decision 5: embedded dashboard

The final dashboard (phase 9) will be React + Vite + TanStack, compiled and **embedded in the binary** with `go:embed`. One port, one process: the model of Grafana and Temporal UI. Today's temporary dashboard already follows this model, only with a plain HTML page.

## Where the decisions are

Each decision has a record in `docs/decisions/`, with context, decision and consequences:

| File | Subject |
|---|---|
| `001-independent-product.md` | Multi-project, HTTP contract, single binary |
| `002-postgres-as-queue.md` | Postgres, configurable schema, advisory lock |
| `003-postgres-18.md` | `uuidv7()` and minimum version |
| `004-dashboard.md` | Embedded SPA, separate APIs, SSE |
