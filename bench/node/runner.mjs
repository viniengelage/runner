import { createServer } from 'node:http';
import pg from 'pg';
import { createRunner } from '../../sdks/typescript/dist/index.js';
import { run } from './lib.mjs';

// The runner delivers each job as a signed HTTP POST to the app, so the
// "worker" here is an HTTP server using the SDK's handler, and enqueue is
// the SDK client's POST /v1/jobs. That round trip is part of what is measured.
const runner = createRunner({ url: process.env.RUNNER_URL, apiKey: process.env.RUNNER_API_KEY, signingSecret: process.env.RUNNER_SIGNING_SECRET });
const port = Number(process.env.APP_PORT ?? 8096);
let onJob = () => {};
const handle = runner.handler({ bench: async (p) => onJob(p) });

const server = createServer(async (req, res) => {
  const chunks = [];
  for await (const c of req) chunks.push(c);
  const r = await handle(new Request(`http://localhost${req.url}`, { method: req.method, headers: req.headers, body: Buffer.concat(chunks) }));
  res.writeHead(r.status, Object.fromEntries(r.headers));
  res.end(Buffer.from(await r.arrayBuffer()));
});
await new Promise((r) => server.listen(port, '127.0.0.1', r));

// Drain preloads jobs far in the future and then makes them all due at once:
// the runner has no "pause workers" switch, and the drain is timed from the
// first handler call anyway.
const db = new pg.Client({ connectionString: process.env.PG_URL });
await db.connect();
const later = new Date(Date.now() + 3600_000);

await run('runner', {
  enqueue: (p) => runner.enqueue('bench', p),
  preload: (p) => runner.enqueue('bench', p, { runAt: later }),
  startWorkers: async (hit) => {
    onJob = hit;
    await db.query(`UPDATE runner.jobs SET run_at = now() WHERE state = 'pending' AND run_at > now()`);
    return async () => {};
  },
  close: async () => { await db.end(); server.close(); },
});
