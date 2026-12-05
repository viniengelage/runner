// Builds the dashboard into internal/dashboard/static, which the Go binary embeds.
//   bun run build          once
//   bun run build --watch  rebuild on every change under src/
//   bun run build --check  fail if the committed output is not what src/ builds
import { cp, mkdtemp, readdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { watch } from 'node:fs';
import { gzipSync } from 'bun';

const root = new URL('..', import.meta.url).pathname;
const committed = `${root}../internal/dashboard/static`;

async function build(out = committed) {
  const t = performance.now();
  await rm(out, { recursive: true, force: true });
  const results = await Promise.all([
    Bun.build({ entrypoints: [`${root}src/main.tsx`], outdir: out, naming: 'app.[ext]', minify: true, target: 'browser' }),
    Bun.build({ entrypoints: [`${root}src/styles.css`], outdir: out, naming: 'app.[ext]', minify: true, external: ['sn-pro.woff2'] }),
  ]);
  for (const r of results) if (!r.success) throw new AggregateError(r.logs, 'build failed');
  await cp(`${root}index.html`, `${out}/index.html`);
  await cp(`${root}public`, out, { recursive: true });
  // Latin covers pt-BR (accents and ç are in Latin-1); the other subsets are not needed.
  await cp(`${root}node_modules/@fontsource-variable/sn-pro/files/sn-pro-latin-wght-normal.woff2`, `${out}/sn-pro.woff2`);

  let total = 0;
  const lines = [];
  for (const f of (await readdir(out)).sort()) {
    const bytes = await Bun.file(`${out}/${f}`).bytes();
    const gz = f.endsWith('.woff2') ? bytes.length : gzipSync(bytes).length;
    if (f !== 'lab.html') total += gz;
    lines.push(`  ${f.padEnd(14)} ${(bytes.length / 1024).toFixed(1).padStart(6)} KB  ${(gz / 1024).toFixed(1).padStart(5)} KB gzip`);
  }
  console.log(`built in ${Math.round(performance.now() - t)} ms\n${lines.join('\n')}\n  dashboard total (gzip, without lab.html): ${(total / 1024).toFixed(1)} KB`);
}

if (process.argv.includes('--check')) {
  const tmp = await mkdtemp(`${tmpdir()}/runner-web-`);
  await build(tmp);
  const stale = [];
  const names = new Set([...(await readdir(tmp)), ...(await readdir(committed))]);
  for (const f of names) {
    const a = Bun.file(`${tmp}/${f}`);
    const b = Bun.file(`${committed}/${f}`);
    if (!(await a.exists()) || !(await b.exists()) || Buffer.compare(await a.bytes(), await b.bytes()) !== 0) stale.push(f);
  }
  await rm(tmp, { recursive: true });
  if (stale.length) {
    console.error(`internal/dashboard/static is out of date (${stale.join(', ')}): run bun run build in web/ and commit`);
    process.exit(1);
  }
  console.log('internal/dashboard/static is up to date');
  process.exit(0);
}

await build();
if (process.argv.includes('--watch')) {
  let timer: Timer | undefined;
  watch(`${root}src`, { recursive: true }, () => {
    clearTimeout(timer);
    timer = setTimeout(() => build().catch((e) => console.error(e)), 50);
  });
  console.log('watching src/');
}
