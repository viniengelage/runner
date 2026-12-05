import { useSignal } from '@preact/signals';
import { api, canChange, usePoll, type QueueStat } from '../api.ts';
import { n, rateLabel } from '../format.ts';
import { byProject } from '../state.ts';
import { Icon, OfflineBanner, Pill, Skel } from '../ui.tsx';

export function QueuesPage() {
  const queues = usePoll<QueueStat[]>('/api/queues');
  const editing = useSignal<QueueStat | null>(null);
  const rows = byProject(queues.value);

  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">Filas</h1>
          <span class="t-cap">Uma fila aparece com o primeiro job. O limite vale para todas as instâncias somadas.</span>
        </div>
      </div>
      <OfflineBanner />
      <section class="card table">
        <div class="row thead" style={{ gap: '16px' }}>
          <span style={{ flex: 1 }}>Fila</span>
          <span style={{ width: '200px' }}>Rodando agora</span>
          <span style={{ width: '72px' }} class="num">Na fila</span>
          <span style={{ width: '72px' }} class="num">Em retry</span>
          <span style={{ width: '80px' }} class="num">Falhas 1 h</span>
          <span style={{ width: '120px' }}>Limite</span>
          <span style={{ width: '56px' }} />
        </div>
        {!rows ? (
          [0, 1, 2].map(() => (
            <div class="row">
              <div class="grow">
                <Skel w={140} />
                <Skel w={60} h={12} />
              </div>
              <Skel w={200} h={12} />
            </div>
          ))
        ) : rows.length === 0 ? (
          <div class="empty">
            <span class="t-body-s">Nenhuma fila ainda</span>
            <span class="t-cap">Uma fila aparece quando o app enfileira o primeiro job nela.</span>
          </div>
        ) : (
          <div class="rows">
            {rows.map((q) => {
              const full = q.concurrency !== null && q.running >= q.concurrency;
              return (
                <div class="row" style={{ gap: '16px' }}>
                  <div class="grow">
                    <span class="t-body-m fg">{q.name}</span>
                    <span class="t-cap">{q.project_slug}</span>
                  </div>
                  <div style={{ width: '200px', display: 'flex', flexDirection: 'column', gap: '6px' }}>
                    <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                      <span class="fg">{q.concurrency === null ? n(q.running) : `${q.running} de ${q.concurrency}`}</span>
                      {full && <Pill tone="warning">No limite</Pill>}
                    </div>
                    {q.concurrency !== null && (
                      <div class="meter">
                        <i class={full ? 'full' : ''} style={{ width: `${Math.min(100, (q.running / q.concurrency) * 100)}%` }} />
                      </div>
                    )}
                  </div>
                  <span class="num" style={{ width: '72px' }}>{n(q.pending)}</span>
                  <span class={`num ${q.retrying ? '' : 'subtle'}`} style={{ width: '72px' }}>{n(q.retrying)}</span>
                  <span class={`num ${q.failed_last_hour ? 'danger' : 'subtle'}`} style={{ width: '80px' }}>{n(q.failed_last_hour)}</span>
                  <div style={{ width: '120px', display: 'flex', flexDirection: 'column', gap: '2px' }}>
                    <span class={q.concurrency === null ? 'muted' : ''}>
                      {q.concurrency === null ? 'Sem limite' : `Até ${q.concurrency}`}
                    </span>
                    {q.key_concurrency !== null && <span class="t-cap">{q.key_concurrency} por chave</span>}
                    {q.rate_limit !== null && <span class="t-cap">{rateLabel(q.rate_limit, q.rate_period_ms!)}</span>}
                  </div>
                  <span style={{ width: '56px', textAlign: 'right' }}>
                    {canChange.value && (
                      <button class="link" onClick={() => (editing.value = q)}>
                        Alterar
                      </button>
                    )}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </section>
      <div class="note t-cap">
        <Icon name="info" />O app também define limites pelo SDK (runner.configureQueue). Limite por chave e ritmo vêm só de lá. A última alteração vale, venha de onde vier.
      </div>
      {editing.value && <LimitSheet q={editing.value} onClose={() => (editing.value = null)} />}
    </div>
  );
}

function LimitSheet({ q, onClose }: { q: QueueStat; onClose: () => void }) {
  const limited = useSignal(q.concurrency !== null);
  const value = useSignal(String(q.concurrency ?? Math.max(1, q.running)));
  const error = useSignal('');
  const busy = useSignal(false);

  const save = async () => {
    const v = Number(value.value);
    if (limited.value && (!Number.isInteger(v) || v < 1 || v > 10000)) {
      error.value = 'Use um número inteiro de 1 a 10.000.';
      return;
    }
    busy.value = true;
    try {
      await api(`/api/projects/${q.project_id}/queues/${encodeURIComponent(q.name)}`, {
        method: 'PUT',
        body: JSON.stringify({ concurrency: limited.value ? v : null }),
      });
      onClose();
    } catch (e) {
      error.value = (e as Error).message;
      busy.value = false;
    }
  };

  return (
    <section class="sheet" role="dialog" aria-label="Limite de concorrência">
      <div class="sheet-head">
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px' }}>
          <span class="t-body-s">Limite de concorrência</span>
          <span class="t-cap">
            {q.name} · {q.project_slug}
          </span>
        </div>
        <button class="icon-btn" aria-label="Fechar" onClick={onClose}>
          <Icon name="x" />
        </button>
      </div>
      <div class="sheet-body">
        <span style={{ color: 'var(--fg-body)' }}>
          Quantos jobs desta fila podem rodar ao mesmo tempo, somando todas as instâncias. Os que passarem do limite esperam na fila.
        </span>
        <div class="now">
          <div>
            <span class="t-cap">Rodando agora</span>
            <span class="t-body-s">{q.concurrency === null ? n(q.running) : `${q.running} de ${q.concurrency}`}</span>
          </div>
          <div>
            <span class="t-cap">Na fila</span>
            <span class="t-body-s">{n(q.pending)}</span>
          </div>
          <div>
            <span class="t-cap">Falhas na última hora</span>
            <span class={`t-body-s${q.failed_last_hour ? ' danger' : ''}`}>{n(q.failed_last_hour)}</span>
          </div>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
          <span class="t-cap-s">Limite</span>
          <label class={`radio${!limited.value ? ' on' : ''}`}>
            <input type="radio" name="limit" checked={!limited.value} onChange={() => (limited.value = false)} />
            <span>Sem limite</span>
          </label>
          <label class={`radio${limited.value ? ' on' : ''}`}>
            <input type="radio" name="limit" checked={limited.value} onChange={() => (limited.value = true)} />
            <span style={{ flex: 1 }}>No máximo</span>
            <input
              class="field"
              style={{ width: '88px' }}
              type="number"
              min={1}
              max={10000}
              value={value.value}
              onFocus={() => (limited.value = true)}
              onInput={(e) => {
                value.value = e.currentTarget.value;
                error.value = '';
              }}
              aria-label="Limite"
            />
            <span>ao mesmo tempo</span>
          </label>
          {error.value && <span class="t-cap danger">{error.value}</span>}
          {(q.key_concurrency !== null || q.rate_limit !== null) && (
            <span class="t-cap">
              Também valem, definidos pelo app:{' '}
              {[q.key_concurrency !== null && `${q.key_concurrency} por chave`, q.rate_limit !== null && rateLabel(q.rate_limit, q.rate_period_ms!)]
                .filter(Boolean)
                .join(' · ')}
              .
            </span>
          )}
        </div>
        <div class="banner tone-info" style={{ alignItems: 'flex-start' }}>
          <Icon name="info" />
          <div>
            {effect(q, limited.value ? Number(value.value) : null) && <span class="t-body-m">{effect(q, limited.value ? Number(value.value) : null)}</span>}
            <span class="t-cap" style={{ color: 'inherit' }}>
              Diminuir o limite não interrompe o que já está rodando: os novos esperam até sobrar vaga.
            </span>
          </div>
        </div>
      </div>
      <div class="sheet-foot">
        <button class="btn" onClick={onClose}>
          Cancelar
        </button>
        <button class="btn primary" disabled={busy.value} onClick={save}>
          Salvar limite
        </button>
      </div>
    </section>
  );
}

/** What saving `limit` does right away, in words; null when nothing changes. */
function effect(q: QueueStat, limit: number | null): string | null {
  if (limit !== null && (!Number.isInteger(limit) || limit < 1)) return null;
  const start = limit === null ? q.pending : Math.min(q.pending, Math.max(0, limit - q.running));
  const was = q.concurrency === null ? q.pending : Math.max(0, Math.min(q.pending, q.concurrency - q.running));
  if (limit !== null && limit < q.running) {
    const k = q.running - limit;
    return `Com ${limit}, nenhum job novo começa até ${k === 1 ? '1 terminar' : `${k} terminarem`}`;
  }
  if (start > was) {
    const k = start - was;
    // Without a limit, how many start depends on free worker slots, not on the queue.
    if (limit === null) return `Sem limite, ${k === 1 ? 'o job que espera pode' : `os ${k} jobs que esperam podem`} começar assim que houver instância livre`;
    return `Com ${limit}, mais ${k === 1 ? '1 job começa' : `${k} jobs começam`} assim que você salvar`;
  }
  return null;
}

