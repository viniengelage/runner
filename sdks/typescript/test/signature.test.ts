import { expect, test } from 'bun:test';
import { sign, verify } from '../src/index.ts';

// Same vector as internal/protocol (Go) and docs/protocol.md.
test('matches the protocol test vector', async () => {
  expect(await sign('rs_test', '{"hello":"world"}', new Date(1733300000_000))).toBe(
    't=1733300000,v1=9b35f37294880b680ba64870b54ef94b134dbdd7d8f14cf154d88e2992b3224e',
  );
});

test('verify', async () => {
  const now = new Date(1733300000_000);
  const body = '{"id":"1"}';
  const header = await sign('secret', body, now);
  const at = (s: number) => ({ now: new Date(now.getTime() + s * 1000) });

  expect(await verify('secret', header, body, at(0))).toEqual({ ok: true });
  expect(await verify('secret', header, '{"id":"2"}', at(0))).toEqual({ ok: false, reason: 'mismatch' });
  expect(await verify('other', header, body, at(0))).toEqual({ ok: false, reason: 'mismatch' });
  expect(await verify('secret', header, body, at(6 * 60))).toEqual({ ok: false, reason: 'expired' });
  expect(await verify('secret', header, body, at(-4 * 60))).toEqual({ ok: true });
  expect(await verify('secret', `${header},v1=00`, body, at(0))).toEqual({ ok: true }); // rotation
  expect(await verify('secret', 'nope', body, at(0))).toEqual({ ok: false, reason: 'malformed' });
  expect(await verify('secret', null, body, at(0))).toEqual({ ok: false, reason: 'malformed' });
});
