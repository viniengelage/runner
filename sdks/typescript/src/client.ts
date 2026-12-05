import { RunnerError } from './errors.ts';
import type { EnqueueOptions, Job, QueueLimits, QueueMap, Schedule, ScheduleSpec } from './types.ts';

export interface ClientOptions {
  /** The runner's base URL, e.g. http://localhost:8080 */
  url: string;
  /** The project's API key (rk_...). */
  apiKey: string;
  /** Retries for network errors and 5xx, only on calls that are safe to repeat. Default 2. */
  retries?: number;
  fetch?: typeof fetch;
}

type Raw = Record<string, unknown>;
const date = (v: unknown) => (v == null ? null : new Date(v as string));

function toJob<P>(r: Raw): Job<P> {
  return {
    id: r.id as string,
    queue: r.queue as string,
    payload: r.payload as P,
    state: r.state as Job['state'],
    attempts: r.attempts as number,
    maxAttempts: r.max_attempts as number,
    lastError: (r.last_error as string) ?? null,
    idempotencyKey: (r.idempotency_key as string) ?? null,
    scheduleId: (r.schedule_id as string) ?? null,
    concurrencyKey: (r.concurrency_key as string) ?? null,
    dedupKey: (r.dedup_key as string) ?? null,
    runAt: new Date(r.run_at as string),
    createdAt: new Date(r.created_at as string),
    startedAt: date(r.started_at),
    finishedAt: date(r.finished_at),
  };
}

