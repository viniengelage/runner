// TypeScript SDK for the runner (docs/protocol.md).
//
//   type Queues = { 'email.send': { to: string; template: string } };
//   const runner = createRunner<Queues>({ url, apiKey, signingSecret });
//
//   await runner.enqueue('email.send', { to, template }, { idempotencyKey: `welcome:${userId}` });
//   Bun.serve({ port: 3000, fetch: runner.handler({ 'email.send': (p, job) => send(p) }) });
import { Client, type ClientOptions } from './client.ts';
import { createHandler, type Handlers, type HandlerOptions } from './handler.ts';
import type { QueueMap } from './types.ts';

export { Client, createHandler };
export { PermanentError, RetryLaterError, RunnerError } from './errors.ts';
export { sign, verify, SIGNATURE_HEADER } from './signature.ts';
export type * from './types.ts';
export type { ClientOptions, Handlers, HandlerOptions };

export interface RunnerOptions extends ClientOptions {
  /** Needed only to receive jobs (handler). */
  signingSecret?: string;
}

/** A client plus a `handler()` factory, sharing one queue type map. */
export function createRunner<Q extends QueueMap = QueueMap>(opts: RunnerOptions) {
  const client = new Client<Q>(opts);
  return Object.assign(client, {
    handler(handlers: Handlers<Q>, extra: Omit<HandlerOptions, 'signingSecret'> = {}) {
      if (!opts.signingSecret) throw new Error('signingSecret is required to receive jobs');
      return createHandler<Q>(handlers, { signingSecret: opts.signingSecret, ...extra });
    },
  });
}
