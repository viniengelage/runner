import { usePoll, type Job, type Schedule } from '../api.ts';
import { ago, duration, n, when } from '../format.ts';
import { go, param, setParams } from '../router.ts';
import { byProject } from '../state.ts';
import { Icon, OfflineBanner, Skel, StatePill, cronText } from '../ui.tsx';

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
              <div class="row click" style={{ gap: '16px' }} onClick={() => setParams({ schedule: s.id })}>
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
                    <button
                      style={{ display: 'flex', gap: '8px', alignItems: 'center' }}
                      onClick={(e) => {
                        e.stopPropagation();
                        go('/jobs', { state: 'all', job: s.last_job_id });
                      }}
                    >
                      <StatePill job={{ state: s.last_state }} />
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
      <ScheduleSheet />
    </div>
  );
}

interface ScheduleDetail {
  schedule: Schedule;
  upcoming: string[];
  jobs: Job[];
}

function ScheduleSheet() {
  const id = param('schedule');
  const d = usePoll<ScheduleDetail>(id ? `/api/schedules/${encodeURIComponent(id)}` : null, 5000);
  if (!id) return null;
  const v = d.value?.schedule.id === id ? d.value : undefined;
  const s = v?.schedule;
  const close = () => setParams({ schedule: null });

  return (
    <section class="sheet" role="dialog" aria-label="Detalhe do agendamento">
      <div class="sheet-head">
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
          <span class="t-body-s ellipsis">{s?.key ?? 'Agendamento'}</span>
          <span class="t-cap ellipsis">{s ? `Agendamento · ${s.queue} · ${s.project_slug}` : id}</span>
        </div>
        <button class="icon-btn" aria-label="Fechar" onClick={close}>
          <Icon name="x" />
        </button>
      </div>
      <div class="sheet-body">
        {!v || !s ? (
          d.value === undefined ? <Skel w="100%" h={120} r={10} /> : <span class="t-cap">Nenhum agendamento com esse id.</span>
        ) : (
          <>
            <div class="now">
              <div>
                <span class="t-cap">Quando roda</span>
                <span class="t-body-s">{cronText(s.cron)}</span>
                <span class="t-cap">
                  {s.cron} · {s.timezone}
                </span>
              </div>
              <div>
                <span class="t-cap">Cada disparo</span>
                <span class="t-body-s">até {s.max_attempts ?? 3} tentativas</span>
                <span class="t-cap">{s.timeout_ms ? `timeout de ${duration(s.timeout_ms)}` : 'timeout padrão do runner'}</span>
              </div>
            </div>
            <div class="list">
              <span class="t-cap-s">Próximos disparos</span>
              {v.upcoming.map((t) => (
                <div class="list-row">
                  <span class="fg" style={{ flex: 1 }}>
                    {when(t)}
                  </span>
                  <span class="t-cap">{ago(t)}</span>
                </div>
              ))}
            </div>
            <div class="list">
              <span class="t-cap-s">Últimos disparos</span>
              {v.jobs.length === 0 && <span class="t-cap">Ainda não disparou.</span>}
              {v.jobs.map((j) => (
                <div class="list-row click" onClick={() => go('/jobs', { state: 'all', job: j.id })}>
                  <span style={{ width: '96px' }}>
                    <StatePill job={j} />
                  </span>
                  <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px', minWidth: '0px' }}>
                    <span class="fg">{when(j.created_at)}</span>
                    <span class="t-cap ellipsis">{fireDetail(j)}</span>
                  </div>
                  <span class="link t-cap">Abrir job</span>
                </div>
              ))}
            </div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <span class="t-cap-s">Payload de cada disparo</span>
              <pre class="code">{JSON.stringify(s.payload, null, 2)}</pre>
            </div>
            <div class="banner tone-info">
              <Icon name="info" />
              <span class="t-cap" style={{ color: 'inherit' }}>
                O app declara este agendamento pelo SDK (runner.schedule). Para mudar o horário ou o payload, mude no app: a próxima sincronização vale.
              </span>
            </div>
          </>
        )}
      </div>
    </section>
  );
}

function fireDetail(j: Job): string {
  const n = j.attempts - j.step_base;
  const tries = n === 1 ? '1 tentativa' : `${n} de ${j.max_attempts} tentativas`;
  if (j.state === 'failed' && j.last_error) return `${tries} · ${j.last_error}`;
  if (j.started_at && j.finished_at) return `${tries} · ${duration(new Date(j.finished_at).getTime() - new Date(j.started_at).getTime())}`;
  if (j.state === 'pending' && j.attempts === 0) return 'esperando a vez';
  return tries;
}
