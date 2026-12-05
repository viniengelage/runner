import { PermanentError, RetryLaterError } from './errors.ts';
import { SIGNATURE_HEADER, verify } from './signature.ts';
import type { JobContext, QueueMap, StepTools } from './types.ts';

export type Handlers<Q extends QueueMap> = {
  [K in keyof Q]?: (payload: Q[K], job: JobContext) => unknown | Promise<unknown>;
};

export interface HandlerOptions {
  /** The project's signing secret (runner project secret <slug>). */
  signingSecret: string;
  /** Called with every failed job, for logging. The response is decided by the error type. */
  onError?: (error: unknown, job: JobContext) => void;
  toleranceS?: number;
}

interface Envelope {
  id: string;
  queue: string;
  attempt: number;
  payload: unknown;
  created_at: string;
  steps?: Record<string, { result: unknown }>;
}

type Outcome =
  | { kind: 'done' }
  | { kind: 'step'; id: string; result: unknown }
  | { kind: 'sleep'; id: string; until: Date }
  | { kind: 'error'; error: unknown };

const STEP_HEADER = 'runner-step';
const never = new Promise<never>(() => {});

/**
 * Steps for one call. A finished step returns its stored result. The first
 * unfinished one runs (or starts its sleep) and ends the call: `outcome`
 * settles and the handler is left waiting on a promise that never settles,
 * which is fine, nothing holds on to it. Later unfinished steps in the same
 * call (Promise.all) wait too, and run on later calls, one per call.
 */
function stepTools(done: Record<string, { result: unknown }>) {
  let report!: (o: Outcome) => void;
  const outcome = new Promise<Outcome>((r) => (report = r));
  let taken = false;
  const seen = new Set<string>();
  const enter = (id: string) => {
    if (typeof id !== 'string' || id.length < 1 || id.length > 255) throw new PermanentError(`step id must have 1 to 255 characters`);
    if (seen.has(id)) throw new PermanentError(`step id "${id}" used twice in one job`);
    seen.add(id);
    if (Object.hasOwn(done, id)) return 'done';
    if (taken) return 'wait';
    taken = true;
    return 'run';
  };
  const tools: StepTools = {
    async run(id, fn) {
      const state = enter(id);
      if (state === 'done') return done[id]!.result as never;
      if (state === 'wait') return never;
      try {
        const result = await fn();
        report({ kind: 'step', id, result: result === undefined ? null : result });
      } catch (error) {
        report({ kind: 'error', error });
      }
      return never;
    },
    async sleepUntil(id, at) {
      const state = enter(id);
      if (state === 'done') return;
      if (state === 'wait') return never;
      report({ kind: 'sleep', id, until: at });
      return never;
    },
    sleep(id, ms) {
      return tools.sleepUntil(id, new Date(Date.now() + ms));
    },
  };
  return { tools, outcome };
}

const stepResponse = (body: object) =>
  new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json', [STEP_HEADER]: '1' } });

const text = (status: number, body: string, headers?: Record<string, string>) =>
  new Response(body, { status, headers: { 'content-type': 'text/plain', ...headers } });

/**
 * A Fetch API handler, `(req: Request) => Promise<Response>`, that receives
 * jobs from the runner: verifies the signature, routes by queue, and turns
 * the outcome into the status the runner understands (docs/protocol.md):
 *
 *   handler returns            → 204, job completed
 *   a new job.step finished    → 200 + Runner-Step, the runner calls again
 *   throws PermanentError      → 422, job fails for good
 *   throws RetryLaterError(s)  → 503 + Retry-After: s
 *   throws anything else       → 500, retried with backoff
 *   no handler for the queue   → 503, retried (a rolling deploy may not have it yet)
 *   bad signature              → 401, nothing runs
 *
 * Works with Bun.serve({ fetch }), Hono, Next.js route handlers, Deno.serve.
 *
 * The same job can arrive more than once, even concurrently (timeouts, retries,
 * a runner instance dying mid-job). Use `job.id` to make side effects idempotent.
 */
export function createHandler<Q extends QueueMap>(handlers: Handlers<Q>, opts: HandlerOptions) {
  return async function handle(req: Request): Promise<Response> {
    if (req.method !== 'POST') return text(405, 'method not allowed');
    const raw = await req.text();
    const check = await verify(opts.signingSecret, req.headers.get(SIGNATURE_HEADER), raw, { toleranceS: opts.toleranceS });
    if (!check.ok) return text(401, `invalid signature: ${check.reason}`);

    let env: Envelope;
    try {
      env = JSON.parse(raw) as Envelope;
    } catch {
      return text(400, 'body is not JSON');
    }
    const steps = stepTools(env.steps ?? {});
    const job: JobContext = {
      id: env.id,
      queue: env.queue,
      attempt: env.attempt,
      createdAt: new Date(env.created_at),
      signal: req.signal,
      step: steps.tools,
    };

    const fn = handlers[env.queue as keyof Q];
    if (!fn) return text(503, `no handler for queue ${env.queue}`);

    try {
      const run = (async () => {
        await fn(env.payload as Q[keyof Q], job);
        return { kind: 'done' } as Outcome;
      })();
      const out = await Promise.race([run, steps.outcome]);
      switch (out.kind) {
        case 'done':
          return new Response(null, { status: 204 });
        case 'error':
          throw out.error;
        case 'step':
          return stepResponse({ id: out.id, result: out.result });
        case 'sleep':
          return stepResponse({ id: out.id, sleep_until: out.until.toISOString() });
      }
    } catch (e) {
      opts.onError?.(e, job);
      const msg = e instanceof Error ? e.message : String(e);
      if (e instanceof PermanentError) return text(422, msg);
      if (e instanceof RetryLaterError) return text(503, msg, { 'retry-after': String(Math.ceil(e.afterSeconds)) });
      return text(500, msg);
    }
  };
}
