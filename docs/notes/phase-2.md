*[Leia em português](phase-2.pt-BR.md)*

# Phase 2: signed HTTP dispatch

## What's in it

- **Migration 0005**: `projects.endpoint_url` and `projects.signing_secret`. Old projects become `simulate://`, so phase 1 behavior does not change.
- **`internal/protocol`**: `Sign` and `Verify`, the envelope and the header names. It is the contract in code ([`docs/protocol.md`](../protocol.md)).
- **`internal/dispatch`**: the `Dispatcher`, which implements `worker.Handler`. It fetches the project's endpoint, builds the envelope, signs it and makes the `POST`. The worker did not change at all: it just got another handler.
- **CLI**: `project create <slug> --endpoint URL`, `project endpoint <slug> <url>`, `project secret <slug>`.
- **`RUNNER_DISPATCH_TIMEOUT`** (default 30 s).
- **`scripts/receiver.ts`**: a Bun app that verifies the signature and runs the job. It is the TypeScript side of the contract and a draft of the SDK.

## Why the worker did not change

The pool calls `handler.Handle(ctx, job)` and only cares whether an error came back. In phase 1 the handler was `Simulate`; now it is the `Dispatcher`. That is the advantage of a **small interface** in Go: `Handler` has a single method, and any type with that method fits, without declaring `implements`. The worker tests keep using `HandlerFunc` and `Simulate`, with no HTTP at all.

## Running with a real app

```sh
make dev   # terminal 1, runner on :8080

# terminal 2
KEY=$(go run ./cmd/runner project create meu-app --endpoint http://localhost:3000/jobs)
RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret meu-app) bun scripts/receiver.ts

# terminal 3
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue":"emails","payload":{"sleep_ms":200}}'
```

## The experiment: the app did it, the runner thinks it failed

With `RUNNER_DISPATCH_TIMEOUT=1s`, three jobs: a fast one, one that fails, one that takes 2.5 s.

```
runner (GET /v1/jobs/<id>)                                         receiver.ts
completed  null                                                    ✓ emails/05628aa8 #1 done
failed     app answered 500: smtp down                             ✗ emails/29caedb0 #1 failed: smtp down
failed     no answer within 1s (the app may still have run the job) ✓ emails/7d0142a7 #1 done (but the runner had already hung up)
```

The third line is the point of the phase. **The database says `failed`, but the email was sent.** The runner waited 1 s, gave up and closed the connection. The receiver was not watching for that and finished the work anyway.

And there is no way for the runner to know. From its side, "the app never received it", "the app is processing" and "the app finished, but the response got lost" look the same: silence. It is the **two generals problem**: no number of messages gives both sides certainty at the same time.

The consequences drive the next phases:

- **Phase 3 (retry)** will resend this job. If the app does not protect itself, the email goes out twice. That is why the protocol says `id` is the app's idempotency key.
- **Phase 5** shows why "exactly-once" is, in practice, **at-least-once + idempotency** on the receiving side.

It is also in a test: `go test -run TestTimeoutWhileAppKeepsWorking -v ./internal/dispatch/`.

## The experiment: attacking the receiver

With the receiver running, forge requests with `openssl`:

```sh
BODY='{"id":"x","queue":"emails","attempt":1,"payload":{},"created_at":"2026-12-04T00:00:00Z"}'

# replay: valid signature, but from 10 minutes ago
T=$(( $(date +%s) - 600 ))
SIG=$(echo -n "$T.$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | awk '{print $NF}')
curl -X POST localhost:3000/jobs -H "Runner-Signature: t=$T,v1=$SIG" -d "$BODY"
# → 401 signature expired

# tampering: fresh signature, body changed after signing
T=$(date +%s)
SIG=$(echo -n "$T.$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | awk '{print $NF}')
curl -X POST localhost:3000/jobs -H "Runner-Signature: t=$T,v1=$SIG" -d "${BODY/x/y}"
# → 401 signature mismatch
```

Why each piece exists:

- **HMAC** instead of a fixed token in the header: a token leaked in a log is valid forever and for any body. The HMAC proves that whoever signed has the secret *and* that the body did not change.
- **Timestamp inside the HMAC**: without it, a captured request (proxy log, debug tool) can be resent at will. Since `t` is part of what was signed, the attacker cannot update it.
- **5-minute tolerance** and not 5 seconds: the runner's and the app's clocks are never exactly the same.
- **Constant-time comparison** (`hmac.Equal`, `timingSafeEqual`): a plain `==` stops at the first different byte. By measuring response time, you can discover the signature byte by byte.
- **Sign the raw body**: `JSON.parse` + `JSON.stringify` can change spaces and key order, and the signature no longer matches.

## Go concepts that showed up

**`context.WithTimeout`**: the same `context` from phase 0, now with a deadline. The HTTP request is created with `http.NewRequestWithContext(ctx, ...)`; when the deadline passes, Go closes the connection and `client.Do` returns an error that satisfies `errors.Is(err, context.DeadlineExceeded)`. If shutdown cancels the job's context, the same request is aborted.

**Error types**: `HTTPError` and `TimeoutError` are structs that implement `Error() string`. The caller uses `errors.As(err, &httpErr)` to recover the status. It is the equivalent of `instanceof` on an error class in TypeScript, and it is what phase 3 will use to decide what to retry.

**`io.LimitReader`**: the error response body can be huge (a 2 MB HTML page). We read only 1 KB for `last_error`, discard up to 64 KB so the connection can be reused, and close.

## What was left out (on purpose)

- **Retry**: every failure is still final. Phase 3.
- **Telling 4xx from 5xx**: the status is already in `HTTPError`, but for now it changes nothing.
- **Jobs longer than the timeout**: phase 4 (heartbeat).
- **Endpoint cache**: each job does a primary-key `SELECT` on the project. It is cheap, and an endpoint change takes effect on the next job, with no cache to invalidate.
