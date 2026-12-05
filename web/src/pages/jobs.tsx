import { useSignal } from '@preact/signals';
import { api, canChange, usePoll, type Attempt, type Job, type Step, type Overview } from '../api.ts';
import { ago, duration, n, stamp } from '../format.ts';
import { param, setParams } from '../router.ts';
import { byProject } from '../state.ts';
import { Icon, OfflineBanner, Seg, Skel, StatePill } from '../ui.tsx';
import { tr } from '../i18n.ts';

type Tab = '' | 'pending' | 'running' | 'completed' | 'failed' | 'cancelled';

export function JobsPage() {
  const raw = param('state') ?? 'failed';
  const tab = (raw === 'all' ? '' : raw) as Tab;
  const queue = param('queue') ?? '';
  const ov = usePoll<{ overview: Overview }>('/api/overview', 2000);
  const jobs = usePoll<Job[]>(`/api/jobs?limit=200&state=${tab}`);
  const c = ov.value?.overview.counts;
  const all = byProject(jobs.value);
  const queues = [...new Set(all?.map((j) => j.queue))].sort();
  const rows = queue ? all?.filter((j) => j.queue === queue) : all;
  const total = c ? Object.values(c).reduce((a, b) => a + b, 0) : undefined;
  const cnt = (v: number | undefined) => (v === undefined ? undefined : n(v));

  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">Jobs</h1>
          <span class="t-cap">
            {tr(
              'Falhas finais ficam aqui até alguém tentar de novo. Mostra os 200 mais novos de cada estado.',
              'Final failures stay here until someone retries them. Shows the 200 newest of each state.',
            )}
          </span>
        </div>
      </div>
      <OfflineBanner />
      <div class="head" style={{ alignItems: 'center' }}>
        <Seg
          lg
          value={tab}
          onChange={(v) => setParams({ state: v || 'all', queue: null })}
          options={[
            ['', tr('Todos', 'All'), cnt(total)],
            ['pending', tr('Na fila', 'Queued'), cnt(c && c.pending + c.retrying)],
            ['running', tr('Rodando', 'Running'), cnt(c?.running)],
            ['completed', tr('Concluídos', 'Completed'), cnt(c?.completed)],
            ['failed', tr('Falharam', 'Failed'), cnt(c?.failed)],
            ['cancelled', tr('Cancelados', 'Cancelled'), cnt(c?.cancelled)],
          ]}
        />
        <label class="chip">
          <span class="muted">{tr('Fila', 'Queue')}</span>
          <b>{queue || tr('Todas', 'All')}</b>
          <Icon name="chevron-down" />
          <select aria-label={tr('Fila', 'Queue')} value={queue} onChange={(e) => setParams({ queue: e.currentTarget.value || null })}>
            <option value="">{tr('Todas', 'All')}</option>
            {queues.map((q) => (
              <option value={q}>{q}</option>
            ))}
          </select>
        </label>
      </div>
      <section class="card table">
        <div class="row thead">
          <span style={{ flex: 1 }}>Job</span>
          {tab === '' && <span style={{ width: '128px' }}>{tr('Estado', 'State')}</span>}
          <span style={{ width: '72px' }}>{tr('Tentativas', 'Attempts')}</span>
          <span style={{ width: '320px' }}>{tr('Último erro', 'Last error')}</span>
          <span style={{ width: '80px' }} class="num">
            {tr('Quando', 'When')}
          </span>
        </div>
        {!rows ? (
          [0, 1, 2, 3, 4].map(() => (
            <div class="row">
              <div class="grow">
                <Skel w={140} />
                <Skel w={200} h={12} />
              </div>
              <Skel w={320} h={12} />
            </div>
          ))
        ) : rows.length === 0 ? (
          <div class="empty">
            <span class="t-body-s">{tr('Nada por aqui', 'Nothing here')}</span>
            <span class="t-cap">
              {tab === 'failed'
                ? tr('Nenhuma falha final. Os retries estão dando conta.', 'No final failures. Retries are keeping up.')
                : tr('Nenhum job neste estado agora.', 'No jobs in this state right now.')}
            </span>
          </div>
        ) : (
          <div class="rows">
            {rows.map((j) => (
              <div class="row click" onClick={() => setParams({ job: j.id })}>
                <div class="grow">
                  <span class="t-body-m fg">{j.queue}</span>
                  <span class="t-cap ellipsis">
                    {j.id.slice(0, 8)}…{j.id.slice(-4)} · {j.project_slug}
                  </span>
                </div>
                {tab === '' && (
                  <span style={{ width: '128px' }}>
                    <StatePill job={j} />
                  </span>
                )}
                <span class="t-cap" style={{ width: '72px' }}>
                  {j.attempts - j.step_base} {tr('de', 'of')} {j.max_attempts}
                </span>
                <span class="t-cap ellipsis" style={{ width: '320px', color: 'var(--fg-body)' }} title={j.last_error ?? ''}>
                  {j.last_error ?? '—'}
                </span>
                <span class="t-cap num" style={{ width: '80px' }}>
                  {ago(j.finished_at ?? j.started_at ?? j.created_at)}
                </span>
              </div>
            ))}
          </div>
        )}
      </section>
      <JobSheet />
    </div>
  );
}

