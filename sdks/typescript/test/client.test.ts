import { afterAll, beforeEach, expect, test } from 'bun:test';
import { Client, RunnerError } from '../src/index.ts';

// A fake runner API: records requests and answers from a script.
type Call = { method: string; path: string; body: unknown; auth: string | null };
let calls: Call[] = [];
let script: ((c: Call) => Response)[] = [];
const fake = Bun.serve({
  port: 0,
  async fetch(req) {
    const url = new URL(req.url);
    const text = await req.text();
    const call = { method: req.method, path: url.pathname, body: text ? JSON.parse(text) : undefined, auth: req.headers.get('authorization') };
    calls.push(call);
    const next = script.shift();
    return next ? next(call) : Response.json({ error: { code: 'unscripted', message: 'no answer scripted' } }, { status: 500 });
  },
});
afterAll(() => fake.stop());
beforeEach(() => {
  calls = [];
  script = [];
});

const job = (over: Record<string, unknown> = {}) => ({
  id: 'j1', queue: 'email.send', payload: {}, state: 'pending', attempts: 0, max_attempts: 3,
  last_error: null, idempotency_key: null, schedule_id: null,
  run_at: '2026-12-04T12:00:00Z', created_at: '2026-12-04T12:00:00Z', started_at: null, finished_at: null, ...over,
});

type Queues = { 'email.send': { to: string } };
const client = new Client<Queues>({ url: fake.url.href, apiKey: 'rk_test' });

test('enqueue sends the protocol fields and maps the job', async () => {
  script.push(() => Response.json(job({ max_attempts: 5 }), { status: 201 }));
  const j = await client.enqueue('email.send', { to: 'a' }, { maxAttempts: 5, delayMs: 1000, idempotencyKey: 'k1', concurrencyKey: 'office:1', dedupKey: 'd1', dedupWindowMs: 60_000 });
  expect(calls[0]).toEqual({
    method: 'POST', path: '/v1/jobs', auth: 'Bearer rk_test',
    body: { queue: 'email.send', payload: { to: 'a' }, max_attempts: 5, delay_ms: 1000, idempotency_key: 'k1', concurrency_key: 'office:1', dedup_key: 'd1', dedup_window_ms: 60_000 },
  });
  expect(j.maxAttempts).toBe(5);
  expect(j.runAt).toBeInstanceOf(Date);
});

test('retries a 5xx only when the enqueue has an idempotency key', async () => {
  const flaky = () => Response.json({ error: { code: 'internal', message: 'boom' } }, { status: 500 });

  script.push(flaky);
  await expect(client.enqueue('email.send', { to: 'a' })).rejects.toBeInstanceOf(RunnerError);
  expect(calls).toHaveLength(1); // no key: repeating could create a second job

  calls = [];
  script.push(flaky, () => Response.json(job(), { status: 200 }));
  await client.enqueue('email.send', { to: 'a' }, { idempotencyKey: 'k1' });
  expect(calls).toHaveLength(2); // with a key: safe, retried
});

test('4xx is not retried and surfaces code and message', async () => {
  script.push(() => Response.json({ error: { code: 'idempotency_key_reused', message: 'nope' } }, { status: 409 }));
  const err = await client.enqueue('email.send', { to: 'a' }, { idempotencyKey: 'k1' }).catch((e) => e);
  expect(err).toBeInstanceOf(RunnerError);
  expect([err.status, err.code, calls.length]).toEqual([409, 'idempotency_key_reused', 1]);
});

test('syncSchedules upserts the wanted keys and deletes the rest of the prefix', async () => {
  const sched = (key: string) => ({ id: key, key, queue: 'email.send', cron: '* * * * *', timezone: 'UTC', payload: {}, next_run_at: '2026-12-04T12:00:00Z', last_run_at: null });
  script.push(
    () => Response.json(sched('routine:1')), // PUT routine:1
    () => Response.json([sched('routine:1'), sched('routine:old'), sched('sweep:ai')]), // GET list
    () => new Response(null, { status: 204 }), // DELETE routine:old
  );
  const r = await client.syncSchedules('routine:', [['routine:1', { queue: 'email.send', cron: '0 8 * * *', payload: { to: 'a' } }]]);
  expect(r).toEqual({ upserted: 1, deleted: 1 });
  expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual([
    'PUT /v1/schedules/routine%3A1',
    'GET /v1/schedules',
    'DELETE /v1/schedules/routine%3Aold', // sweep:ai is outside the prefix: untouched
  ]);
});

test('configureQueue sends only the limits given, null removing one', async () => {
  script.push(() => Response.json({}));
  await client.configureQueue('email.send', { keyConcurrency: 1, rateLimit: { limit: 60, periodMs: 60_000 }, concurrency: null });
  expect(calls[0]).toEqual({
    method: 'PUT', path: '/v1/queues/email.send', auth: 'Bearer rk_test',
    body: { key_concurrency: 1, rate_limit: { limit: 60, period_ms: 60_000 }, concurrency: null },
  });
});
