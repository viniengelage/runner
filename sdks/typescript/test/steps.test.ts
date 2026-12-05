import { expect, test } from 'bun:test';
import { createHandler, sign, type JobContext } from '../src/index.ts';

const SECRET = 'rs_secret';
// Shared with the Go side (internal/protocol/steps_test.go).
const vector = await Bun.file(new URL('../../../internal/protocol/testdata/steps.json', import.meta.url)).json();

async function call(handle: (r: Request) => Promise<Response>, envelope: object) {
  const body = JSON.stringify(envelope);
  return handle(new Request('http://app/jobs', { method: 'POST', body, headers: { 'runner-signature': await sign(SECRET, body) } }));
}

// The workflow the vector describes.
const ran: string[] = [];
const workflow = createHandler<{ 'report.build': { office: number } }>(
  {
    'report.build': async (_p, job) => {
      const { rows } = await job.step.run('fetch', () => (ran.push('fetch'), { rows: 3 }));
      await job.step.run('save', () => (ran.push('save'), { saved: rows }));
      await job.step.sleep('cool-down', 60_000);
    },
  },
  { signingSecret: SECRET },
);

test('the shared vector: a finished step is replayed, the next one is reported', async () => {
  ran.length = 0;
  const res = await call(workflow, vector.envelope);
  expect(res.status).toBe(vector.response.status);
  expect(res.headers.get('runner-step')).toBe(vector.response.headers['runner-step']);
  expect(await res.json()).toEqual(vector.response.body);
  expect(ran).toEqual(['save']); // fetch came from the envelope
});

test('the shared vector: a sleep reports when to wake up', async () => {
  const env = { ...vector.envelope, steps: { ...vector.envelope.steps, save: { result: { saved: 3 } } } };
  const before = Date.now();
  const res = await call(workflow, env);
  const body = await res.json();
  expect(res.headers.get('runner-step')).toBe('1');
  expect(body.id).toBe(vector.sleep_response.body_without_time.id);
  const wait = new Date(body.sleep_until).getTime() - before;
  expect(wait).toBeGreaterThanOrEqual(vector.sleep_response.sleep_ms - 50);
  expect(wait).toBeLessThan(vector.sleep_response.sleep_ms + 1000);
});

test('all steps done: the job completes', async () => {
  ran.length = 0;
  const steps = { fetch: { result: { rows: 3 } }, save: { result: { saved: 3 } }, 'cool-down': { result: null } };
  const res = await call(workflow, { ...vector.envelope, steps });
  expect(res.status).toBe(204);
  expect(ran).toEqual([]);
});

const job = (steps?: object) => ({ id: 'j', queue: 'q', attempt: 1, payload: {}, created_at: new Date().toISOString(), steps });

test('Promise.all runs one new step per call', async () => {
  const started: string[] = [];
  const handle = createHandler<{ q: object }>(
    { q: async (_p, j: JobContext) => void (await Promise.all(['a', 'b', 'c'].map((id) => j.step.run(id, () => (started.push(id), id))))) },
    { signingSecret: SECRET },
  );
  expect((await (await call(handle, job())).json()).id).toBe('a');
  expect((await (await call(handle, job({ a: { result: 'a' } }))).json()).id).toBe('b');
  expect(started).toEqual(['a', 'b']);
});

test('a throwing step is retried; a repeated id fails for good', async () => {
  const handle = createHandler<{ q: object }>(
    {
      q: async (_p, j) => {
        await j.step.run('once', () => 1);
        await j.step.run('once', () => 2);
      },
    },
    { signingSecret: SECRET },
  );
  expect((await call(handle, job({ once: { result: 1 } }))).status).toBe(422);

  const flaky = createHandler<{ q: object }>(
    { q: async (_p, j) => void (await j.step.run('call-api', () => Promise.reject(new Error('api down')))) },
    { signingSecret: SECRET },
  );
  const res = await call(flaky, job());
  expect(res.status).toBe(500);
  expect(await res.text()).toBe('api down');
});

test('undefined results are stored as null', async () => {
  const handle = createHandler<{ q: object }>({ q: async (_p, j) => void (await j.step.run('noop', () => undefined)) }, { signingSecret: SECRET });
  expect(await (await call(handle, job())).json()).toEqual({ id: 'noop', result: null });
});
