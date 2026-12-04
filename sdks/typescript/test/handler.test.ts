import { expect, test } from 'bun:test';
import { PermanentError, RetryLaterError, createHandler, sign } from '../src/index.ts';

type Queues = { 'email.send': { to: string }; 'ai.task': { taskId: string } };
const SECRET = 'rs_secret';

async function request(queue: string, payload: unknown, opts: { secret?: string; attempt?: number } = {}) {
  const body = JSON.stringify({ id: 'job-1', queue, attempt: opts.attempt ?? 1, payload, created_at: new Date().toISOString() });
  return new Request('http://app/jobs', {
    method: 'POST',
    body,
    headers: { 'runner-signature': await sign(opts.secret ?? SECRET, body) },
  });
}

test('routes by queue and passes payload and context', async () => {
  const seen: unknown[] = [];
  const handle = createHandler<Queues>(
    { 'email.send': (p, job) => void seen.push(p.to, job.id, job.attempt, job.signal instanceof AbortSignal) },
    { signingSecret: SECRET },
  );
  const res = await handle(await request('email.send', { to: 'ana@x.com' }, { attempt: 2 }));
  expect(res.status).toBe(204);
  expect(seen).toEqual(['ana@x.com', 'job-1', 2, true]);
});

test('errors become the status the runner understands', async () => {
  const errors: unknown[] = [];
  const handle = createHandler<Queues>(
    {
      'email.send': (p) => {
        if (p.to === 'permanent') throw new PermanentError('invalid address');
        if (p.to === 'later') throw new RetryLaterError(30);
        throw new Error('smtp down');
      },
    },
    { signingSecret: SECRET, onError: (e) => errors.push(e) },
  );

  const permanent = await handle(await request('email.send', { to: 'permanent' }));
  expect([permanent.status, await permanent.text()]).toEqual([422, 'invalid address']);

  const later = await handle(await request('email.send', { to: 'later' }));
  expect([later.status, later.headers.get('retry-after')]).toEqual([503, '30']);

  const crash = await handle(await request('email.send', { to: 'x' }));
  expect([crash.status, await crash.text()]).toEqual([500, 'smtp down']);
  expect(errors).toHaveLength(3);
});

test('rejects bad signatures without running anything', async () => {
  let ran = false;
  const handle = createHandler<Queues>({ 'email.send': () => void (ran = true) }, { signingSecret: SECRET });
  const res = await handle(await request('email.send', {}, { secret: 'wrong' }));
  expect(res.status).toBe(401);
  expect(ran).toBe(false);
});

test('unknown queue is retryable (503), not a 404 that would kill the job', async () => {
  const handle = createHandler<Queues>({}, { signingSecret: SECRET });
  expect((await handle(await request('ai.task', { taskId: '1' }))).status).toBe(503);
});
