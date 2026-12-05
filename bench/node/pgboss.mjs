import { PgBoss } from 'pg-boss';
import { cfg, run } from './lib.mjs';

// Configured as pg-boss documents for latency and throughput:
// - useListenNotify + a notify queue: an insert wakes idle workers.
// - A worker sleeps the polling interval after every fetch unless notified
//   or bursting, so one-job fetches drain slowly. Instead one worker fetches
//   batches of C with burstWhenBatchFull and runs each batch concurrently:
//   C jobs in flight, like the other tools.
const boss = new PgBoss({ connectionString: process.env.PG_URL, max: cfg.c + 5, useListenNotify: true });
boss.on('error', (e) => console.error(e));
await boss.start();
await boss.createQueue('bench', { notify: true });

await run('pg-boss', {
  enqueue: (p) => boss.send('bench', p),
  startWorkers: async (hit) => {
    const id = await boss.work('bench', { localConcurrency: 1, batchSize: cfg.c, burstWhenBatchFull: true, pollingIntervalSeconds: 0.5 },
      async (jobs) => { await Promise.all(jobs.map(async (j) => hit(j.data))); });
    return () => boss.offWork('bench', { id });
  },
  close: () => boss.stop({ graceful: false }),
});
