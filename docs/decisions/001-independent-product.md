*[Leia em português](001-independent-product.pt-BR.md)*

# 001: The runner is an independent product

**Date:** 2026-12-02

## Context

The runner is born to serve Lastro's bots and scheduled notices, but the goal is for it to serve any project and become an open source self-hosted product, with a dashboard and documentation.

## Decision

- The runner knows no client. Payload is opaque JSON; no domain concepts in the code or in the schema.
- **Multi-project from the start**: each project has its own API key, dispatch endpoint, queues and limits.
- **The product is the HTTP contract**: the API to enqueue and the dispatch protocol (how the runner calls the client's endpoint). Both are specified in `docs/protocol.md`. The SDKs are clients of this contract; TypeScript is the first.
- **A single binary** (API, workers, scheduler and dashboard), with the migrations and the interface embedded via `go:embed`. Deploy is a Docker image and a Postgres.
- Server, SDKs, dashboard and docs live in the same repository, because the protocol and its clients evolve together.

## Consequences

- Lastro integrates like any other project: through the SDK.
- Features that only make sense in one case (such as enqueueing in the same transaction of a shared database) come in as optional, never in the core.
