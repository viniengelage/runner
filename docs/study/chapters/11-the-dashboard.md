# The temporary dashboard

## Why it exists

Reading `SELECT state, count(*) FROM jobs` in the terminal does not show **concurrency**. A timeline does: the bars overlap, never go above N, and a new job starts the instant another one ends. The dashboard was built to see what the phases do.

It is **temporary** on purpose: a single HTML file, no framework and no build step. The definitive dashboard comes in phase 9.

## How it reaches the browser

`internal/dashboard/dashboard.go`

```go
//go:embed static
var static embed.FS

func Handler() http.Handler {
    sub, _ := fs.Sub(static, "static")
    return http.FileServerFS(sub)
}
```

The HTML is embedded in the binary and served on the `GET /` route. Go's router picks the **most specific** route, so `/api/...` and `/v1/...` keep going to the API handlers, and everything else falls through to the dashboard.

## The management API

The dashboard does not use the public API (`/v1`). It uses a separate API, `/api`, designed for whoever **administers** the runner:

| Route | What for |
|---|---|
| `GET /api/overview` | Counters, throughput, workers |
| `GET /api/timeline` | Jobs from the last N seconds |
| `GET /api/jobs` | List of the most recent |
| `GET /api/jobs/{id}` | Detail of a job |
| `POST /api/jobs/batch` | Generate simulated load |
| `POST /api/jobs/purge` | Delete finished jobs |
| `GET/POST /api/projects` | List and create projects |
| `POST /api/lab/claim` | Run the experiment |

They serve different audiences: `/v1` is used by **apps**, sees one project and authenticates with an API key. `/api` is used by **people**, sees everything and will authenticate with a login in phase 11.

> When this chapter was written, `/api` had no authentication. Phase 11 brought login and cookie sessions: see decision 010.

## The queries behind it

`internal/queue/stats.go` holds the dashboard's reads. Two interesting details:

**Throughput per second.** The database groups finished jobs by second, and Go fills the empty seconds with zero:

```sql
SELECT date_trunc('second', finished_at) AS t,
  count(*) FILTER (WHERE state = 'completed'),
  count(*) FILTER (WHERE state = 'failed')
FROM jobs
WHERE finished_at >= $1
GROUP BY 1
```

`FILTER (WHERE ...)` counts only the rows that pass the filter: two different counts in a single pass.

**Most recent first, for free.** Since the IDs are UUID v7, `ORDER BY id DESC` already sorts by creation. It is the benefit of decision 3 showing up in practice.

## Why migration 0004 existed

To draw the timeline, the dashboard needs to know **which worker** ran each job, even after it finishes. The `locked_by` column was cleared on completion. Migration 0004 renamed the column to `worker` and it started being kept.

## The timeline lanes

![How a worker's jobs are spread across lanes.](img/lanes.png)

Each worker draws **one lane per simultaneous job**. The algorithm, in the dashboard's JavaScript, is greedy:

1. Sort the jobs by start time.
2. Each job goes to the **first free lane** at the moment it starts.
3. If none is free, create a new lane.

The number of lanes of a worker is exactly its peak of simultaneous jobs. Since the semaphore limits it to 10, **there are never more than 10 lanes**. The semaphore from chapter 10 becomes something you can see.

## The lab

The **Lab** tab calls `POST /api/lab/claim`, which runs `lab.RunClaimExperiment`:

- It creates a **temporary schema** (`lab_<timestamp>`), applies the migrations and seeds N jobs.
- It runs each strategy, recording every claim call: worker, start, end, how many jobs, how many duplicates.
- It drops the schema at the end.

Two precautions in the code:

```go
pool, err := db.Connect(ctx, url, schema,
    func(c *pgxpool.Config) {
        c.MaxConns = int32(maxConns)
    })
```

The experiment's pool has **one connection per worker** (plus some slack). With fewer, a worker waiting for a free connection would look like lock contention and spoil the comparison.

```go
if !m.labRunning.TryLock() {
    writeError(w, 409, "busy", ...)
    return
}
defer m.labRunning.Unlock()
```

Two experiments at the same time would compete for the same database and distort the numbers. `TryLock` tries to take the mutex **without waiting**: if it cannot, it responds `409 Conflict`.

In the charts, each bar has a light part (waiting: lock or query) and a dark part (the simulated latency). With `FOR UPDATE`, the bars are almost entirely light: the workers spend most of their time waiting.

## What to watch in the dashboard

- **"Running" never goes above the concurrency** per instance.
- **Fire "30 slow" and right after a "burst"**: the slow ones take the slots and the burst waits in the queue. It is the fairness problem of phase 7.
- **Start a second instance** (`RUNNER_HTTP_ADDR=:8081 make dev`): two workers split the queue on the timeline, without repeating a job.
- **The ghost worker**: a worker with 1 job running for hours. That is the next chapter.