type Detail = Job & { history: Attempt[]; steps: Step[] };

/** The job named by ?job=, on any page. */
export function JobSheet() {
  const id = param('job');
  const d = usePoll<Detail>(id ? `/api/jobs/${encodeURIComponent(id)}` : null);
  const busy = useSignal(false);
  const error = useSignal('');
  if (!id) return null;
  const j = d.value?.id === id ? d.value : undefined;
  const close = () => setParams({ job: null });

  const act = async (op: 'retry' | 'cancel') => {
    busy.value = true;
    error.value = '';
    try {
      d.value = { ...(await api<Job>(`/api/jobs/${id}/${op}`, { method: 'POST' })), history: j?.history ?? [], steps: j?.steps ?? [] };
    } catch (e) {
      error.value = (e as Error).message;
    } finally {
      busy.value = false;
    }
  };

  return (
    <section class="sheet" role="dialog" aria-label={tr('Detalhe do job', 'Job detail')}>
      <div class="sheet-head">
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
          <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
            <span class="t-body-s">{j?.queue ?? 'Job'}</span>
            {j && <StatePill job={j} />}
          </div>
          <span class="t-cap ellipsis">{id}</span>
        </div>
        <button class="icon-btn" aria-label={tr('Fechar', 'Close')} onClick={close}>
          <Icon name="x" />
        </button>
      </div>
      <div class="sheet-body">
        {!j ? (
          d.value === undefined ? (
            <Skel w="100%" h={120} r={10} />
          ) : (
            <span class="t-cap">{tr('Nenhum job com esse id.', 'No job with this id.')}</span>
          )
        ) : (
          <>
            <Explain j={j} />
            {error.value && (
              <div class="banner tone-danger">
                <Icon name="circle-alert" />
                <div class="t-cap" style={{ color: 'inherit' }}>
                  {error.value}
                </div>
              </div>
            )}
            <div class="kv">
              <span class="t-cap-s">{tr('Dados', 'Details')}</span>
              <KV k={tr('Fila', 'Queue')} v={j.queue} />
              <KV k={tr('Projeto', 'Project')} v={j.project_slug} />
              <KV k={tr('Criado', 'Created')} v={stamp(j.created_at)} />
              {j.idempotency_key && <KV k={tr('Chave de idempotência', 'Idempotency key')} v={j.idempotency_key} />}
              {j.dedup_key && <KV k={tr('Chave de deduplicação', 'Dedup key')} v={j.dedup_key} />}
              {j.concurrency_key && <KV k={tr('Chave de concorrência', 'Concurrency key')} v={j.concurrency_key} />}
              <KV
                k={j.step_base ? tr('Tentativas do passo atual', 'Attempts of the current step') : tr('Tentativas', 'Attempts')}
                v={tr(
                  `${j.attempts - j.step_base} de ${j.max_attempts} · backoff a partir de ${duration(j.retry_delay_ms)}`,
                  `${j.attempts - j.step_base} of ${j.max_attempts} · backoff from ${duration(j.retry_delay_ms)}`,
                )}
              />
              <KV k={tr('Timeout por tentativa', 'Timeout per attempt')} v={j.timeout_ms ? duration(j.timeout_ms) : tr('padrão do runner', "runner's default")} />
              {j.worker && <KV k={tr('Instância', 'Instance')} v={j.worker} />}
            </div>
            <hr />
            <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <span class="t-cap-s">Payload</span>
              <pre class="code">{JSON.stringify(j.payload, null, 2)}</pre>
            </div>
            {j.steps.length > 0 && (
              <>
                <hr />
                <div class="list">
                  <span class="t-cap-s">{tr('Passos', 'Steps')}</span>
                  {j.steps.map((s, i) => (
                    <div class="list-row">
                      <span class={`badge tone-${new Date(s.completed_at).getTime() > Date.now() ? 'info' : 'success'}`}>{i + 1}</span>
                      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
                        <span class="fg ellipsis">{s.id}</span>
                        <span class="t-cap ellipsis">{stepText(s)}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </>
            )}
            <hr />
            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <span class="t-cap-s">{j.steps.length > 0 ? tr('Chamadas ao app', 'Calls to the app') : tr('Tentativas', 'Attempts')}</span>
              {j.history.length === 0 && <span class="t-cap">{tr('Ainda não rodou.', 'Has not run yet.')}</span>}
              {j.history
                .slice()
                .reverse()
                .map((a, i) => (
                  <div class="attempt">
                    <span class={`badge tone-${a.outcome !== 'failed' ? 'success' : i === 0 && j.state === 'failed' ? 'danger' : 'neutral'}`}>{a.attempt}</span>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
                      <span class="fg">{a.error ?? (a.outcome === 'step' ? tr(`Passo ${a.step_id} registrado`, `Step ${a.step_id} recorded`) : tr('Concluída', 'Completed'))}</span>
                      <span class="t-cap">
                        {stamp(a.started_at)} · {tr('levou', 'took')} {duration(new Date(a.finished_at).getTime() - new Date(a.started_at).getTime())} · {a.worker}
                      </span>
                    </div>
                  </div>
                ))}
            </div>
          </>
        )}
      </div>
      {j && (
        <div class="sheet-foot">
          <button class="btn" onClick={() => navigator.clipboard?.writeText(j.id)}>
            {tr('Copiar id', 'Copy id')}
          </button>
          {canChange.value && (j.state === 'failed' || j.state === 'cancelled') && (
            <button class="btn primary" disabled={busy.value} onClick={() => act('retry')}>
              <Icon name="history" />
              {tr('Tentar de novo', 'Retry')}
            </button>
          )}
          {canChange.value && (j.state === 'pending' || j.state === 'running') && (
            <button class="btn" disabled={busy.value} onClick={() => act('cancel')}>
              {tr('Cancelar job', 'Cancel job')}
            </button>
          )}
        </div>
      )}
    </section>
  );
}

const KV = ({ k, v }: { k: string; v: string }) => (
  <div>
    <span class="t-cap">{k}</span>
    <span class="ellipsis">{v}</span>
  </div>
);

/** Says in words why a failed or cancelled job stopped, and what to do. */
function Explain({ j }: { j: Job }) {
  let title = '';
  let text = '';
  if (j.state === 'failed') {
    const final = /app answered 4\d\d/.test(j.last_error ?? '') && !/app answered 40[8]|429/.test(j.last_error ?? '');
    title = final
      ? tr('O app recusou o job e não haverá outra tentativa', 'The app refused the job and there will be no other attempt')
      : tr(`O job esgotou as ${j.max_attempts} tentativas`, `The job used up its ${j.max_attempts} attempts`);
    text = final
      ? tr('Uma resposta 4xx é final. Corrija a causa no app e tente de novo.', 'A 4xx answer is final. Fix the cause in the app and retry.')
      : tr('Veja o erro de cada tentativa abaixo. Depois de corrigir, tente de novo.', 'See the error of each attempt below. Once fixed, retry.');
  } else if (j.state === 'cancelled') {
    title = tr('O job foi cancelado', 'The job was cancelled');
    text = tr('Ele não roda mais. "Tentar de novo" dá a ele mais uma tentativa.', 'It no longer runs. "Retry" gives it one more attempt.');
  } else return null;
  return (
    <div class="banner tone-danger">
      <Icon name="circle-alert" />
      <div>
        <span class="t-body-m">{title}</span>
        <span class="t-cap" style={{ color: 'inherit' }}>
          {text}
        </span>
      </div>
    </div>
  );
}

// A step's line under its id: the result, or the sleep.
function stepText(s: Step): string {
  const at = new Date(s.completed_at).getTime();
  if (s.sleep)
    return at > Date.now()
      ? tr(`Dormindo até ${stamp(s.completed_at)} (${ago(s.completed_at)})`, `Sleeping until ${stamp(s.completed_at)} (${ago(s.completed_at)})`)
      : tr(`Dormiu até ${stamp(s.completed_at)}`, `Slept until ${stamp(s.completed_at)}`);
  const json = JSON.stringify(s.result);
  return `${stamp(s.completed_at)} · ${json.length > 80 ? json.slice(0, 79) + '…' : json}`;
}
