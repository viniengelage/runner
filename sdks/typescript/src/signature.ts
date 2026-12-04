// The signature scheme of docs/protocol.md. Uses node:crypto, available in Bun,
// Node and Deno (with the node: prefix).
import { createHmac, timingSafeEqual } from 'node:crypto';

export const SIGNATURE_HEADER = 'runner-signature';
/** How old a signature may be. Bounds replay attacks; leaves room for clock drift. */
export const DEFAULT_TOLERANCE_S = 5 * 60;

export type VerifyResult = { ok: true } | { ok: false; reason: 'malformed' | 'expired' | 'mismatch' };

function mac(secret: string, t: number, body: string): Buffer {
  return createHmac('sha256', secret).update(`${t}.${body}`).digest();
}

/** Signs like the runner does. Useful for tests and for calling your handler by hand. */
export function sign(secret: string, body: string, at: Date = new Date()): string {
  const t = Math.floor(at.getTime() / 1000);
  return `t=${t},v1=${mac(secret, t, body).toString('hex')}`;
}

/**
 * Checks a Runner-Signature header against the RAW request body: never a
 * re-serialized JSON.parse(body), whose spacing and key order may differ.
 */
export function verify(
  secret: string,
  header: string | null | undefined,
  body: string,
  { now = new Date(), toleranceS = DEFAULT_TOLERANCE_S } = {},
): VerifyResult {
  if (!header) return { ok: false, reason: 'malformed' };
  let t = 0;
  const sigs: Buffer[] = [];
  for (const part of header.split(',')) {
    const i = part.indexOf('=');
    if (i < 0) return { ok: false, reason: 'malformed' };
    const k = part.slice(0, i).trim();
    const v = part.slice(i + 1).trim();
    if (k === 't') t = Number(v);
    else if (k === 'v1') {
      if (!/^[0-9a-f]+$/i.test(v)) return { ok: false, reason: 'malformed' };
      sigs.push(Buffer.from(v, 'hex'));
    }
  }
  if (!Number.isInteger(t) || t <= 0 || sigs.length === 0) return { ok: false, reason: 'malformed' };
  // Timestamp first: a genuine but old signature is a replay.
  if (Math.abs(now.getTime() / 1000 - t) > toleranceS) return { ok: false, reason: 'expired' };
  const want = mac(secret, t, body);
  // Several v1 values are allowed (secret rotation): one match is enough.
  // timingSafeEqual takes the same time however many bytes match.
  const ok = sigs.some((s) => s.length === want.length && timingSafeEqual(s, want));
  return ok ? { ok: true } : { ok: false, reason: 'mismatch' };
}
