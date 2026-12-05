import { useSignal } from '@preact/signals';
import { api, canChange, usePoll, type Attempt, type Job, type Step, type Overview } from '../api.ts';
import { ago, duration, n, stamp } from '../format.ts';
import { param, setParams } from '../router.ts';
import { byProject } from '../state.ts';
import { Icon, OfflineBanner, Seg, Skel, StatePill } from '../ui.tsx';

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
          <span class="t-cap">Falhas finais ficam aqui até alguém tentar de novo. Mostra os 200 mais novos de cada estado.</span>
        </div>
      </div>
      <OfflineBanner />
      <div class="head" style={{ alignItems: 'center' }}>
        <Seg
          lg
          value={tab}
          onChange={(v) => setParams({ state: v || 'all', queue: null })}
          options={[
            ['', 'Todos', cnt(total)],
            ['pending', 'Na fila', cnt(c && c.pending + c.retrying)],
            ['running', 'Rodando', cnt(c?.running)],
            ['completed', 'Concluídos', cnt(c?.completed)],
            ['failed', 'Falharam', cnt(c?.failed)],
            ['cancelled', 'Cancelados', cnt(c?.cancelled)],
          ]}
        />
        <label class="chip">
          <span class="muted">Fila</span>
          <b>{queue || 'Todas'}</b>
          <Icon name="chevron-down" />
          <select aria-label="Fila" value={queue} onChange={(e) => setParams({ queue: e.currentTarget.value || null })}>
            <option value="">Todas</option>
            {queues.map((q) => (
              <option value={q}>{q}</option>
            ))}
          </select>
        </label>
      </div>
      <section class="card table">
        <div class="row thead">
          <span style={{ flex: 1 }}>Job</span>
          {tab === '' && <span style={{ width: '128px' }}>Estado</span>}
          <span style={{ width: '72px' }}>Tentativas</span>
          <span style={{ width: '320px' }}>Último erro</span>
          <span style={{ width: '80px' }} class="num">
            Quando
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
            <span class="t-body-s">Nada por aqui</span>
            <span class="t-cap">{tab === 'failed' ? 'Nenhuma falha final. Os retries estão dando conta.' : 'Nenhum job neste estado agora.'}</span>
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
                  {j.attempts - j.step_base} de {j.max_attempts}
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
    <section class="sheet" role="dialog" aria-label="Detalhe do job">
      <div class="sheet-head">
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
          <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
            <span class="t-body-s">{j?.queue ?? 'Job'}</span>
            {j && <StatePill job={j} />}
          </div>
          <span class="t-cap ellipsis">{id}</span>
        </div>
        <button class="icon-btn" aria-label="Fechar" onClick={close}>
          <Icon name="x" />
        </button>
      </div>
      <div class="sheet-body">
        {!j ? (
          d.value === undefined ? (
            <Skel w="100%" h={120} r={10} />
          ) : (
            <span class="t-cap">Nenhum job com esse id.</span>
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
              <span class="t-cap-s">Dados</span>
              <KV k="Fila" v={j.queue} />
              <KV k="Projeto" v={j.project_slug} />
              <KV k="Criado" v={stamp(j.created_at)} />
              {j.idempotency_key && <KV k="Chave de idempotência" v={j.idempotency_key} />}
              {j.dedup_key && <KV k="Chave de deduplicação" v={j.dedup_key} />}
              {j.concurrency_key && <KV k="Chave de concorrência" v={j.concurrency_key} />}
              <KV k={j.step_base ? 'Tentativas do passo atual' : 'Tentativas'} v={`${j.attempts - j.step_base} de ${j.max_attempts} · backoff a partir de ${duration(j.retry_delay_ms)}`} />
              <KV k="Timeout por tentativa" v={j.timeout_ms ? duration(j.timeout_ms) : 'padrão do runner'} />
              {j.worker && <KV k="Instância" v={j.worker} />}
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
                  <span class="t-cap-s">Passos</span>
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
              <span class="t-cap-s">{j.steps.length > 0 ? 'Chamadas ao app' : 'Tentativas'}</span>
              {j.history.length === 0 && <span class="t-cap">Ainda não rodou.</span>}
              {j.history
                .slice()
                .reverse()
                .map((a, i) => (
                  <div class="attempt">
                    <span class={`badge tone-${a.outcome !== 'failed' ? 'success' : i === 0 && j.state === 'failed' ? 'danger' : 'neutral'}`}>{a.attempt}</span>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
                      <span class="fg">{a.error ?? (a.outcome === 'step' ? `Passo ${a.step_id} registrado` : 'Concluída')}</span>
                      <span class="t-cap">
                        {stamp(a.started_at)} · levou {duration(new Date(a.finished_at).getTime() - new Date(a.started_at).getTime())} · {a.worker}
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
            Copiar id
          </button>
          {canChange.value && (j.state === 'failed' || j.state === 'cancelled') && (
            <button class="btn primary" disabled={busy.value} onClick={() => act('retry')}>
              <Icon name="history" />
              Tentar de novo
            </button>
          )}
          {canChange.value && (j.state === 'pending' || j.state === 'running') && (
            <button class="btn" disabled={busy.value} onClick={() => act('cancel')}>
              Cancelar job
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
    title = final ? 'O app recusou o job e não haverá outra tentativa' : `O job esgotou as ${j.max_attempts} tentativas`;
    text = final ? 'Uma resposta 4xx é final. Corrija a causa no app e tente de novo.' : 'Veja o erro de cada tentativa abaixo. Depois de corrigir, tente de novo.';
  } else if (j.state === 'cancelled') {
    title = 'O job foi cancelado';
    text = 'Ele não roda mais. "Tentar de novo" dá a ele mais uma tentativa.';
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
  if (s.sleep) return at > Date.now() ? `Dormindo até ${stamp(s.completed_at)} (${ago(s.completed_at)})` : `Dormiu até ${stamp(s.completed_at)}`;
  const json = JSON.stringify(s.result);
  return `${stamp(s.completed_at)} · ${json.length > 80 ? json.slice(0, 79) + '…' : json}`;
}
