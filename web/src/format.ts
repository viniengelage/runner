import { locale, tr } from './i18n.ts';

// Intl formatters are costly to build: one set per locale.
const cache = new Map<string, Record<string, Intl.NumberFormat | Intl.DateTimeFormat>>();
function fmt() {
  const l = locale();
  let f = cache.get(l);
  if (!f) {
    f = {
      n: new Intl.NumberFormat(l),
      n1: new Intl.NumberFormat(l, { maximumFractionDigits: 1 }),
      time: new Intl.DateTimeFormat(l, { hour: '2-digit', minute: '2-digit' }),
      dayTime: new Intl.DateTimeFormat(l, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }),
      full: new Intl.DateTimeFormat(l, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' }),
    };
    cache.set(l, f);
  }
  return f as { n: Intl.NumberFormat; n1: Intl.NumberFormat; time: Intl.DateTimeFormat; dayTime: Intl.DateTimeFormat; full: Intl.DateTimeFormat };
}

export const n = (v: number) => fmt().n.format(v);
export const n1 = (v: number) => fmt().n1.format(v);
export const pct = (part: number, total: number) => (total ? `${fmt().n1.format((part / total) * 100)}%` : '—');

export function duration(ms: number) {
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${n1(ms / 1000)} s`;
  if (ms < 3_600_000) return `${Math.round(ms / 60_000)} min`;
  return `${n1(ms / 3_600_000)} h`;
}

/** "há 2 s" / "2 s ago", "em 18 s" / "in 18 s", relative to now. */
export function ago(iso: string | null, now = Date.now()) {
  if (!iso) return '—';
  const d = new Date(iso).getTime() - now;
  const s = Math.abs(d) / 1000;
  const v = s < 5 ? null : s < 60 ? `${Math.round(s)} s` : s < 3600 ? `${Math.round(s / 60)} min` : s < 86400 ? `${Math.round(s / 3600)} h` : `${Math.round(s / 86400)} d`;
  if (!v) return tr('agora', 'now');
  return d < 0 ? tr(`há ${v}`, `${v} ago`) : tr(`em ${v}`, `in ${v}`);
}

/** "14:33" today, "5 dez, 09:00" / "Dec 5, 09:00" otherwise. */
export function when(iso: string | null) {
  if (!iso) return '—';
  const d = new Date(iso);
  return d.toDateString() === new Date().toDateString() ? fmt().time.format(d) : fmt().dayTime.format(d).replace('.', '');
}
export const stamp = (iso: string | null) => (iso ? fmt().full.format(new Date(iso)).replace('.', '') : '—');

/** First and last 4 hex digits of a uuid: "0193a2f4…c1e8". */
export const shortId = (id: string) => `${id.slice(0, 8)}…${id.slice(-4)}`;

// rateLabel reads a token bucket the way people say it: "60 por minuto" / "60 per minute".
export function rateLabel(limit: number, periodMs: number): string {
  const units: [number, string, string][] = [
    [86_400_000, 'dia', 'day'],
    [3_600_000, 'hora', 'hour'],
    [60_000, 'minuto', 'minute'],
    [1000, 'segundo', 'second'],
  ];
  for (const [ms, pt, en] of units) {
    if (periodMs === ms) return tr(`${n(limit)} por ${pt}`, `${n(limit)} per ${en}`);
    if (periodMs % ms === 0) return tr(`${n(limit)} a cada ${periodMs / ms} ${pt}s`, `${n(limit)} every ${periodMs / ms} ${en}s`);
  }
  return tr(`${n(limit)} a cada ${periodMs} ms`, `${n(limit)} every ${periodMs} ms`);
}
