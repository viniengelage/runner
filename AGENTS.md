# Instructions for agents

**Integrating the runner into an app?** Follow [`docs/integration.md`](docs/integration.md). This file is for working *on the runner*.

## Map

| Path | What it is |
|---|---|
| `cmd/runner` | binary: `serve`, `migrate`, `health`, `project ...` |
| `internal/queue` | jobs in Postgres: enqueue, claim (SKIP LOCKED, per-queue and per-key limits, rate limit, round robin across queues), fenced finish and steps (decision 011), leases, reaper |
| `internal/worker` | pool: claim → execute → Complete/Retry/Fail, heartbeat, retry with backoff |
| `internal/notify` | "job ready" and "changed" signals: immediate in-process, batched `pg_notify` across instances (never inside the job's transaction, see `docs/notes/phase-10.md`) |
| `internal/metrics` | `/metrics` in the Prometheus format, no dependency |
| `internal/dispatch` | the production `worker.Handler`: signed POST to the project's endpoint |
| `internal/users` | dashboard accounts, roles, sessions and the shared sign-in limit (decision 010); created by `runner user add` |
| `internal/schedule` | leaderless cron (row lock + idempotency key) |
| `internal/httpapi` | `/v1` API (Bearer API key), the dashboard's `/api` (cookie session, `session.go`) and the MCP server at `/mcp` (`mcp.go`, decision 012) |
| `internal/docs`, `embed.go` | the `site/content/docs` pages embedded in the binary, with search, for the MCP server |
| `internal/protocol` | the contract with apps: envelope and signature. A change here is a breaking change |
| `migrations/` | embedded SQL, applied in order. **Never edit a committed migration**: add a new one. Old migrations cite doc paths from before the English rename; `docs/decisions/README.md` and `docs/notes/README.md` map them |
| `sdks/typescript` | SDK (client + Fetch API handler), no dependencies |
| `web/` | Preact dashboard (decision 009). `bun run build` writes `internal/dashboard/static/`, which is committed |
| `site/` | docs site in English and Portuguese (Fumadocs, static export, `/en` and `/pt`), not in the image. The protocol pages include `docs/protocol.md` and `docs/protocol.pt-BR.md` |
| `design/` | `Runner.fig` (OpenPencil) and `design-system.md`: the screens and tokens the dashboard follows |
| `docs/protocol.md` | the HTTP contract, source of truth for SDKs |
| `docs/decisions/`, `docs/notes/` | why each phase was built the way it was, and what the labs showed |
| `docs/study/` | study guide (EPUB, `scripts/build-study.sh [en|pt-BR]`) |

## Rules

- English first, Portuguese as an option. Code, comments, names, logs, file and folder names, and commit messages in English.
- Docs: English in `x.md`, the Portuguese version in `x.pt-BR.md` next to it, with a link to each other on the first line (study chapters and the protocol files go without that line, since they are bundled or included). Change one, change the other.
- Comments only for the why or a constraint the code cannot show, never to restate the line. Bug history goes to `docs/notes/`, not into the code.
- Every concurrency guarantee has a test that breaks when the protection is turned off (see `TestSchedulerFiresOnce`, `internal/queue/claim_test.go`). Keep that pattern.
- The runner is an independent product (decision 001): nothing specific to one client in the code.
- Dashboard and site in English and Portuguese, English by default. In the dashboard every visible string goes through `tr('pt', 'en')` (`web/src/i18n.ts`), both languages side by side; dates and numbers through the formatters in `format.ts`, which follow the language. In the site each page is `x.mdx` (English) with `x.pt.mdx` (Portuguese) and `meta.json` with `meta.pt.json`, English slugs.
- Dashboard: tokens only from `design/design-system.md`; the brand color only on the main action, the active item, focus and links. In Preact 11 a number in `style` gets no `px`: write `'8px'`.
- Changed the protocol? Update `docs/protocol.md`, `docs/protocol.pt-BR.md`, `internal/protocol` and the SDK together, with the test vector on both sides.

## Before saying it works

```sh
make db                                   # dev Postgres (port 5434)
gofmt -l . && go vet ./... && make test   # go test -race; needs the database
(cd sdks/typescript && bun test && bunx tsc --noEmit)
(cd web && bunx tsc --noEmit && bun run build --check)   # dashboard built and committed up to date
(cd site && bun run build)                # docs site
```

For behavior across processes (crashes, several instances), use the labs in `scripts/lab-*.sh`.
