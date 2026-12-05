*[Leia em português](README.pt-BR.md)*

# Decisions

One file per architecture decision. The number is the stable id: older code, migrations and notes cite the previous Portuguese file names (for example `008-agendamento.md`), which map to the same numbers below.

| # | Title | File | Previous name |
|---|---|---|---|
| 001 | The runner is an independent product | [001-independent-product.md](001-independent-product.md) | `001-produto-independente.md` |
| 002 | Postgres as the queue and as the only storage | [002-postgres-as-queue.md](002-postgres-as-queue.md) | `002-postgres-como-fila.md` |
| 003 | Postgres 18 as the minimum version | [003-postgres-18.md](003-postgres-18.md) | `003-postgres-18.md` |
| 004 | Dashboard embedded in the binary | [004-dashboard.md](004-dashboard.md) | `004-dashboard.md` |
| 005 | Signed HTTP dispatch | [005-http-dispatch.md](005-http-dispatch.md) | `005-despacho-http.md` |
| 006 | Retry with backoff, jitter and dead letter | [006-retry.md](006-retry.md) | `006-retry.md` |
| 007 | Leases, heartbeat, reaper and fencing token | [007-leases.md](007-leases.md) | `007-leases.md` |
| 008 | Scheduling without a leader | [008-scheduling.md](008-scheduling.md) | `008-agendamento.md` |
| 009 | Dashboard in Preact, built by Bun | [009-preact-dashboard.md](009-preact-dashboard.md) | `009-painel-preact.md` |
| 010 | Dashboard authentication, done in Go with no dependencies | [010-dashboard-auth.md](010-dashboard-auth.md) | `010-autenticacao-painel.md` |
| 011 | Durable steps in the app, memory in the runner | [011-durable-steps.md](011-durable-steps.md) | `011-passos-duraveis.md` |
| 012 | MCP server in the binary | [012-mcp.md](012-mcp.md) | `012-mcp.md` |

Each decision also has a Portuguese version at the same name with `.pt-BR.md`.
