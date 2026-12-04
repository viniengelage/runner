import { PermanentError, RetryLaterError } from './errors.ts';
import { SIGNATURE_HEADER, verify } from './signature.ts';
import type { JobContext, QueueMap } from './types.ts';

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
}

const text = (status: number, body: string, headers?: Record<string, string>) =>
  new Response(body, { status, headers: { 'content-type': 'text/plain', ...headers } });

/**
 * A Fetch API handler, `(req: Request) => Promise<Response>`, that receives
 * jobs from the runner: verifies the signature, routes by queue, and turns
 * the outcome into the status the runner understands (docs/protocol.md):
 *
 *   handler returns            → 204, job completed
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
    const job: JobContext = {
      id: env.id,
      queue: env.queue,
      attempt: env.attempt,
      createdAt: new Date(env.created_at),
      signal: req.signal,
    };

    const fn = handlers[env.queue as keyof Q];
    if (!fn) return text(503, `no handler for queue ${env.queue}`);

    try {
      await fn(env.payload as Q[keyof Q], job);
      return new Response(null, { status: 204 });
    } catch (e) {
      opts.onError?.(e, job);
      const msg = e instanceof Error ? e.message : String(e);
      if (e instanceof PermanentError) return text(422, msg);
      if (e instanceof RetryLaterError) return text(503, msg, { 'retry-after': String(Math.ceil(e.afterSeconds)) });
      return text(500, msg);
    }
  };
}
