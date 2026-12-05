import type { ComponentChildren } from 'preact';
import { conn, streaming, type Job } from './api.ts';
import { ICONS, type IconName } from './icons.ts';
import { stamp } from './format.ts';
import { tr } from './i18n.ts';

export function Icon({ name, size = 16 }: { name: IconName; size?: 16 | 20 }) {
  return (
    <svg
      class="icon"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.75"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
      dangerouslySetInnerHTML={{ __html: ICONS[name] }}
    />
  );
}

export type Tone = 'neutral' | 'info' | 'warning' | 'success' | 'danger';

export const Pill = ({ tone, children }: { tone: Tone; children: ComponentChildren }) => (
  <span class={`pill tone-${tone}`}>{children}</span>
);

/** Job state as the design names it; a pending job that already ran is waiting for a retry. */
type StateOf = Pick<Job, 'state'> & Partial<Pick<Job, 'last_error' | 'run_at'>>;

export function jobState(j: StateOf): [string, Tone] {
  switch (j.state) {
    case 'pending':
      if (j.last_error) return [tr('Aguardando retry', 'Retry pending'), 'warning'];
      // Delayed, or a workflow sleeping between steps.
      if (j.run_at && new Date(j.run_at).getTime() > Date.now() + 1000) return [tr('Agendado', 'Scheduled'), 'neutral'];
      return [tr('Na fila', 'Queued'), 'neutral'];
    case 'running':
      return [tr('Rodando', 'Running'), 'info'];
    case 'completed':
      return [tr('Concluído', 'Completed'), 'success'];
    case 'failed':
      return [tr('Falhou', 'Failed'), 'danger'];
    default:
      return [tr('Cancelado', 'Cancelled'), 'neutral'];
  }
}

export function StatePill({ job }: { job: StateOf }) {
  const [label, tone] = jobState(job);
  return <Pill tone={tone}>{label}</Pill>;
}

export const Skel = ({ w, h = 16, r }: { w: number | string; h?: number; r?: number }) => (
  <div class="skel" style={{ width: typeof w === 'number' ? `${w}px` : w, height: `${h}px`, borderRadius: r === undefined ? undefined : `${r}px` }} />
);

export function Seg<T extends string>(props: { value: T; options: [T, string, string?][]; onChange: (v: T) => void; lg?: boolean }) {
  return (
    <div class={`seg${props.lg ? ' lg' : ''}`} role="tablist">
      {props.options.map(([v, label, count]) => (
        <button role="tab" aria-selected={v === props.value} class={v === props.value ? 'on' : ''} onClick={() => props.onChange(v)}>
          {label}
          {count !== undefined && <span class="muted" style={{ fontWeight: 400 }}>{count}</span>}
        </button>
      ))}
    </div>
  );
}

export function LivePill() {
  const { lastOk, failing } = conn.value;
  const [tone, text]: [Tone, string] = failing
    ? ['warning', tr('Reconectando…', 'Reconnecting…')]
    : !lastOk
      ? ['neutral', tr('Conectando…', 'Connecting…')]
      : streaming.value
        ? ['success', tr('Ao vivo', 'Live')]
        : ['success', tr('Ao vivo · atualiza a cada segundo', 'Live · refreshes every second')];
  return (
    <span class={`pill live tone-${tone}`} role="status">
      <i class="dot" />
      {text}
    </span>
  );
}

/** Shown while the API is unreachable: the numbers on screen stopped at lastOk. */
export function OfflineBanner() {
  const { lastOk, failing } = conn.value;
  if (!failing || !lastOk) return null;
  return (
    <div class="banner tone-warning" role="alert">
      <Icon name="circle-alert" size={20} />
      <div>
        <span class="t-body-m">{tr('Sem conexão com a API do runner desde', 'No connection to the runner API since')} {stamp(lastOk.toISOString())}</span>
        <span class="t-cap" style={{ color: 'inherit' }}>
          {tr(
            'Os números abaixo pararam nesse horário. Os jobs continuam rodando se as instâncias estiverem no ar.',
            'The numbers below stopped at that time. Jobs keep running as long as the instances are up.',
          )}
        </span>
      </div>
    </div>
  );
}

const WEEKDAYS = {
  pt: ['Domingo', 'Segunda', 'Terça', 'Quarta', 'Quinta', 'Sexta', 'Sábado'],
  en: ['Sundays', 'Mondays', 'Tuesdays', 'Wednesdays', 'Thursdays', 'Fridays', 'Saturdays'],
};

/** The cron patterns apps actually write, in words; anything else stays as the expression. */
export function cronText(expr: string): string {
  const named: Record<string, string> = {
    '@hourly': tr('A cada hora', 'Every hour'),
    '@daily': tr('Todo dia à meia-noite', 'Every day at midnight'),
    '@midnight': tr('Todo dia à meia-noite', 'Every day at midnight'),
    '@weekly': tr('Domingo à meia-noite', 'Sundays at midnight'),
    '@monthly': tr('Dia 1, à meia-noite', 'On the 1st, at midnight'),
  };
  if (named[expr]) return named[expr];
  const f = expr.trim().split(/\s+/);
  if (f.length !== 5) return expr;
  const [mi, h, dom, mon, dow] = f as [string, string, string, string, string];
  if (f.every((x) => x === '*')) return tr('A cada minuto', 'Every minute');
  if (/^\*\/\d+$/.test(mi) && h === '*' && dom === '*' && mon === '*' && dow === '*') return tr(`A cada ${mi.slice(2)} minutos`, `Every ${mi.slice(2)} minutes`);
  if (!/^\d+$/.test(mi) || !/^\d+$/.test(h) || mon !== '*') return expr;
  const at = `${h.padStart(2, '0')}:${mi.padStart(2, '0')}`;
  if (dom === '*' && dow === '*') return tr(`Todo dia às ${at}`, `Every day at ${at}`);
  if (dom === '*' && dow === '1-5') return tr(`Dias úteis às ${at}`, `Weekdays at ${at}`);
  if (dom === '*' && /^[0-6]$/.test(dow)) return tr(`${WEEKDAYS.pt[+dow]} às ${at}`, `${WEEKDAYS.en[+dow]} at ${at}`);
  if (/^\d+$/.test(dom) && dow === '*') return tr(`Dia ${dom}, às ${at}`, `On day ${dom}, at ${at}`);
  return expr;
}

export const BrandMark = () => (
  <span class="mark">
    <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M1 1l6 6-6 6M7.5 1l6 6-6 6" />
    </svg>
  </span>
);
