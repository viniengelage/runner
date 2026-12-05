*[Leia em português](004-dashboard.pt-BR.md)*

# 004: Dashboard embedded in the binary

> The choice of React + TanStack was replaced by [decision 009](009-preact-dashboard.md) (Preact + Bun). The rest still holds.

**Date:** 2026-12-02

## Decision

- SPA in **React + Vite + TanStack (Router, Query, Table)** in the `web/` folder. The build becomes static files that Go embeds with `go:embed` and serves at the same address as the API.
- The dashboard talks to a **management API** (`/api/...`, authenticated by session), separate from the **public API** (`/v1/...`, authenticated by project API key). They are different audiences with different permissions.
- **Real time** with Server-Sent Events fed by Postgres `LISTEN/NOTIFY`, with no extra broker.
- Metrics come from aggregations in Postgres for the dashboard and from a `/metrics` endpoint in Prometheus format for those who already have observability.

## Why

- Self-hosting stays simple: one binary, one port, no separate frontend server. It is the model of Grafana, Temporal UI and River UI.
- A frontend stack the author already knows, so the study stays on Go and architecture.
- SSE is one-way and passes through any HTTP proxy; the dashboard only needs to receive events.
