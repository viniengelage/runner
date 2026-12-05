*[Leia em português](performance-1.pt-BR.md)*

# Performance, round 1: from 1,100 to 8,800 jobs/s in a drain

The plan is chapter 16 of the study guide. This note is what was measured, what changed and what did not make it. Everything below is a drain of 30,000 jobs with 10 workers, measured with `bench/profile.sh` (Apple M4, Postgres 18 in Docker, the Node app from `bench/node`), one run per row unless it says otherwise. Runs vary by about ±8%.

## What the profile showed first

`bench/profile.sh` runs the drain with pprof (`RUNNER_PPROF_ADDR`), `pg_stat_statements` and the new claim metrics. The first run, before any change, at 1,098 jobs/s:

- **The claim read every pending job, every time.** The managed-queue query had `EXISTS (pending jobs of this queue)`. The planner turned it into a semi-join that started from `jobs`: a sequential scan of all pending rows, hashed, then matched against `queues`. With no managed queue at all, that was 2.2 ms per claim with 30,000 pending, and it grew with the backlog. That is why 30,000 jobs drained slower (1,098/s) than 10,000 (1,836/s).
- **The commits nobody could explain were reads.** Per job, the dispatcher read the project's endpoint and the job's steps: two autocommit statements, two commits. 99,763 commits for 31,000 jobs. The steps query also compared `job_id::text = $1`, which no index can serve.
- **3,483 sockets in TIME_WAIT** toward the app in 4 s: `http.DefaultTransport` keeps 2 idle connections per host, and there were 10 workers.
- **The runner itself was mostly waiting:** 32% of one core. `log/slog` did not show up yet.

## What changed, in order

| Change | Drain (jobs/s) | Commits per job |
|---|---|---|
| before | 1,098 | 3.2 |
| claim: the check for due jobs as a scalar subquery; no transaction when no queue has a limit; HTTP transport keeping one idle connection per worker; no steps query for jobs without steps | 3,842 | 2.1 |
| the project's endpoint and secret read once per second, not once per job | 4,068 | 1.2 |
| results written in batches by a completer, the slot freed when the app answers | 6,377 | 0.4 |
| low watermark: a freed slot waits up to 1 ms for half the slots | ~7,100 (2 runs) | |
| two claims in flight | ~8,800 (2 runs) | |

Three in flight measured the same as two (8,054 and 9,443), so it stays at two.

## What did not make it

- **A bigger pgx pool** (workers + 8 instead of one per CPU). It looked like the claim was waiting for a connection; the drain did not move (3,708/s). Reverted. What did stay from that attempt: `pool_max_conns` in `DATABASE_URL` used to break `migrate`, which opened a plain connection and sent it to Postgres as a setting.
- **The watermark and the second claim, the first time.** Tried before the completer, they changed nothing: each job still spent ~0.75 ms writing its own result, and the slots, not the claim, were the limit. After the completer, the fetch loop was inside a claim 93% of the time, and the same two changes gave +10% and +25%. Order matters: measure which stage is the ceiling now, not which one was before.

To find that out, a temporary stopwatch per stage (not committed) split one slot's cycle: 0.37 ms reading the project, 0.88 ms of HTTP, 0.75 ms writing the result, ~0.6 ms waiting for a claim. The two database steps took longer than the HTTP call. A plain `SELECT 1` takes 0.15 ms between macOS and Postgres in Docker when idle, and several times that under load.

## What the tests break

| Guarantee | Test | Without the protection |
|---|---|---|
| A limit set by another instance holds before this one rechecks | `TestNewLimitHoldsBeforeRecheck` | without `NOT EXISTS (... managed)` in `claimInTurns`, the store that still believes no queue has a limit takes 9 jobs from a queue limited to 2 |
| A batch of results is fenced job by job | `TestBatchCompleteFencesEachJob` | without `attempts = done.attempts`, a stale attempt 1 in the same batch as a valid job completes the job over attempt 2 |
| Overlapping claims never exceed the slots | `TestOverlappingClaimsStayWithinConcurrency` | a claim that asks for 2 more than it reserved: 24 handlers at once with `Concurrency: 4` |
| The watermark does not strand a slot | `TestFreedSlotUnderTheMarkIsUsed` | if the 1 ms timer does not trigger a claim, one free slot under the mark waits for the long jobs |
| One idle connection kept per worker | `TestReusesConnections` | with the default 2 per host, 300 jobs open 85 connections instead of ~10 |

## What it costs

- **A result can wait in memory** for the length of one write (under a millisecond in the drain). If the process dies there, the job is still `running` in the database, and the reaper gives it back when the lease expires: it runs again. At-least-once already allowed that; the window is just a little wider than the single write it replaced.
- **An endpoint change takes up to a second** to reach running instances (it used to be the next job).
- **A queue that gets its first limit** is served by other instances only after their next check, up to a second. Its jobs wait; they never go out past the limit.
- **"job completed" is a debug line now** (`RUNNER_LOG_LEVEL=debug`). Failures, retries and discarded results stay at info or above. `scripts/lab-crash.sh` turns debug on, because it reads that line.

## Next

From the plan, still open: HOT updates and the split between the queue and its history (step 6), and a batch enqueue (step 7). The cycle now is a claim of ~0.7 ms for ~5 jobs, two at a time, with the Node app close to one full core.
