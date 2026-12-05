// Shared harness for the Node drivers. Every driver runs one scenario and
// prints one JSON line; run.sh collects them.
//   enqueue: N jobs, C producers at once, timed.
//   drain:   N jobs already waiting; timed from the first handler call to the last.
//   latency: workers idle, RATE jobs/s for DURATION s; enqueue -> handler start.
export const cfg = {
  scenario: process.argv[2],
  n: Number(process.env.N ?? 10000),
  c: Number(process.env.C ?? 10),
  rate: Number(process.env.RATE ?? 200),
  duration: Number(process.env.DURATION ?? 20),
};

export const now = () => performance.timeOrigin + performance.now(); // ms, sub-ms precision

export function pct(xs, p) {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.min(s.length - 1, Math.floor((p / 100) * s.length))];
}

// Calls fn(i) for i in [0, n) with at most c in flight.
export async function pool(n, c, fn) {
  let next = 0;
  await Promise.all(Array.from({ length: c }, async () => {
    while (next < n) await fn(next++);
  }));
}

// A sink the handlers report to; resolves once `want` calls arrived.
export function sink(want) {
  const seen = { count: 0, first: 0, last: 0, lat: [] };
  let done;
  seen.done = new Promise((r) => (done = r));
  seen.hit = (payload) => {
    const t = now();
    if (seen.count === 0) seen.first = t;
    seen.count++;
    seen.last = t;
    if (payload?.t) seen.lat.push(t - payload.t);
    if (seen.count === want) done();
  };
  return seen;
}

export function report(tool, extra) {
  console.log(JSON.stringify({ tool, scenario: cfg.scenario, n: cfg.n, c: cfg.c, ...extra }));
}

// Runs the scenario with tool-specific enqueue and worker start/stop.
//   enqueue(payload) -> Promise
//   startWorkers(onJob) -> Promise<stop()>
export async function run(tool, { enqueue, startWorkers, preload = enqueue, close = async () => {} }) {
  const { scenario, n, c } = cfg;
  if (scenario === 'enqueue') {
    const t0 = now();
    await pool(n, c, () => enqueue({}));
    const s = (now() - t0) / 1000;
    report(tool, { seconds: s, per_sec: n / s });
  } else if (scenario === 'drain') {
    await pool(n, c, () => preload({}));
    const seen = sink(n);
    const stop = await startWorkers(seen.hit);
    await seen.done;
    const s = (seen.last - seen.first) / 1000;
    report(tool, { seconds: s, per_sec: (n - 1) / s });
    await stop();
  } else if (scenario === 'latency') {
    const total = cfg.rate * cfg.duration;
    const warm = sink(50);
    let target = warm;
    const stop = await startWorkers((p) => target.hit(p));
    for (let i = 0; i < 50; i++) await enqueue({ t: now() });
    await warm.done;
    const seen = sink(total);
    target = seen;
    const gap = 1000 / cfg.rate, t0 = now();
    for (let i = 0; i < total; i++) {
      const wait = t0 + i * gap - now();
      if (wait > 0) await new Promise((r) => setTimeout(r, wait));
      enqueue({ t: now() }).catch((e) => { console.error(e); process.exit(1); });
    }
    await seen.done;
    report(tool, { rate: cfg.rate, jobs: total, p50_ms: pct(seen.lat, 50), p95_ms: pct(seen.lat, 95), p99_ms: pct(seen.lat, 99), max_ms: Math.max(...seen.lat) });
    await stop();
  } else {
    throw new Error(`unknown scenario ${scenario}`);
  }
  await close();
  process.exit(0);
}
