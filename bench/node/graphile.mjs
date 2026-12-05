import { Logger, makeWorkerUtils, run as runWorker } from 'graphile-worker';
import { cfg, run } from './lib.mjs';

// graphile-worker wakes on LISTEN/NOTIFY by default.
const connectionString = process.env.PG_URL;
const logger = new Logger(() => () => {});
const utils = await makeWorkerUtils({ connectionString, logger });
await utils.migrate();

await run('graphile-worker', {
  enqueue: (p) => utils.addJob('bench', p),
  startWorkers: async (hit) => {
    const runner = await runWorker({
      connectionString, concurrency: cfg.c, noHandleSignals: true, logger,
      taskList: { bench: async (p) => hit(p) },
    });
    return () => runner.stop();
  },
  close: () => utils.release(),
});
