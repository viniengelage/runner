*[Leia em português](roadmap.pt-BR.md)*

# Roadmap

Each phase delivers something that works and has a study topic. Every phase has a test or script that **provokes the failure** before showing the solution.

| Phase | Deliverable | Study topic | Status |
|---|---|---|---|
| 0 | Skeleton, embedded migrations, `/health`, compose | Go toolchain, `context`, graceful shutdown, advisory lock | ✅ |
| 1 | `jobs` table, `POST /v1/jobs`, worker pool with `SKIP LOCKED` | goroutines, channels, competing for rows | ✅ |
| 2 | Signed HTTP dispatch (HMAC) to the project's endpoint | Protocol contract, timeouts | ✅ |
| 3 | Retry with backoff and jitter, dead letter, cancellation | At-least-once delivery | ✅ |
| 4 | Leases, heartbeat and reaper | Worker that dies in the middle of a job | ✅ |
| 5 | Idempotency keys and deduplication | Why exactly-once is an illusion | ✅ (idempotency key and dedup by key/window; keys do not expire) |
| 6 | Delayed jobs, cron (no leader: row lock + key) | Distributed scheduling without duplicate firing | ✅ |
| 7 | Concurrency per queue and per key, rate limit, fairness between projects | Semaphores, starvation | ✅ (fairness between queues, not by weight) |
| 8 | TypeScript SDK (`sdks/typescript`) and example app | SDK design, end-to-end types | ✅ (not published to npm) |
| 9 | Dashboard: projects, queues, runs, payloads, manual retry | Management API, SPA embedded in the binary | ✅ (Preact, decision 009) |
| 10 | Real time and metrics: live runs, throughput, latency, `/metrics` | LISTEN/NOTIFY → SSE, aggregation | ✅ (no percentiles in the dashboard) |
| 11 | Dashboard auth and teams | Sessions, roles | ✅ (login, session, viewer/operator roles; no teams; decision 010) |
| 12 | Workflows with steps and checkpoint | Durable execution | ✅ (`step.run` and `step.sleep`, one step per call; decision 011) |
| 13 | Docs site and release (Docker image, binaries) | Open source distribution | ✅ (release by tag, CI, SDK ready for npm; no docs site) |

The dashboard does not wait for the end: it starts simple in phase 9, and the following phases add screens for what they build.
