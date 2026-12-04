// The signature scheme of docs/protocol.md, on Web Crypto: no node: imports,
// so it runs in Bun, Node 18+, Deno and edge runtimes alike.
export const SIGNATURE_HEADER = 'runner-signature';
/** How old a signature may be. Bounds replay attacks; leaves room for clock drift. */
export const DEFAULT_TOLERANCE_S = 5 * 60;

export type VerifyResult = { ok: true } | { ok: false; reason: 'malformed' | 'expired' | 'mismatch' };

const enc = new TextEncoder();

function hmacKey(secret: string, usage: 'sign' | 'verify') {
  return crypto.subtle.importKey('raw', enc.encode(secret), { name: 'HMAC', hash: 'SHA-256' }, false, [usage]);
}

function fromHex(hex: string): Uint8Array<ArrayBuffer> | null {
  if (hex.length % 2 !== 0 || !/^[0-9a-f]*$/i.test(hex)) return null;
  const out = new Uint8Array(hex.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  return out;
}

const toHex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');

/** Signs like the runner does. Useful for tests and for calling your handler by hand. */
export async function sign(secret: string, body: string, at: Date = new Date()): Promise<string> {
  const t = Math.floor(at.getTime() / 1000);
  const mac = await crypto.subtle.sign('HMAC', await hmacKey(secret, 'sign'), enc.encode(`${t}.${body}`));
  return `t=${t},v1=${toHex(new Uint8Array(mac))}`;
}

/**
 * Checks a Runner-Signature header against the RAW request body: never a
 * re-serialized JSON.parse(body), whose spacing and key order may differ.
 */
export async function verify(
  secret: string,
  header: string | null | undefined,
  body: string,
  { now = new Date(), toleranceS = DEFAULT_TOLERANCE_S } = {},
): Promise<VerifyResult> {
  if (!header) return { ok: false, reason: 'malformed' };
  let t = 0;
  const sigs: Uint8Array<ArrayBuffer>[] = [];
  for (const part of header.split(',')) {
    const i = part.indexOf('=');
    if (i < 0) return { ok: false, reason: 'malformed' };
    const k = part.slice(0, i).trim();
    const v = part.slice(i + 1).trim();
    if (k === 't') t = Number(v);
    else if (k === 'v1') {
      const sig = fromHex(v);
      if (!sig) return { ok: false, reason: 'malformed' };
      sigs.push(sig);
    }
  }
  if (!Number.isInteger(t) || t <= 0 || sigs.length === 0) return { ok: false, reason: 'malformed' };
  // Timestamp first: a genuine but old signature is a replay.
  if (Math.abs(now.getTime() / 1000 - t) > toleranceS) return { ok: false, reason: 'expired' };
  // subtle.verify compares in constant time. Several v1 values are allowed
  // (secret rotation): one match is enough.
  const key = await hmacKey(secret, 'verify');
  const data = enc.encode(`${t}.${body}`);
  for (const sig of sigs) {
    if (await crypto.subtle.verify('HMAC', key, sig, data)) return { ok: true };
  }
  return { ok: false, reason: 'mismatch' };
}
