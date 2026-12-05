*[Leia em português](phase-12.pt-BR.md)*

# Phase 12: durable steps

Decision in [`011-durable-steps.md`](../decisions/011-durable-steps.md). Contract in [`protocol.md`](../protocol.md#durable-steps).

## What the tests break

| Guarantee | Test | Without the protection |
|---|---|---|
| A stale invocation does not record a step | `TestStaleInvocationRecordsNoStep` | the dead invocation's result would overwrite the current one's; without `attempts` in the `WHERE`, `worker` and `state` match |
| Attempts per step | `TestAttemptsCountPerStep` | with `max_attempts: 2`, a first step that needed 2 attempts would leave the second with none; the reaper also counts per step |
| Sleep holds the job | `TestSleepStep` | the job would be picked up early, and the sleep would count as completed |
| The whole flow, real worker and dispatcher | `TestDurableSteps` | a completed step running again, or the retry going back to the start |
| Same vector on both sides | `testdata/steps.json` in `internal/protocol` and `sdks/typescript/test/steps.test.ts` | |

## Lab

`scripts/lab-steps.sh` starts a runner and a Bun app with the SDK (`scripts/workflow-app.ts`): `fetch → charge (fails once) → sleep 4 s → notify`. During the sleep, the app is killed and another process starts.

```
03:12:33.532 pid 81331  app up
03:12:35.564 pid 81331  fetch: office 42, 3 rows
03:12:35.575 pid 81331  charge: attempt 1 fails (api down)
03:12:36.022 pid 81331  charge: attempt 2 ok, 3 rows billed
03:12:36.051 pid 81361  app up
03:12:40.044 pid 81361  notify: report sent
```

Each step ran once (`charge` twice, because of the failure), and the new process continued where the old one stopped, after the sleep, without redoing anything. Six calls to the app in total: three steps, one failure, the sleep, and the completion.

## What was left out

- Truly parallel steps (`Promise.all` runs in sequence, one per call).
- `step.waitForEvent` (waiting for an external signal). It would need an API to send the event and a "waiting" state.
- Cleanup of `job_steps`: steps stay as long as the job exists (`ON DELETE CASCADE`).
