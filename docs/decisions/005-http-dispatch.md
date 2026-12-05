*[Leia em português](005-http-dispatch.pt-BR.md)*

# 005: Signed HTTP dispatch

**Date:** 2026-12-04

## Context

Up to phase 1 the worker ran a simulated handler. To run real code, the runner needs to call the client's app. The options: the app pulls jobs (long polling, like pg-boss and River), the runner pushes over HTTP (like trigger.dev, Inngest, QStash and webhooks in general), or a runner worker process embedded in the app.

## Decision

The runner **pushes**: it makes an HMAC-signed `POST` to the project's endpoint (details in [`docs/protocol.md`](../protocol.md)).

- **One endpoint per project**, with the queue in the body. The SDK routes by queue. One endpoint per queue would multiply configuration with no gain.
- **Stripe-style signature**: `t=<unix>,v1=<hmac>`, with the timestamp inside the HMAC. The format with a `v1` key allows changing the algorithm and rotating secrets without breaking clients.
- **Secret in plain text in the database.** The API key is stored as a hash because we only need to check it; the signing secret has to be available to sign. Whoever reads the database can forge calls to the app; it is the same model as any webhook provider.
- **Redirects are not followed.** In practice a redirect is a misconfigured endpoint (`http` → `https`, a login page), and following it would send the payload somewhere else.
- **`simulate://`** is an explicit endpoint that keeps the fake handler, for the dashboard and the demos. Projects without an endpoint fail with a clear error instead of silently falling into the simulator.

## Why

- **The app does not need a worker process**: serverless, a Bun app, anything that receives HTTP works. The runner concentrates concurrency, retry and scheduling.
- **The contract is HTTP + JSON + HMAC**: any language implements it in a few lines, and the SDK becomes a convenience, not a requirement.
- Signature instead of fixed IP or mTLS: it works behind any proxy and it is what developers already know from webhooks.

## Costs

- **The app has to be reachable** by the runner. In dev, the local runner calls `localhost`; in production, an internal network or a public URL.
- **A timeout becomes ambiguity**: if the response does not arrive, the runner does not know whether the job ran. The app has to be idempotent by `id` (phase 5 goes deeper).
- A job takes a worker slot for the whole HTTP call. For long jobs, phase 4 (heartbeat) and maybe an async mode ("accepted, I will tell you when done") solve it.
- The endpoint is configured by the runner administrator, so calls to the internal network (SSRF) are expected. If projects are ever created by third parties, destinations will need to be restricted.
