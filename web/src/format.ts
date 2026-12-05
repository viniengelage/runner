const nf = new Intl.NumberFormat('pt-BR');
const nf1 = new Intl.NumberFormat('pt-BR', { maximumFractionDigits: 1 });

export const n = (v: number) => nf.format(v);
export const n1 = (v: number) => nf1.format(v);
export const pct = (part: number, total: number) => (total ? `${nf1.format((part / total) * 100)}%` : '—');

export function duration(ms: number) {
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${nf1.format(ms / 1000)} s`;
  if (ms < 3_600_000) return `${Math.round(ms / 60_000)} min`;
  return `${nf1.format(ms / 3_600_000)} h`;
}

/** "há 2 s", "em 18 s", relative to now. */
export function ago(iso: string | null, now = Date.now()) {
  if (!iso) return '—';
  const d = new Date(iso).getTime() - now;
  const s = Math.abs(d) / 1000;
  const v = s < 5 ? null : s < 60 ? `${Math.round(s)} s` : s < 3600 ? `${Math.round(s / 60)} min` : s < 86400 ? `${Math.round(s / 3600)} h` : `${Math.round(s / 86400)} d`;
  if (!v) return 'agora';
  return d < 0 ? `há ${v}` : `em ${v}`;
}

const time = new Intl.DateTimeFormat('pt-BR', { hour: '2-digit', minute: '2-digit' });
const dayTime = new Intl.DateTimeFormat('pt-BR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const full = new Intl.DateTimeFormat('pt-BR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' });

/** "14:33" today, "5 dez, 09:00" otherwise. */
export function when(iso: string | null) {
  if (!iso) return '—';
  const d = new Date(iso);
  return d.toDateString() === new Date().toDateString() ? time.format(d) : dayTime.format(d).replace('.', '');
}
export const stamp = (iso: string | null) => (iso ? full.format(new Date(iso)).replace('.', '') : '—');

/** First and last 4 hex digits of a uuid: "0193a2f4…c1e8". */
export const shortId = (id: string) => `${id.slice(0, 8)}…${id.slice(-4)}`;

// rateLabel reads a token bucket the way people say it: "60 por minuto".
export function rateLabel(limit: number, periodMs: number): string {
  const units: [number, string][] = [[86_400_000, 'dia'], [3_600_000, 'hora'], [60_000, 'minuto'], [1000, 'segundo']];
  for (const [ms, name] of units) {
    if (periodMs === ms) return `${n(limit)} por ${name}`;
    if (periodMs % ms === 0) return `${n(limit)} a cada ${periodMs / ms} ${name}s`;
  }
  return `${n(limit)} a cada ${periodMs} ms`;
}
