import { canChange, usePoll, type Job, type Overview, type QueueStat } from '../api.ts';
import { ago, duration, n, n1, pct, rateLabel, shortId, when } from '../format.ts';
import { go, param, setParams } from '../router.ts';
import { byProject, project } from '../state.ts';
import { Icon, OfflineBanner, Pill, Seg, Skel, StatePill } from '../ui.tsx';
import type { IconName } from '../icons.ts';
import { tr } from '../i18n.ts';

const WINDOWS = (): [string, string][] => [
  ['900', '15 min'],
  ['3600', tr('1 hora', '1 hour')],
  ['86400', tr('24 horas', '24 hours')],
];
const windowText = (w: string) =>
  ({ '900': tr('Últimos 15 minutos', 'Last 15 minutes'), '3600': tr('Última hora', 'Last hour'), '86400': tr('Últimas 24 horas', 'Last 24 hours') })[w];

/** A tile icon per queue family, by the first word of its name. */
export function queueIcon(queue: string): IconName {
  const k = queue.split('.')[0];
  return k === 'email' ? 'mail' : k === 'invoices' ? 'receipt' : k === 'ai' ? 'sparkle' : k?.startsWith('routine') ? 'calendar-check' : 'list';
}

export function OverviewPage() {
  const w = param('w') ?? '3600';
  const ov = usePoll<{ overview: Overview }>(`/api/overview?window=${w}`);
  const jobs = usePoll<Job[]>('/api/jobs?limit=60');
  const queues = usePoll<QueueStat[]>('/api/queues', 2000);
  const o = ov.value?.overview;
  const recent = byProject(jobs.value)?.slice(0, 6);

  if (!o || !recent) return <Loading />;
  const total = Object.values(o.counts).reduce((a, b) => a + b, 0);
  if (total === 0) return <FirstUse />;

  const step = o.window.seconds / o.throughput.length;
  const rate = (b: { completed: number; failed: number }) => (b.completed + b.failed) / step;
  const last = o.throughput.slice(-3);
  const now = last.reduce((s, b) => s + rate(b), 0) / last.length;
  const peak = o.throughput.reduce((p, b) => (rate(b) > rate(p) ? b : p), o.throughput[0]!);
  const max = Math.max(1, ...o.throughput.map((b) => b.completed + b.failed));
  const busy = (byProject(queues.value) ?? []).slice().sort((a, b) => b.running + b.pending - (a.running + a.pending)).slice(0, 4);

  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">{tr('Visão geral', 'Overview')}</h1>
          <span class="t-cap">
            {windowText(w)} · {tr('os números somam todos os projetos', 'numbers add up all projects')}
            {project.value && tr(`; as listas mostram só ${project.value}`, `; lists show only ${project.value}`)}
          </span>
        </div>
        <Seg value={w} options={WINDOWS()} onChange={(v) => setParams({ w: v })} />
      </div>
      <OfflineBanner />
      <section class="card summary" aria-label={tr('Resumo', 'Summary')}>
        <Stat label={tr('Na fila', 'Queued')} value={n(o.counts.pending)} sub={tr(`${n(o.counts.retrying)} aguardando retry`, `${n(o.counts.retrying)} waiting to retry`)} />
        <Stat
          label={tr('Rodando', 'Running')}
          value={n(o.counts.running)}
          sub={o.workers.length > 1 ? tr(`em ${o.workers.length} instâncias`, `on ${o.workers.length} instances`) : tr('em 1 instância', 'on 1 instance')}
        />
        <Stat
          label={tr('Concluídos', 'Completed')}
          value={n(o.window.completed)}
          sub={tr(`${pct(o.window.first_try, o.window.completed)} na primeira tentativa`, `${pct(o.window.first_try, o.window.completed)} on the first try`)}
        />
        <Stat label={tr('Falharam', 'Failed')} value={n(o.window.failed)} sub={tr(`${n(o.counts.failed)} no total, esperando alguém olhar`, `${n(o.counts.failed)} in total, waiting for someone to look`)} />
      </section>
      <div class="cols">
        <section class="card">
          <div class="card-head">
            <span class="t-body-s">{tr('Jobs recentes', 'Recent jobs')}</span>
            <span class="t-cap">{tr('Do mais novo para o mais antigo', 'Newest first')}</span>
            <a class="link" href="#/jobs">
              {tr('Ver todos', 'See all')}
            </a>
          </div>
          {recent.length === 0 ? (
            <p class="empty t-cap">{tr('Nenhum job deste projeto ainda.', 'No jobs for this project yet.')}</p>
          ) : (
            <div class="rows">
              {recent.map((j) => (
                <JobRow job={j} />
              ))}
            </div>
          )}
        </section>
        <div class="stack">
          <section class="card" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
            <div class="card-head" style={{ justifyContent: 'space-between' }}>
              <span class="t-body-s">{tr('Vazão', 'Throughput')}</span>
              <span class="t-cap" style={{ flex: 'none' }}>
                {tr('jobs por segundo', 'jobs per second')}
              </span>
            </div>
            <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
              <span class="t-title">{n1(now)}</span>
              <span class="t-cap">
                {tr(`agora · pico de ${n1(rate(peak))} às ${when(peak.at)}`, `now · peak of ${n1(rate(peak))} at ${when(peak.at)}`)}
              </span>
            </div>
            <div class="bars" role="img" aria-label={tr('Jobs concluídos e falhas por intervalo', 'Completed and failed jobs per interval')}>
              {o.throughput.map((b) => (
                <div title={tr(`${when(b.at)}: ${b.completed} concluídos, ${b.failed} falhas`, `${when(b.at)}: ${b.completed} completed, ${b.failed} failed`)}>
                  {b.failed > 0 && <i class="f" style={{ height: `${(b.failed / max) * 88}px` }} />}
                  {b.completed > 0 && <i style={{ height: `${(b.completed / max) * 88}px` }} />}
                </div>
              ))}
            </div>
            <div class="legend t-cap" style={{ justifyContent: 'space-between' }}>
              <div class="legend">
                <span>{tr('Concluídos', 'Completed')}</span>
                <span class="f">{tr('Falhas', 'Failures')}</span>
              </div>
              {windowText(w)?.toLowerCase()}
            </div>
          </section>
          <section class="card">
            <div class="card-head" style={{ justifyContent: 'space-between' }}>
              <span class="t-body-s">{tr('Filas', 'Queues')}</span>
              <a class="link" href="#/queues">
                {tr('Gerenciar', 'Manage')}
              </a>
            </div>
            {busy.length === 0 ? (
              <p class="t-cap" style={{ padding: '10px 0' }}>
                {tr('Nenhuma fila com jobs agora.', 'No queue has jobs right now.')}
              </p>
            ) : (
              <div class="rows">
                {busy.map((q) => (
                  <QueueLine q={q} />
                ))}
              </div>
            )}
          </section>
        </div>
      </div>
    </div>
  );
}

