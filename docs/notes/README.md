*[Leia em português](README.pt-BR.md)*

# Notes

What each phase built and what the labs showed. The reasons behind each choice are in [`docs/decisions/`](../decisions/).

| Note | Topic |
|---|---|
| [phase-0](phase-0.md) | Skeleton |
| [phase-1](phase-1.md) | Queue and workers |
| [phase-2](phase-2.md) | Signed HTTP dispatch |
| [phase-3](phase-3.md) | Retry, backoff, dead letter |
| [phase-4](phase-4.md) | Leases, heartbeat and reaper |
| [phase-5](phase-5.md) | Idempotency keys |
| [phase-6](phase-6.md) | Delayed jobs and cron |
| [phase-7](phase-7.md) | Concurrency limit per queue, per-key limit, rate limit and round robin between queues |
| [phase-8](phase-8.md) | TypeScript SDK |
| [phase-10](phase-10.md) | Real time and metrics |
| [phase-12](phase-12.md) | Durable steps |
| [performance-1](performance-1.md) | Performance round 1: profiling the drain, the claim, batched completes |
| [temporary-dashboard](temporary-dashboard.md) | The single-file HTML dashboard used during the early phases, and its lab |

Phases 9 and 11 have no note: their reasoning is in decisions 009 and 010.

Older code, comments and migrations cite these notes by their previous Portuguese names: `docs/notes/fase-N.md` is now `docs/notes/phase-N.md`, and `docs/notes/painel-temporario.md` is now `docs/notes/temporary-dashboard.md`.
