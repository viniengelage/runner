*[Leia em português](011-durable-steps.pt-BR.md)*

# 011: Durable steps in the app, memory in the runner

**Date:** 2026-12-05

## Context

A long job ("fetch data, charge, wait a day, send the reminder") fails in the middle and starts over from the beginning: it charges again. The app can protect itself with idempotency in each effect, but then each handler reinvents a checkpoint. Phase 12 of the roadmap called for durable execution.

There were two models:

- **A. Chained jobs**: each stage is a job, and the next stage is enqueued at the end of the previous one (with `parent_id`). Simple in the runner, but the flow ends up spread over several handlers and the state goes through the payload.
- **B. Steps inside one handler** (like `step.run` in Inngest and trigger.dev): the flow's code is an ordinary function; the runner stores the result of each step and calls the handler again, which skips what was already done.

## Decision

**B**, without changing what already exists: an app that does not use steps sees no difference.

- The request gains `steps`: the completed steps and their results.
- The app that completed a new step responds `2xx` with the `Runner-Step` header and `{"id", "result"}` (or `{"id", "sleep_until"}` to sleep). Without the header, `2xx` still means "completed".
- The runner writes the step to `job_steps` **in the same fenced statement** (fencing by `attempts`) that closes the call, and puts the job back in the queue right away, or at `sleep_until`. An old call, from an expired lease, writes nothing.
- **One new step per call.** This is what makes the model simple: the app never needs to report two results, and the runner never needs to decide which one wins. The cost is one HTTP round trip per step.
- **Attempts count per step.** `step_base` stores the `attempts` of the last step; the current step's attempt is `attempts - step_base`. This way `max_attempts: 3` applies to each step, and `attempts` keeps going up, because it is the fencing token.
- Sleeping holds neither a worker nor a connection: the job stays `pending` with `run_at` in the future, like a retry.

## Consequences

- Code outside the steps runs on every call. The SDK documents it: effects only inside `step.run`.
- Results go through JSON (a `Date` comes back as a string). Limits: 1 MiB per result, 1000 steps per job. A malformed report fails the job for good, because asking again would bring the same report.
- Step ids need to be stable across deploys. Renaming a step in a flow in progress makes it run again.
- The SDK runs the first step not yet completed and leaves the others waiting forever. With `Promise.all`, the steps run one per call, in sequence: correct, not parallel. Real parallelism is left for later (several steps per call would require multiple reports).
- Delivery is still at least once: a step can run twice if the app dies after the effect and before responding. The step shrinks the repetition window from "the whole job" to "one step"; it does not eliminate it.
