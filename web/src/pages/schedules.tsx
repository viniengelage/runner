import { usePoll, type Schedule } from '../api.ts';
import { ago, n, when } from '../format.ts';
import { go } from '../router.ts';
import { byProject } from '../state.ts';
import { OfflineBanner, Skel, StatePill, cronText } from '../ui.tsx';

export function SchedulesPage() {
  const list = usePoll<Schedule[]>('/api/schedules', 2000);
  const rows = byProject(list.value);
  const next = rows?.[0];
  const sameTime = rows?.filter((s) => next && s.next_run_at === next.next_run_at).length ?? 0;
  const failed = rows?.filter((s) => s.last_state === 'failed') ?? [];

  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">Agendamentos</h1>
          <span class="t-cap">O app declara os agendamentos pelo SDK. Aqui você acompanha os disparos.</span>
        </div>
      </div>
      <OfflineBanner />
      {rows && rows.length > 0 && (
        <section class="card summary" aria-label="Resumo">
          <div>
            <span class="t-cap">Agendamentos</span>
            <span class="t-title">{n(rows.length)}</span>
            <span class="t-cap">{(() => { const k = new Set(rows.map((r) => r.project_slug)).size; return k === 1 ? 'em 1 projeto' : `em ${k} projetos`; })()}</span>
          </div>
          <div>
            <span class="t-cap">Próximo disparo</span>
            <span class="t-title">{when(next!.next_run_at)}</span>
            <span class="t-cap ellipsis">
              {next!.key}
              {sameTime > 1 ? ` e mais ${sameTime - 1}` : ''}, {ago(next!.next_run_at)}
            </span>
          </div>
          <div>
            <span class="t-cap">Último disparo falhou</span>
            <span class="t-title">{n(failed.length)}</span>
            <span class="t-cap ellipsis">{failed.length ? failed.map((f) => f.key).join(', ') : 'nenhum'}</span>
          </div>
        </section>
      )}
      <section class="card table">
        <div class="row thead" style={{ gap: '16px' }}>
          <span style={{ flex: 1 }}>Chave</span>
          <span style={{ width: '240px' }}>Quando roda</span>
          <span style={{ width: '150px' }}>Próximo</span>
          <span style={{ width: '190px' }}>Último</span>
        </div>
        {!rows ? (
          [0, 1, 2].map(() => (
            <div class="row">
              <div class="grow">
                <Skel w={140} />
                <Skel w={80} h={12} />
              </div>
              <Skel w={240} h={12} />
            </div>
          ))
        ) : rows.length === 0 ? (
          <div class="empty">
            <span class="t-body-s">Nenhum agendamento</span>
            <span class="t-cap">Crie pelo SDK: runner.schedule('relatorio:diario', {'{'} queue, cron, timezone {'}'}).</span>
          </div>
        ) : (
          <div class="rows">
            {rows.map((s) => (
              <div class="row" style={{ gap: '16px' }}>
                <div class="grow">
                  <span class="t-body-m fg ellipsis">{s.key}</span>
                  <span class="t-cap">
                    {s.queue} · {s.project_slug}
                  </span>
                </div>
                <div style={{ width: '240px', display: 'flex', flexDirection: 'column', gap: '2px' }}>
                  <span>{cronText(s.cron)}</span>
                  <span class="t-cap">
                    {s.cron} · {s.timezone}
                  </span>
                </div>
                <div style={{ width: '150px', display: 'flex', flexDirection: 'column', gap: '2px' }}>
                  <span class="fg">{when(s.next_run_at)}</span>
                  <span class="t-cap">{ago(s.next_run_at)}</span>
                </div>
                <div style={{ width: '190px', display: 'flex', gap: '8px', alignItems: 'center' }}>
                  {s.last_state && s.last_job_id ? (
                    <button style={{ display: 'flex', gap: '8px', alignItems: 'center' }} onClick={() => go('/jobs', { state: 'all', job: s.last_job_id })}>
                      <StatePill job={{ state: s.last_state, attempts: 1 }} />
                      <span class="t-cap">{when(s.last_at)}</span>
                    </button>
                  ) : (
                    <span class="t-cap subtle">Ainda não disparou</span>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
