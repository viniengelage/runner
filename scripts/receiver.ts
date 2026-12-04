// A minimal app that receives jobs from the runner with no SDK: the protocol
// (docs/protocol.md) by hand. The labs use it; apps should use sdks/typescript.
//
//   RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret <slug>) bun scripts/receiver.ts
//
// Payload fields it understands:
//   sleep_ms        how long the "work" takes
//   fail            answer 500 with this message (retryable)
//   fail_attempts   answer 503 on attempts 1..n, then succeed (a service coming back)
//   status          answer this status instead (e.g. 400: not retryable)
//   retry_after     with fail/fail_attempts, send Retry-After: <seconds>
//
// IDEMPOTENT=1 makes it remember job ids (in memory): a job that already ran is
// acknowledged without running again. That is the fix for at-least-once delivery.
import { createHmac, timingSafeEqual } from 'node:crypto';

const SECRET = process.env.RUNNER_SIGNING_SECRET;
if (!SECRET) throw new Error('RUNNER_SIGNING_SECRET is required');
const PORT = Number(process.env.PORT ?? 3000);
const TOLERANCE_S = 5 * 60;
const IDEMPOTENT = process.env.IDEMPOTENT === '1';
// In production this lives in the app's database, written in the same
// transaction as the work itself. A Map is enough to see the idea.
const seen = new Map<string, 'running' | 'done'>();

type Envelope = { id: string; queue: string; attempt: number; payload: unknown; created_at: string };

function verify(header: string | null, body: string): string | null {
  if (!header) return 'missing Runner-Signature';
  let t = 0;
  const sigs: string[] = [];
  for (const part of header.split(',')) {
    const [k, v] = part.trim().split('=', 2);
    if (k === 't') t = Number(v);
    if (k === 'v1' && v) sigs.push(v);
  }
  if (!t || !sigs.length) return 'malformed signature';
  // The timestamp is checked before the HMAC: an old request is rejected even if
  // it was genuinely signed by the runner (a replay).
  if (Math.abs(Date.now() / 1000 - t) > TOLERANCE_S) return 'signature expired';
  // Sign the raw body, never a re-serialized JSON.parse(body): key order or
  // spacing would change and the HMAC would not match.
  const want = createHmac('sha256', SECRET!).update(`${t}.${body}`).digest();
  const ok = sigs.some((s) => {
    const got = Buffer.from(s, 'hex');
    return got.length === want.length && timingSafeEqual(got, want);
  });
  return ok ? null : 'signature mismatch';
}

Bun.serve({
  port: PORT,
  async fetch(req) {
    if (req.method !== 'POST') return new Response('runner receiver', { status: 200 });
    const raw = await req.text();
    const problem = verify(req.headers.get('runner-signature'), raw);
    if (problem) {
      console.warn(`✗ rejected: ${problem}`);
      return new Response(problem, { status: 401 });
    }

    const job = JSON.parse(raw) as Envelope;
    const p = (job.payload ?? {}) as {
      sleep_ms?: number; fail?: string; fail_attempts?: number; status?: number; retry_after?: number;
    };
    const tag = `${job.queue}/${job.id.slice(-8)} #${job.attempt}`;
    const retryAfter = p.retry_after ? { 'Retry-After': String(p.retry_after) } : undefined;

    if (IDEMPOTENT) {
      const state = seen.get(job.id);
      if (state === 'done') {
        console.log(`= ${tag} already done, skipping`);
        return new Response(null, { status: 200 });
      }
      if (state === 'running') {
        // A retry arrived while the first attempt is still working (it timed out
        // on the runner side). Ask to come back later: 409 would be final.
        console.log(`… ${tag} still running from an earlier attempt, come back later`);
        return new Response('in progress', { status: 503, headers: { 'Retry-After': '2' } });
      }
      seen.set(job.id, 'running');
    }

    console.log(`→ ${tag} started`);
    if (p.sleep_ms) await Bun.sleep(p.sleep_ms);
    if (p.status) {
      seen.delete(job.id);
      console.log(`✗ ${tag} answered ${p.status}`);
      return new Response(`status ${p.status} requested`, { status: p.status });
    }
    if (p.fail || (p.fail_attempts && job.attempt <= p.fail_attempts)) {
      seen.delete(job.id);
      const msg = p.fail ?? `down (attempt ${job.attempt} of ${p.fail_attempts} failing)`;
      console.log(`✗ ${tag} failed: ${msg}`);
      return new Response(msg, { status: p.fail ? 500 : 503, headers: retryAfter });
    }
    seen.set(job.id, 'done');
    // If the runner already gave up (timeout), this line still runs: the work is
    // done, but the runner recorded a failure.
    console.log(`✓ ${tag} done${req.signal.aborted ? ' (but the runner had already hung up)' : ''}`);
    return new Response(null, { status: 204 });
  },
});
console.log(`receiver listening on :${PORT}${IDEMPOTENT ? ' (idempotent)' : ''}`);
