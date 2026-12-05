# Glossary

**Advisory lock**
: A Postgres mutex identified by a number. The database does not know what it protects; the meaning is agreed upon by whoever uses it. Used in the migrations and, in phase 6, in leader election.

**At-least-once**
: A delivery guarantee in which each job runs **at least** once, and may run more. It is what real queues offer.

**Bloat**
: Space taken by old row versions that Postgres has not cleaned up yet. Tables with many `UPDATE`s suffer from it.

**Channel**
: A typed pipe between goroutines in Go. Sending and receiving can block, which synchronizes the goroutines.

**Claim**
: The act of a worker marking a job as its own.

**Context**
: In Go, a value that carries cancellation, a deadline and data scoped to an operation.

**CTE**
: *Common Table Expression*, SQL's `WITH ... AS (...)`. In the claim, it joins the read and the write into a single command.

**Dead letter**
: The final destination of a job that ran out of attempts.

**Deadlock**
: Two transactions waiting for each other forever. Postgres detects it and aborts one (error `40P01`).

**errgroup**
: A Go library that runs several goroutines and cancels all of them if one fails.

**Exactly-once**
: "Run exactly once". Impossible to guarantee in distributed systems; what you do is at-least-once with idempotency.

**Exponential backoff**
: Waiting longer and longer between attempts: 1s, 2s, 4s, 8s...

**Fairness**
: Ensuring one client does not monopolize the resources and leave the others waiting.

**FOR UPDATE**
: An SQL clause that locks the rows it read until the end of the transaction.

**Goroutine**
: A function running concurrently in Go. Lightweight: it costs a few KB.

**Graceful shutdown**
: Stopping new work from coming in and finishing what is in progress before exiting.

**Heartbeat**
: A worker's periodic "I am alive" signal (phase 4).

**HMAC**
: A signature with a secret key that proves the origin and integrity of a message (phase 2).

**Idempotency**
: The property of an operation that, when repeated, has the same effect as doing it once.

**Jitter**
: Randomness added to a wait, so that many clients do not act at the same instant.

**Job**
: A record of work to be done, with a payload and a state.

**Lease**
: A worker's "rental" of a job, with a renewable expiry (phase 4).

**Middleware**
: A function that wraps an HTTP handler to do something before or after it.

**Migration**
: A versioned SQL script that evolves the database schema.

**Panic / recover**
: In Go, an error that interrupts the goroutine (`panic`) and the mechanism to catch it (`recover`).

**Partial index**
: An index that only contains the rows that satisfy a `WHERE`.

**Payload**
: The job's data, in JSON. Opaque to the runner.

**Poll**
: Asking periodically whether there is something new.

**Read-then-write**
: A pattern in which you read, decide and then write in separate steps. It opens a window for races.

**Reaper**
: A process that collects abandoned jobs (phase 4).

**Schema (Postgres)**
: A namespace inside a database. The runner's tables live in `runner`.

**Semaphore**
: A mechanism that limits how many things happen at the same time. In the runner, a channel with capacity N.

**SKIP LOCKED**
: Makes a `FOR UPDATE` read skip rows already locked by another transaction, instead of waiting.

**SSE**
: *Server-Sent Events*: the server sends events to the browser over an open HTTP connection (phase 10).

**Thundering herd**
: Many clients waking up and acting together, overloading a resource.

**UUID v7**
: A unique identifier that starts with a timestamp; sorted by creation.

**WaitGroup**
: A goroutine counter in Go, with a wait until all of them finish.

**Worker**
: A process or goroutine that takes jobs from the queue and runs them.
