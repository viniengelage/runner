*[Leia em português](temporary-dashboard.pt-BR.md)*

# Temporary dashboard

Run `make dev` and open http://localhost:8080.

A single HTML file (`internal/dashboard/static/index.html`), with no build, embedded in the binary with `go:embed`. It queries the management API (`/api/...`) every second. It is there to **see** what the phases do while they are being built; in phase 9 it becomes the React dashboard (decision 004).

> Since phase 11, the management API requires a session: sign in through the dashboard (`/`) and then open `/lab.html` (decision 010).

## Live

- **Counters and throughput**: jobs per state and jobs finished per second over the last minute.
- **Fire load**: enqueues N simulated jobs with a random duration and a percentage that fails or panics. The presets cover the scenarios from the notes.
- **Worker timeline**: each worker gets one lane per concurrent job (a slot). A worker's height shows how many slots it used, and never exceeds the concurrency.
- **Recent jobs** and **job detail**: the lifecycle separates time **in the queue** (until the claim) from time **running**.

## Lab

Runs the phase 1 claim experiment (`internal/lab`) in a temporary schema and draws each claim call from each worker, with the same time scale for the three strategies. The light part of a bar is waiting (lock or query), the dark part is the simulated latency.

## What to look for

- In the timeline, the "ghost" worker with 1 job running for a long time is the job abandoned at shutdown in phase 1. It stays there until phase 4.
- Start a second instance (`RUNNER_HTTP_ADDR=:8081 make dev`) and fire a burst: two workers split the queue in the timeline, with no repeated job.
- Fire "30 slow" and right after a "burst": the slow ones take the slots and the burst waits **in the queue**. It is the fairness problem of phase 7.

## Schema change

Migration `0004` renamed `locked_by` to `worker` and started keeping it after the job finishes, so the dashboard can draw the history. It was a new migration, not an edit to `0003`: applied migrations are immutable, because databases that already ran `0003` would never see the edit.
