/** Map of queue name to payload type, e.g. `{ 'email.send': { to: string } }`. */
export type QueueMap = Record<string, unknown>;

export type JobState = 'pending' | 'running' | 'completed' | 'failed' | 'cancelled';

export interface Job<P = unknown> {
  id: string;
  queue: string;
  payload: P;
  state: JobState;
  attempts: number;
  maxAttempts: number;
  lastError: string | null;
  idempotencyKey: string | null;
  scheduleId: string | null;
  concurrencyKey: string | null;
  dedupKey: string | null;
  runAt: Date;
  createdAt: Date;
  startedAt: Date | null;
  finishedAt: Date | null;
}

export interface EnqueueOptions {
  /** Total attempts, the first included. Default 3. */
  maxAttempts?: number;
  /** Base of the exponential backoff between attempts. Default 1000. */
  retryDelayMs?: number;
  /** How long the runner waits for your handler on each attempt. */
  timeoutMs?: number;
  /**
   * Makes the call safe to repeat: the same key returns the job created the
   * first time. Derive it from what caused the job (`invoice:42:submit`), not
   * from a random id per call. With a key, the client also retries network
   * errors by itself.
   */
  idempotencyKey?: string;
  /** Do not run before this time. */
  runAt?: Date;
  /** Shortcut for runAt = now + delay. */
  delayMs?: number;
  /**
   * Groups jobs for the queue's `keyConcurrency` limit: with a limit of 1,
   * jobs with the same key (`office:42`) run one at a time while other keys
   * run alongside.
   */
  concurrencyKey?: string;
  /**
   * Collapses repeated enqueues: while a job of this queue with the same key
   * is waiting or running, `enqueue` returns it instead of creating another
   * (the payload may differ). Once it finishes, the key is free again.
   */
  dedupKey?: string;
  /** With `dedupKey`, also return a job with the key created within this window, even if it finished ("at most one per hour"). */
  dedupWindowMs?: number;
}

/** Queue limits for `configureQueue`. Omitted fields stay as they are; `null` removes the limit. */
export interface QueueLimits {
  /** At most this many jobs of the queue running at once. */
  concurrency?: number | null;
  /** At most this many running at once per `concurrencyKey`. */
  keyConcurrency?: number | null;
  /** At most `limit` jobs started per `periodMs` (a token bucket: bursts up to `limit`). */
  rateLimit?: { limit: number; periodMs: number } | null;
}

export interface ScheduleSpec<Q extends string = string, P = unknown> {
  queue: Q;
  /** 5 fields (minute hour day month weekday) or @hourly, @daily... */
  cron: string;
  /** IANA name, e.g. America/Sao_Paulo. Default UTC. */
  timezone?: string;
  payload?: P;
  maxAttempts?: number;
  retryDelayMs?: number;
  timeoutMs?: number;
}

export interface Schedule {
  id: string;
  key: string;
  queue: string;
  cron: string;
  timezone: string;
  payload: unknown;
  nextRunAt: Date;
  lastRunAt: Date | null;
}

/** What a handler receives besides the payload. */
export interface JobContext {
  id: string;
  queue: string;
  /** Starts at 1. */
  attempt: number;
  createdAt: Date;
  /**
   * Aborted when the runner hangs up (timeout, lease lost, cancel). Pass it to
   * fetch() and check it in long loops to stop work nobody is waiting for.
   */
  signal: AbortSignal;
}