const Stat = ({ label, value, sub }: { label: string; value: string; sub: string }) => (
  <div>
    <span class="t-cap">{label}</span>
    <span class="t-title">{value}</span>
    <span class="t-cap ellipsis">{sub}</span>
  </div>
);

export function JobRow({ job: j }: { job: Job }) {
  const took = j.started_at && j.finished_at ? duration(new Date(j.finished_at).getTime() - new Date(j.started_at).getTime()) : j.state === 'running' && j.started_at ? duration(Date.now() - new Date(j.started_at).getTime()) : '—';
  const at = j.state === 'pending' && new Date(j.run_at) > new Date() ? tr(`volta ${ago(j.run_at)}`, `runs ${ago(j.run_at)}`) : ago(j.finished_at ?? j.started_at ?? j.created_at);
  return (
    <div class="row click" onClick={() => go('/jobs', { job: j.id })}>
      <span class="tile">
        <Icon name={queueIcon(j.queue)} />
      </span>
      <div class="grow">
        <span class="t-body-m fg">{j.queue}</span>
        <span class="t-cap ellipsis">
          {shortId(j.id)} · {j.project_slug}
          {j.last_error && j.state !== 'completed' ? ` · ${j.last_error}` : ''}
        </span>
      </div>
      <StatePill job={j} />
      <span class="t-cap" style={{ width: '48px' }}>
        {j.attempts - j.step_base} {tr('de', 'of')} {j.max_attempts}
      </span>
      <span class="t-cap" style={{ width: '56px' }}>{took}</span>
      <span class="t-cap" style={{ width: '84px' }}>{at}</span>
      <span style={{ width: '92px', textAlign: 'right' }}>
        {canChange.value && j.state === 'failed' && <span class="link">{tr('Tentar de novo', 'Retry')}</span>}
      </span>
    </div>
  );
}

