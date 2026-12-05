*[Leia em português](phase-0.pt-BR.md)*

# Phase 0: skeleton

## What's in it

- `cmd/runner/main.go`: the binary. Subcommands `migrate` and `serve`.
- `internal/config`: reads environment variables. In Go, `internal/` cannot be imported by other modules: it is the project's private API.
- `internal/db`: connection pool and migrations.
- `internal/httpapi`: HTTP server with `GET /health`.
- `migrations/`: SQL embedded in the binary.

## Go concepts that showed up

**`context.Context`**: a cancellation signal that runs through the program. `main` creates a context that is cancelled on Ctrl+C or on the `SIGTERM` from `docker stop`, and passes it to everything. Anything doing long work watches `ctx.Done()` and stops. It will be the central mechanism of the workers: "finish the current job and stop taking new ones".

**Errors are values**: there is no `throw`. Each function returns `(result, error)` and the caller decides. `fmt.Errorf("connect: %w", err)` wraps the error with context, forming a trail like `apply migration 0001: ERROR: ...`.

**`defer`**: schedules something to run when the function ends, no matter what happens. Used to close the connection and release the lock.

**goroutine + channel + select** (in `httpapi/server.go`): the HTTP server runs in a goroutine (`go func() {...}()`), a lightweight "thread" managed by Go. `main` sits in a `select` waiting for whichever comes first: the server breaking (`errCh`) or the shutdown request (`ctx.Done()`). On shutdown, `srv.Shutdown` stops accepting connections and waits up to 10 seconds for in-flight requests.

## The experiment: why the advisory lock

`migrate_test.go` runs **5 migrations at the same time** on the same schema, simulating 5 runner replicas starting together.

Without `pg_advisory_lock`, the test fails:

```
ERROR: duplicate key value violates unique constraint "pg_namespace_nspname_index"
ERROR: duplicate key value violates unique constraint "pg_type_typname_nsp_index"
```

In other words, **even `CREATE ... IF NOT EXISTS` has a race**: two transactions check "does not exist" at the same time and both try to create. The second one hits the uniqueness of the Postgres catalog.

The advisory lock is a mutex that lives in Postgres, identified by a number (`hashtext('runner.migrate.<schema>')`). The first instance takes it, the others wait in line; when they get in, the migrations are already in `schema_migrations` and they do nothing. It is the same pattern we will use in phase 6 to elect which instance runs the scheduler.

To reproduce: replace `pg_advisory_lock(hashtext($1))` with `$1::text` in `migrate.go` and run `go test -count=5 ./internal/db/`.
