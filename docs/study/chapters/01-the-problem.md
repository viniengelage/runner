# The problem: work that does not fit in a request

## A concrete example

In Lastro, a bot has to notify an accountant every day at 8 a.m. about the tax forms that are due. Another flow issues an invoice through a city hall system that sometimes takes 40 seconds to answer, and sometimes just goes down.

If this runs **inside** the HTTP request the person triggered:

- The screen hangs waiting for the city hall.
- If the city hall goes down, the work is lost. Who tries again?
- If the server restarts halfway, nobody knows whether the invoice was issued or not.
- "Every day at 8 a.m." is nobody's request. Who triggers it?

## The classic answer: a job queue

Instead of **doing** the work, the application **records** that it needs to be done and answers right away. A separate process, the **worker**, picks up that record and runs it calmly.

That record is called a **job**. The place where jobs wait is the **queue**. Whoever picks them up and runs them is the **worker**. The system that ties it all together is a **job runner**.

Once the work has become a record in a durable place, hard things become possible:

| Problem | What the queue allows |
|---|---|
| External service went down | Try again later (**retry**) |
| Server restarted halfway | Another worker takes over the job |
| Spike of 10 thousand requests | The queue absorbs it; the workers process at their own pace |
| "Every day at 8 a.m." | A **scheduler** creates the job on time |
| Same request sent twice | An **idempotency key** avoids running it twice |
| "What happened to that send?" | The job's history answers |

## Why not use something off the shelf?

There are great options: trigger.dev, Inngest, Temporal, BullMQ, pg-boss (which Lastro already uses). The runner exists for two reasons:

1. **Study.** Each row of the table above hides a classic distributed systems problem. Building from scratch is the most honest way to understand why these tools are the way they are.
2. **Product.** In the end, a small, well documented, self-hosted runner that other teams can use. Lastro is just the first client.

## The study topics

Each phase of the project exists to tackle one of these topics:

- **Concurrency**: several workers competing for the same queue without picking the same job.
- **Failures**: workers that die halfway, services that do not answer, repeated deliveries.
- **Idempotency**: why "run exactly once" is an illusion and how to get close.
- **Time**: scheduling without firing twice when there are several instances.
- **Fairness**: one noisy client cannot stall the others.
- **Observability**: seeing what is going on, which motivated the dashboard.

The rest of this guide shows how the first two phases already touched the first two topics.
