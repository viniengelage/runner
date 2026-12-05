import { Queue, Worker } from 'bullmq';
import IORedis from 'ioredis';
import { cfg, run } from './lib.mjs';

// Redis, not Postgres: the usual reference point for Node job queues.
const redis = () => new IORedis({ host: '127.0.0.1', port: Number(process.env.REDIS_PORT ?? 6390), maxRetriesPerRequest: null });
const connection = redis();
const queue = new Queue('bench', { connection });
await queue.obliterate({ force: true }).catch(() => {});

await run('bullmq', {
  enqueue: (p) => queue.add('j', p, { removeOnComplete: true }),
  startWorkers: async (hit) => {
    const w = new Worker('bench', async (job) => hit(job.data), { connection: redis(), concurrency: cfg.c, removeOnComplete: { count: 0 } });
    await w.waitUntilReady();
    return () => w.close(true);
  },
  close: async () => { await queue.close(); connection.disconnect(); },
});
