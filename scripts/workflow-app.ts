// The app side of scripts/lab-steps.sh: a durable workflow on the SDK.
// Every line it prints is a step body actually running, with this process's
// pid, so the lab can show that finished steps never run again, not even in
// a new process.
import { createHandler } from '../sdks/typescript/src/index.ts';

const pid = process.pid;
const log = (msg: string) => console.log(`${new Date().toISOString().slice(11, 23)} pid ${pid}  ${msg}`);

const handle = createHandler<{ 'report.build': { office: number } }>(
  {
    'report.build': async ({ office }, job) => {
      const rows = await job.step.run('fetch', () => {
        log(`fetch: office ${office}, 3 rows`);
        return [1, 2, 3];
      });
      await job.step.run('charge', () => {
        // The first try of this step fails, as a flaky payment API would.
        if (job.attempt === 1) {
          log('charge: attempt 1 fails (api down)');
          throw new Error('payment api down');
        }
        log(`charge: attempt ${job.attempt} ok, ${rows.length} rows billed`);
        return { charged: rows.length };
      });
      await job.step.sleep('cool-down', Number(process.env.SLEEP_MS ?? 4000));
      await job.step.run('notify', () => log('notify: report sent'));
    },
  },
  { signingSecret: process.env.RUNNER_SIGNING_SECRET! },
);

Bun.serve({ port: Number(process.env.PORT ?? 3998), fetch: handle });
log('app up');
