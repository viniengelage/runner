# Postgres as a queue

## The `jobs` table

Everything revolves around one table. This is the current version, combining migrations 0003 and 0004:

```sql
CREATE TABLE jobs (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  project_id  uuid NOT NULL REFERENCES projects
                   ON DELETE CASCADE,
  queue       text NOT NULL,
  payload     jsonb NOT NULL,
  state       text NOT NULL DEFAULT 'pending'
              CHECK (state IN ('pending','running',
                               'completed','failed')),
  attempts    integer NOT NULL DEFAULT 0,
  last_error  text,
  worker      text,
  run_at      timestamptz NOT NULL DEFAULT now(),
  created_at  timestamptz NOT NULL DEFAULT now(),
  started_at  timestamptz,
  finished_at timestamptz
);
```

Column by column:

| Column | What for |
|---|---|
| `id` | UUID v7: unique and ordered by creation |
| `project_id` | Whose job it is; isolates projects |
| `queue` | Queue name (`emails`, `default`...) |
| `payload` | The client's JSON, opaque |
| `state` | Where it is in its life cycle |
| `attempts` | How many times it has been picked |
| `last_error` | Message from the last failure |
| `worker` | Which worker picked the job |
| `run_at` | From when it may run (phase 6) |
| `started_at` / `finished_at` | To measure wait and execution |

## The life cycle

![States of a job. The dashed ones arrive in phases 3 and 4.](img/states.png)

Today the path is short: `pending → running → completed | failed`. The dashed arrows show what is coming: **retry** (phase 3) puts a failed job back in the queue after a wait; **expired lease** (phase 4) puts back a job whose worker vanished.

### Why `text` + `CHECK` and not an `ENUM`

Postgres has `ENUM`, but changing it is a pain: adding a value has restrictions inside transactions, and removing one is nearly impossible. Since new states will arrive (`retrying`, `cancelled`), a `CHECK` is simpler to evolve.

## The index that keeps the queue moving

```sql
CREATE INDEX jobs_claim_idx ON jobs (run_at, id)
  WHERE state = 'pending';
```

It is a **partial index**: it only holds the rows where `state = 'pending'`. Three consequences:

1. **It stays small.** The table can have millions of completed jobs; the index stays the size of the current queue.
2. **It matches the query.** The worker's lookup filters by `state = 'pending'` and orders by `run_at, id`. Postgres reads the first entries of the index and stops.
3. **It maintains itself.** When a job leaves `pending`, its entry leaves the index.

There are also `jobs_finished_idx` (for the dashboard's throughput chart) and `jobs_project_idx` (to list a project's jobs).

## Projects and API keys

```sql
CREATE TABLE api_keys (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  project_id uuid NOT NULL REFERENCES projects
                  ON DELETE CASCADE,
  key_hash   bytea NOT NULL UNIQUE,
  prefix     text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
```

The plain-text key (`rk_...`) is shown **only once**, at creation. The database stores only its **SHA-256**. If the database leaks, the keys do not.

> **Why SHA-256 and not bcrypt?** bcrypt exists for passwords: people pick weak passwords, so the hash has to be slow to make guessing harder. An API key is random, with more than 128 bits: there is nothing to guess. And the lookup happens on every request, so it has to be fast and by equality.

The `prefix` stores the start of the key (`rk_ABC123`) so that one day the dashboard can show which key is which, without revealing it.

## The configurable schema

All tables live in a Postgres **schema** (default `runner`, configurable through `RUNNER_SCHEMA`). A schema is a "namespace" inside the database. This allows:

- using the runner's own Postgres (the default);
- or sharing another app's Postgres, such as Lastro's, without name conflicts.

The connection pool sets `search_path` to that schema, so queries write `jobs`, not `runner.jobs`.

`internal/db/db.go`

```go
cfg.ConnConfig.RuntimeParams["search_path"] =
    schema
```

The tests take advantage of this: each test creates its own schema (`test_<timestamp>`), runs the migrations in it and drops it at the end. The tests run in parallel on the same Postgres without one seeing the other's data.

## The known limits

A queue in Postgres suffers from **bloat**: each `UPDATE` creates a new version of the row and leaves the old one for *vacuum* to clean up. A jobs table lives on `UPDATE`. At high volume, this will call for care with `fillfactor`, autovacuum and archiving old jobs. It is recorded as a future study topic.
