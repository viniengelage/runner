# The map of the repository

## The folders

```text
runner/
├── cmd/runner/main.go      the binary
├── internal/
│   ├── config/             environment variables
│   ├── db/                 pool and migrations
│   │   └── dbtest/         isolated schema for tests
│   ├── projects/           projects and API keys
│   ├── queue/              the queue: jobs SQL
│   ├── worker/             the worker pool
│   ├── httpapi/            HTTP routes
│   ├── lab/                experiments
│   └── dashboard/          the dashboard (HTML)
├── migrations/             SQL, embedded
├── scripts/demo.sh         generates load via curl
├── docs/
│   ├── decisions/          decision records
│   ├── notes/              notes for each phase
│   └── roadmap.md
├── compose.yml             development Postgres
└── Makefile                shortcuts: dev, test, psql
```

## Who depends on whom

![Dependencies between the packages. The arrows point to what is used.](img/packages.png)

The rule is simple: **arrows only go down**. `main` knows everyone; `queue` and `db` know no one above them.

- **`queue`** is the heart: all the SQL for the `jobs` table lives here. It knows nothing about HTTP or goroutines.
- **`worker`** uses `queue` to pick and finish jobs, but does not know what the job does: that belongs to the `Handler`.
- **`httpapi`** translates HTTP into calls to `queue` and `projects`.
- **`main`** assembles the pieces and decides what runs.

This separation makes it possible to test the worker pool without HTTP, and to swap the simulated handler for HTTP dispatch in phase 2 without touching the pool.

## Why `internal/`

In Go, a package inside `internal/` **can only be imported** by its own module. It is the way of saying "this is an implementation detail". When the runner becomes open source, nobody will accidentally depend on the `queue.Store` struct: the public contract is the HTTP API.

## The everyday commands

| Command | What it does |
|---|---|
| `make dev` | Starts Postgres and the server on `:8080` |
| `make test` | Runs the tests with the race detector |
| `make psql` | Opens a SQL shell in the `runner` schema |
| `make build` | Builds `bin/runner` |
| `scripts/demo.sh 200` | Enqueues 200 jobs via HTTP |

And the binary has three subcommands:

```text
runner serve                  API + workers
runner migrate                only applies migrations
runner project create <slug>  creates a project and
                              prints the API key
```