function toSchedule(r: Raw): Schedule {
  return {
    id: r.id as string,
    key: r.key as string,
    queue: r.queue as string,
    cron: r.cron as string,
    timezone: r.timezone as string,
    payload: r.payload,
    nextRunAt: new Date(r.next_run_at as string),
    lastRunAt: date(r.last_run_at),
  };
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export class Client<Q extends QueueMap = QueueMap> {
  readonly #url: string;
  readonly #apiKey: string;
  readonly #retries: number;
  readonly #fetch: typeof fetch;

  constructor(opts: ClientOptions) {
    this.#url = opts.url.replace(/\/+$/, '');
    this.#apiKey = opts.apiKey;
    this.#retries = opts.retries ?? 2;
    this.#fetch = opts.fetch ?? fetch;
  }

  /**
   * `safe` marks calls that can be repeated without side effects (reads, PUT,
   * DELETE, enqueue with an idempotency key). Only those are retried: repeating
   * a plain enqueue after a lost response would create a second job.
   */
  async #call(method: string, path: string, body: unknown, safe: boolean): Promise<{ status: number; data: Raw | Raw[] | null }> {
    const attempts = safe ? this.#retries + 1 : 1;
    let last: unknown;
    for (let i = 0; i < attempts; i++) {
      if (i > 0) await sleep(200 * 2 ** (i - 1) * (0.5 + Math.random() / 2));
      let res: Response;
      try {
        res = await this.#fetch(this.#url + path, {
          method,
          headers: { authorization: `Bearer ${this.#apiKey}`, 'content-type': 'application/json' },
          body: body === undefined ? undefined : JSON.stringify(body),
        });
      } catch (e) {
        last = e; // network error: the request may or may not have arrived
        continue;
      }
      const text = await res.text();
      const data = text ? (JSON.parse(text) as Raw) : null;
      if (res.ok) return { status: res.status, data };
      const err = (data?.error ?? {}) as { code?: string; message?: string };
      last = new RunnerError(res.status, err.code ?? 'http_error', err.message ?? res.statusText);
      if (res.status < 500) break; // 4xx: asking again will not change the answer
    }
    throw last;
  }

  /** Enqueue a job. With `idempotencyKey`, repeating the call returns the same job. */
  async enqueue<K extends keyof Q & string>(queue: K, payload: Q[K], opts: EnqueueOptions = {}): Promise<Job<Q[K]>> {
    const body = {
      queue,
      payload,
      max_attempts: opts.maxAttempts,
      retry_delay_ms: opts.retryDelayMs,
      timeout_ms: opts.timeoutMs,
      idempotency_key: opts.idempotencyKey,
      run_at: opts.runAt?.toISOString(),
      delay_ms: opts.delayMs,
      concurrency_key: opts.concurrencyKey,
      dedup_key: opts.dedupKey,
      dedup_window_ms: opts.dedupWindowMs,
    };
    const { data } = await this.#call('POST', '/v1/jobs', body, opts.idempotencyKey !== undefined);
    return toJob(data as Raw);
  }

  async getJob(id: string): Promise<Job> {
    return toJob((await this.#call('GET', `/v1/jobs/${encodeURIComponent(id)}`, undefined, true)).data as Raw);
  }

  /** Stop a pending or running job. A running attempt is not interrupted, but its result is dropped. */
  async cancel(id: string): Promise<Job> {
    return toJob((await this.#call('POST', `/v1/jobs/${encodeURIComponent(id)}/cancel`, undefined, false)).data as Raw);
  }

  /** Give a failed or cancelled job one more attempt. */
  async retry(id: string): Promise<Job> {
    return toJob((await this.#call('POST', `/v1/jobs/${encodeURIComponent(id)}/retry`, undefined, false)).data as Raw);
  }

  /** Create or replace the schedule for `key`. Safe to call on every boot or sync. */
  async schedule<K extends keyof Q & string>(key: string, spec: ScheduleSpec<K, Q[K]>): Promise<Schedule> {
    const body = {
      queue: spec.queue,
      cron: spec.cron,
      timezone: spec.timezone,
      payload: spec.payload,
      max_attempts: spec.maxAttempts,
      retry_delay_ms: spec.retryDelayMs,
      timeout_ms: spec.timeoutMs,
    };
    return toSchedule((await this.#call('PUT', `/v1/schedules/${encodeURIComponent(key)}`, body, true)).data as Raw);
  }

  /** Remove a schedule. Returns false if there was none. */
  async unschedule(key: string): Promise<boolean> {
    try {
      await this.#call('DELETE', `/v1/schedules/${encodeURIComponent(key)}`, undefined, true);
      return true;
    } catch (e) {
      if (e instanceof RunnerError && e.status === 404) return false;
      throw e;
    }
  }

  async schedules(): Promise<Schedule[]> {
    return ((await this.#call('GET', '/v1/schedules', undefined, true)).data as Raw[]).map(toSchedule);
  }

  /**
   * Make the schedules whose key starts with `prefix` exactly `wanted`:
   * upsert each one, delete the rest. Keys outside the prefix are untouched.
   *
   *   await runner.syncSchedules('routine:', routines.map((r) => [`routine:${r.id}`, {...}]))
   */
  async syncSchedules<K extends keyof Q & string>(
    prefix: string,
    wanted: Iterable<readonly [key: string, spec: ScheduleSpec<K, Q[K]>]>,
  ): Promise<{ upserted: number; deleted: number }> {
    const keep = new Set<string>();
    for (const [key, spec] of wanted) {
      if (!key.startsWith(prefix)) throw new Error(`schedule key ${key} does not start with ${prefix}`);
      await this.schedule(key, spec);
      keep.add(key);
    }
    let deleted = 0;
    for (const s of await this.schedules()) {
      if (s.key.startsWith(prefix) && !keep.has(s.key) && (await this.unschedule(s.key))) deleted++;
    }
    return { upserted: keep.size, deleted };
  }

  /** Limit how many jobs of `queue` run at once, across all runner instances. `null` removes the limit. */
  async setConcurrency(queue: keyof Q & string, concurrency: number | null): Promise<void> {
    await this.configureQueue(queue, { concurrency });
  }

  /**
   * Set some of the queue's limits. Only the fields given change; `null`
   * removes that limit, and the others stay as they are.
   *
   *   await runner.configureQueue('ai.generate', { keyConcurrency: 1, rateLimit: { limit: 60, periodMs: 60_000 } })
   */
  async configureQueue(queue: keyof Q & string, limits: QueueLimits): Promise<void> {
    const body: Raw = {};
    if (limits.concurrency !== undefined) body.concurrency = limits.concurrency;
    if (limits.keyConcurrency !== undefined) body.key_concurrency = limits.keyConcurrency;
    if (limits.rateLimit !== undefined) {
      body.rate_limit = limits.rateLimit && { limit: limits.rateLimit.limit, period_ms: limits.rateLimit.periodMs };
    }
    await this.#call('PUT', `/v1/queues/${encodeURIComponent(queue)}`, body, true);
  }
}
