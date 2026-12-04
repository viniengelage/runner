// A minimal app that receives jobs from the runner: the TypeScript side of
// docs/protocol.md, and a preview of what the SDK (phase 8) will hide.
//
//   RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret <slug>) bun scripts/receiver.ts
//
// It reads the same payload fields as the simulator: {"sleep_ms": 300, "fail": "reason"}.
import { createHmac, timingSafeEqual } from 'node:crypto';

const SECRET = process.env.RUNNER_SIGNING_SECRET;
if (!SECRET) throw new Error('RUNNER_SIGNING_SECRET is required');
const PORT = Number(process.env.PORT ?? 3000);
const TOLERANCE_S = 5 * 60;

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
    const p = (job.payload ?? {}) as { sleep_ms?: number; fail?: string };
    const tag = `${job.queue}/${job.id.slice(-8)} #${job.attempt}`;
    console.log(`→ ${tag} started`);
    if (p.sleep_ms) await Bun.sleep(p.sleep_ms);
    if (p.fail) {
      console.log(`✗ ${tag} failed: ${p.fail}`);
      return new Response(p.fail, { status: 500 });
    }
    // If the runner already gave up (timeout), this line still runs: the work is
    // done, but the runner recorded a failure.
    console.log(`✓ ${tag} done${req.signal.aborted ? ' (but the runner had already hung up)' : ''}`);
    return new Response(null, { status: 204 });
  },
});
console.log(`receiver listening on :${PORT}`);
