[Português](README.pt-BR.md)

# Benchmarks

The runner next to pg-boss, graphile-worker, River and BullMQ, on one machine, with each tool configured the way its docs suggest for low latency. What the numbers mean, and the plan to improve ours, is in the study guide's chapter 16 (`docs/study/chapters/16-performance.md`).

## Running

```sh
bench/run.sh                                         # every tool, every scenario, 3 runs each
TOOLS="runner river" SCENARIOS=drain REPEAT=1 bench/run.sh
python3 bench/summarize.py bench/results/<file>.jsonl  # median tables
```

Needs Docker (the Postgres from `compose.yml`, and a Redis container for BullMQ that the script starts), Go, Node 22+ and `psql`. Install the Node drivers once with `(cd bench/node && npm install)`. Every run gets a fresh database; BullMQ gets `FLUSHALL`.

## Scenarios

| Scenario | What is timed |
|---|---|
| `enqueue` | N jobs (10,000) sent by C producers (10) at once |
| `drain` | N jobs already waiting, C workers; from the first handler call to the last |
| `latency` | idle workers, a fixed 200 jobs/s for 20 s; from enqueue to the handler starting |

The handlers do nothing: this measures the queue, not the work.

## How each tool is set up

| Tool | Version | Settings |
|---|---|---|
| runner | this repo | the real server, `RUNNER_WORKER_CONCURRENCY=10`; the app is a Node `node:http` server using the TypeScript SDK, so **every job is a signed HTTP round trip** |
| pg-boss | 12.41.0 | `useListenNotify: true`, queue with `notify`, `batchSize: C`, `burstWhenBatchFull`, `pollingIntervalSeconds: 0.5` |
| graphile-worker | 0.18.1 | defaults, `concurrency: C` |
| River | 0.51.2 | `FetchCooldown: 1ms` on both the inserting and the working client |
| BullMQ | 6.7.12 | `concurrency: C`, `removeOnComplete`, Redis 8 without AOF |

The runner's drain preloads the jobs an hour in the future and then makes them all due with one `UPDATE`, so the workers see the whole backlog at once, as the other tools do.

## Results

Apple M4 (10 cores, 16 GB), Postgres 18 in Docker with the default config, median of 3 runs (`results/20261205-010959.jsonl`):

| | runner | graphile-worker | pg-boss | River | BullMQ |
|---|---|---|---|---|---|
| enqueue (jobs/s) | 4,488 | 4,815 | 3,372 | 5,935 | 31,339 |
| drain (jobs/s) | 1,836 | 4,698 | 7,739 | 8,151 | 14,427 |
| latency p50 (ms) | 2.3 | 1.3 | 1.6 | 1.6 | 1.0 |
| latency p95 (ms) | 3.2 | 1.8 | 2.3 | 2.1 | 1.4 |
| latency p99 (ms) | 6.1 | 3.0 | 3.8 | 3.3 | 2.1 |

## Reading them honestly

- **The runner is the only one that calls an app over HTTP per job.** The others run the handler inside the worker process. That is ~1 ms per job the others do not pay, and it buys serverless apps, any language and limits in one place. In-process tools win on raw numbers by design.
- **Drain is where the runner is behind for reasons of its own, not HTTP.** The handler takes ~1 ms of a ~5.5 ms cycle; the rest is the claim and the complete. Chapter 16 has the measurements and the plan.
- **BullMQ is Redis**, in memory and without AOF here. It is the reference for the ceiling, not a target for a Postgres queue.
- One laptop, other containers running, default Postgres. Compare tools within one run, not against numbers from another machine.
