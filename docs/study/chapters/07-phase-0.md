# Phase 0: the skeleton

## What happens when the runner starts

`runner serve` does, in order:

1. Reads the configuration (`internal/config`).
2. Applies pending migrations (`internal/db/migrate.go`).
3. Opens a connection pool to Postgres.
4. Starts the HTTP API and the worker pool, side by side.
5. Waits for a signal to shut down.

## The entry point

`cmd/runner/main.go`

```go
func main() {
    // ...
    ctx, stop := signal.NotifyContext(
        context.Background(),
        os.Interrupt, syscall.SIGTERM,
    )
    defer stop()

    logger := slog.New(
        slog.NewTextHandler(os.Stdout, nil))

    if err := run(ctx, os.Args[1:], logger);
        err != nil {
        logger.Error("runner stopped", "err", err)
        os.Exit(1)
    }
}
```

Two ideas here:

- **The `ctx` is born at the top** and goes down to everyone. When `SIGTERM` arrives (what `docker stop` sends), it is cancelled and each component starts shutting down.
- **`main` is thin.** The logic lives in `run`, which returns an `error`. This makes testing easier and keeps a single exit point.

`slog` is the standard library's structured logger: instead of sentences, key and value pairs (`job=... attempt=2`), easy to filter.

## Configuration

`internal/config/config.go`

```go
func Load() (Config, error) {
    c := Config{
        DatabaseURL: os.Getenv("DATABASE_URL"),
        Schema:   envOr("RUNNER_SCHEMA", "runner"),
        HTTPAddr: envOr("RUNNER_HTTP_ADDR", ":8080"),
    }
    var errs []error
    c.WorkerConcurrency, errs = intEnv(
        "RUNNER_WORKER_CONCURRENCY", 10, errs)
    // ...
    return c, errors.Join(errs...)
}
```

A detail: the errors are **accumulated** and returned together with `errors.Join`. If three variables are wrong, the message shows all three at once, instead of one per attempt.

The schema name is validated with a regular expression, because it goes into the SQL as an identifier. Free text is never interpolated into SQL.

## Embedded migrations

The migrations are numbered `.sql` files in `migrations/`, embedded in the binary with `go:embed`. The `schema_migrations` table records which ones have already run.

`internal/db/migrate.go` (summarized)

```go
for _, name := range files {
    version := strings.TrimSuffix(name, ".sql")
    if applied[version] {
        continue
    }
    body, _ := migrations.FS.ReadFile(name)
    err = pgx.BeginFunc(ctx, conn,
        func(tx pgx.Tx) error {
            tx.Exec(ctx, string(body))
            tx.Exec(ctx, `INSERT INTO
              schema_migrations (version)
              VALUES ($1)`, version)
            // ...
        })
}
```

Each migration runs **in a transaction**, together with its record in `schema_migrations`. If the migration fails halfway, nothing is left half applied.

> **Rule**: an applied migration is never edited. When the dashboard needed to change the `locked_by` column, **0004** was created, and 0003 was not edited. Databases that had already run 0003 would never see the edit.

## The first concurrency problem

Imagine three runner replicas starting at the same time during a deploy. All three try to apply the migrations. What happens?

![Two instances applying migrations, without and with a lock.](img/migrate_race.png)

### Experiment: remove the lock

The `TestMigrateConcurrently` test starts **five simultaneous migrations** on the same schema. With the lock removed, it fails:

```text
ERROR: duplicate key value violates unique
constraint "pg_namespace_nspname_index"
```

Surprise: even `CREATE SCHEMA IF NOT EXISTS` has a race. `IF NOT EXISTS` checks and creates in two steps. Two transactions check "does not exist" at the same time, both try to create, and the second hits the uniqueness of Postgres's internal catalog.

### The fix: advisory lock

```go
lockKey := "runner.migrate." + schema
conn.Exec(ctx,
    "SELECT pg_advisory_lock(hashtext($1))",
    lockKey)
defer conn.Exec(context.Background(),
    "SELECT pg_advisory_unlock(hashtext($1))",
    lockKey)
```

An **advisory lock** is a mutex that lives in Postgres, identified by a number. Postgres does not know what it protects: the meaning is agreed upon by whoever uses it ("advisory" means consultative). `hashtext` turns the name into a number.

The first instance takes the lock. The others **wait in line**. When they get in, the migrations are already in `schema_migrations` and they do nothing.

An important detail: the function uses **a single connection**, not the pool. A session advisory lock belongs to the connection that took it. With a pool, the `unlock` could go out through another connection and release nothing.

> This pattern comes back in phase 6: to make sure only **one** instance runs the cron, all of them try to take the same advisory lock, and whoever gets it becomes the leader.

## The HTTP server and shutdown

`internal/httpapi/server.go`

```go
errCh := make(chan error, 1)
go func() {
    errCh <- srv.ListenAndServe()
}()

select {
case err := <-errCh:
    return err
case <-ctx.Done():
}

shutdownCtx, cancel := context.WithTimeout(
    context.Background(), 10*time.Second)
defer cancel()
return srv.Shutdown(shutdownCtx)
```

This snippet is a summary of concurrency in Go:

- `ListenAndServe` **blocks** while the server runs, so it goes into a goroutine.
- The `select` waits for whatever comes first: the server breaking (port in use, for example) or the shutdown request.
- `Shutdown` stops accepting new connections and waits up to 10 seconds for those in progress. Nobody gets a connection cut in the middle of a deploy.
- The channel has capacity 1 so the goroutine can send the error and finish, even if nobody is listening anymore.

## The `/health`

```go
mux.HandleFunc("GET /health", health(d.Pool))
```

It answers `200` if the database responds to a `ping` within 2 seconds, and `503` otherwise. This is what orchestrators (Docker, Kubernetes) use to know whether the instance is alive.

The `"GET /health"` syntax comes from Go's standard library router: method and path in the same string. For a project this size, no web framework is needed.
