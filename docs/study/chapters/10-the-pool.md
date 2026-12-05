# Phase 1, part C: the worker pool

The pool is the most "Go" part of the project. In a little over a hundred lines, it brings together almost every concept from chapter 5.

## What it must guarantee

1. Run several jobs in parallel, but **never more than N** at the same time.
2. Only ask the database for the jobs it can run.
3. Start a new job **as soon as** another one finishes, without waiting for the next poll.
4. A faulty job must not take down the others.
5. On shutdown, stop fetching and let the running jobs finish.

## The loop

![The worker pool loop.](img/workerloop.png)

`internal/worker/worker.go` (abridged)

```go
slots := make(chan struct{}, p.cfg.Concurrency)
freed := make(chan struct{}, 1)
var wg sync.WaitGroup

loop:
for {
    free := cap(slots) - len(slots)
    if free > 0 {
        jobs, err := p.store.Claim(ctx, p.id, free)
        // (logs err)
        for _, job := range jobs {
            slots <- struct{}{}
            wg.Go(func() {
                defer func() {
                    <-slots
                    select {
                    case freed <- struct{}{}:
                    default:
                    }
                }()
                p.execute(jobCtx, job)
            })
        }
        if len(jobs) == free {
            continue
        }
    }

    select {
    case <-ctx.Done():
        break loop
    case <-freed:
    case <-time.After(p.cfg.PollInterval):
    }
}
```

Let's take it piece by piece.

## The semaphore: a channel with capacity N

![The channel used as a semaphore.](img/semaphore.png)

```go
slots := make(chan struct{}, p.cfg.Concurrency)
```

A channel with capacity 10 is a **semaphore** with 10 slots:

- **Take**: `slots <- struct{}{}` sends something into the channel.
- **Release**: `<-slots` takes something out of the channel.
- **Count free slots**: `cap(slots) - len(slots)`.

`struct{}` is a type that takes **zero bytes**. What matters is not the value sent, it is the count.

This is the idiomatic way to limit concurrency in Go. No mutex and no manual counter needed.

## One goroutine per job

```go
wg.Go(func() {
    defer func() { <-slots; /* signals freed */ }()
    p.execute(jobCtx, job)
})
```

Each job gets its own goroutine. In other languages this would be expensive, and the usual approach would be a "fixed pool of 10 threads". In Go, a goroutine costs a few KB, so creating one per job is cheap. **The semaphore does the limiting**, not the number of threads.

`wg.Go` registers the goroutine in the `WaitGroup`, so the shutdown knows how many are running. The `defer` ensures the slot is released **in every case**, even if the job panics.

## Waking up early: the `freed` channel

If the loop only slept for the poll interval (500 ms), each released slot could sit idle for up to half a second. With 50 ms jobs, that would waste 90% of the capacity.

So when a job finishes, the goroutine signals through `freed`:

```go
select {
case freed <- struct{}{}:
default:
}
```

A `select` with `default` is a **non-blocking send**: if there is already a pending signal in the channel (capacity 1), another one is not needed, and the goroutine moves on without waiting. Ten jobs finishing together produce a single signal, and the loop, when it wakes up, computes how many slots are free.

The waiting `select` reacts to whatever comes first:

```go
select {
case <-ctx.Done():         // shut down
    break loop
case <-freed:              // a slot opened
case <-time.After(poll):   // the queue may have news
}
```

And if the batch came back full (`len(jobs) == free`), there are probably more jobs waiting, and the loop fetches again **without sleeping**.

> In the dashboard, this shows up on the timeline: when a bar ends, the next one starts at practically the same pixel.

## Running a job

```go
func (p *Pool) execute(ctx context.Context,
    job queue.Job) {
    err := p.safeHandle(ctx, job)

    writeCtx, cancel := context.WithTimeout(
        context.WithoutCancel(ctx), 5*time.Second)
    defer cancel()

    if err != nil {
        p.store.Fail(writeCtx, job.ID, p.id,
            err.Error())
        return
    }
    p.store.Complete(writeCtx, job.ID, p.id)
}
```

The result is written with a **new** context (`WithoutCancel` plus its own timeout). The reason: if the shutdown started while the job was running, the original `ctx` may be canceled. The job finished and the result **must** be recorded.

`Complete` and `Fail` have a guard:

```sql
UPDATE jobs SET state = 'completed', ...
WHERE id = $1 AND worker = $2
  AND state = 'running'
```

It only finishes the job if it is still `running` **with this worker**. Today that is always true. In phase 4, another worker will be able to take over an abandoned job, and a "zombie" worker that comes back to life must not overwrite the result of the one that took over.

## Panic: one job does not take down the others

```go
func (p *Pool) safeHandle(ctx context.Context,
    job queue.Job) (err error) {
    defer func() {
        if r := recover(); r != nil {
            err = fmt.Errorf("panic: %v", r)
        }
    }()
    return p.handler.Handle(ctx, job)
}
```

In Go, an unrecovered panic in **any** goroutine kills the whole process, taking the other nine running jobs with it. `recover()` inside the `defer` catches the panic and turns it into a regular error. The job becomes `failed` with `last_error = "panic: ..."` and the others carry on.

The named return `(err error)` is what lets the `defer` change the returned value after the panic.

## Graceful shutdown

![What happens to each part when a SIGTERM arrives.](img/shutdown.png)

```go
jobCtx, cancelJobs := context.WithCancel(
    context.WithoutCancel(ctx))
```

Jobs run with a context **separate** from the loop's context. When the `SIGTERM` arrives:

1. The loop's `ctx` is canceled and it **stops fetching**.
2. Running jobs **continue**, because `jobCtx` was not canceled.
3. The pool waits up to `RUNNER_SHUTDOWN_TIMEOUT` (30 s).
4. If time runs out, it cancels `jobCtx` and exits.

```go
done := make(chan struct{})
go func() { wg.Wait(); close(done) }()

select {
case <-done:
    // all finished
case <-time.After(p.cfg.ShutdownTimeout):
    cancelJobs() // gives up on the rest
}
```

The `close(done)` trick: `wg.Wait()` blocks and does not fit in a `select`. So it runs in a goroutine that **closes** a channel when it is done. Closing a channel wakes everyone waiting on it, and that turns `wg.Wait()` into something you can wait on with a timeout.

## API and workers together: errgroup

`cmd/runner/main.go`

```go
g, gctx := errgroup.WithContext(ctx)
g.Go(func() error {
    return httpapi.Serve(gctx, addr, h, logger)
})
g.Go(func() error {
    return workers.Run(gctx)
})
return g.Wait()
```

`errgroup` runs both parts and **ties their fates together**. If the API fails (port in use, for example), `gctx` is canceled and the workers shut down too. Neither one is left running alone, in a half-alive state.

## The tests that prove it

`internal/worker/worker_test.go` has three tests:

| Test | What it proves |
|---|---|
| `TestPoolsRunEachJobExactlyOnce` | 3 pools, 300 jobs: each one runs once |
| `TestPoolRecordsFailuresAndPanics` | error and panic become `failed` |
| `TestShutdownWaitsForRunningJobs` | a running job finishes during shutdown |

The first one simulates **three instances** of the runner (three pools) draining the same queue, and counts how many times each job ran. It runs with `-race`, which also watches the test's shared `map`.