function QueueLine({ q }: { q: QueueStat }) {
  const full = q.concurrency !== null && q.running >= q.concurrency;
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', padding: '10px 0' }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
        <div class="grow" style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
          <span class="t-body-m fg ellipsis">{q.name}</span>
          <span class="t-cap">
            {tr(`${n(q.running)} rodando · ${n(q.pending)} na fila`, `${n(q.running)} running · ${n(q.pending)} queued`)}
          </span>
        </div>
        {q.concurrency === null ? (
          <span class="t-cap">{q.rate_limit !== null ? rateLabel(q.rate_limit, q.rate_period_ms!) : q.key_concurrency !== null ? tr(`${q.key_concurrency} por chave`, `${q.key_concurrency} per key`) : tr('Sem limite', 'No limit')}</span>
        ) : full ? (
          <Pill tone="warning">
            {tr(`No limite · ${q.running} de ${q.concurrency}`, `At the limit · ${q.running} of ${q.concurrency}`)}
          </Pill>
        ) : (
          <span class="t-cap">
            {q.running} {tr('de', 'of')} {q.concurrency}
          </span>
        )}
      </div>
      {q.concurrency !== null && (
        <div class="meter">
          <i class={full ? 'full' : ''} style={{ width: `${Math.min(100, (q.running / q.concurrency) * 100)}%` }} />
        </div>
      )}
    </div>
  );
}

function Loading() {
  return (
    <div class="content" aria-busy="true">
      <div class="head">
        <div class="hgroup">
          <Skel w={180} h={32} r={8} />
          <Skel w={220} />
        </div>
        <Skel w={200} h={32} r={10} />
      </div>
      <div class="card summary">
        {[0, 1, 2, 3].map(() => (
          <div>
            <Skel w={64} />
            <Skel w={96} h={32} r={8} />
            <Skel w={150} />
          </div>
        ))}
      </div>
      <div class="cols">
        <div class="card rows">
          {[0, 1, 2, 3, 4, 5].map(() => (
            <div class="row">
              <Skel w={36} h={36} r={10} />
              <div class="grow">
                <Skel w={140} />
                <Skel w={220} h={12} />
              </div>
              <Skel w={84} h={22} r={999} />
            </div>
          ))}
        </div>
        <div class="stack">
          <div class="card stack" style={{ gap: '12px' }}>
            <Skel w={80} />
            <Skel w="100%" h={88} r={8} />
          </div>
        </div>
      </div>
    </div>
  );
}

function FirstUse() {
  const steps: [string, string, string][] = [
    [
      tr('Crie um projeto', 'Create a project'),
      tr('Ele guarda a API key, o segredo de assinatura e a URL que recebe os jobs.', 'It holds the API key, the signing secret and the URL that receives the jobs.'),
      'runner project create my-app \\\n  --endpoint https://my-app.com/jobs',
    ],
    [
      tr('Receba jobs no seu app', 'Receive jobs in your app'),
      tr('O handler do SDK verifica a assinatura e chama a função de cada fila.', "The SDK's handler checks the signature and calls each queue's function."),
      "Bun.serve({ fetch: runner.handler({\n  'email.send': (p, job) => send(p) }) })",
    ],
    [tr('Enfileire o primeiro job', 'Enqueue the first job'), tr('Ele aparece aqui em menos de um segundo.', 'It shows up here in under a second.'), "await runner.enqueue('email.send',\n  { to: 'ana@example.com' })"],
  ];
  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">{tr('Visão geral', 'Overview')}</h1>
          <span class="t-cap">{tr('Nenhum job ainda', 'No jobs yet')}</span>
        </div>
      </div>
      <OfflineBanner />
      <section class="card" style={{ padding: '32px', display: 'flex', flexDirection: 'column', gap: '24px' }}>
        <div style={{ display: 'flex', gap: '16px', alignItems: 'center' }}>
          <span class="tile" style={{ width: '40px', height: '40px' }}>
            <Icon name="sparkle" size={20} />
          </span>
          <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px' }}>
            <span class="t-body-s">{tr('O runner está no ar e esperando o primeiro job', 'The runner is up and waiting for its first job')}</span>
            <span class="t-cap">
              {tr('São três passos. O guia completo está em docs/integration.md, no repositório do runner.', "Three steps. The full guide is docs/integration.md, in the runner's repository.")}
            </span>
          </div>
          <a class="btn primary" href="#/projects">
            <Icon name="folder" />
            {tr('Ver projetos', 'See projects')}
          </a>
        </div>
        <hr style={{ border: '0px', borderTop: '1px solid var(--divider)' }} />
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: '24px' }}>
          {steps.map(([t, d, code], i) => (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <div style={{ display: 'flex', gap: '10px', alignItems: 'center' }}>
                <span class="badge tone-neutral">{i + 1}</span>
                <span class="t-body-s">{t}</span>
              </div>
              <span class="t-cap">{d}</span>
              <pre class="code">{code}</pre>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
