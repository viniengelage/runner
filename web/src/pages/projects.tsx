import { usePoll, type Project } from '../api.ts';
import { n, when } from '../format.ts';
import { Icon, OfflineBanner, Pill, Skel } from '../ui.tsx';

export function ProjectsPage() {
  const list = usePoll<Project[]>('/api/projects', 5000);
  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">Projetos</h1>
          <span class="t-cap">Cada projeto tem a sua API key, o seu segredo de assinatura e a URL que recebe os jobs.</span>
        </div>
      </div>
      <OfflineBanner />
      <section class="card table">
        <div class="row thead" style={{ gap: '16px' }}>
          <span style={{ flex: 1 }}>Projeto</span>
          <span style={{ width: '380px' }}>Recebe os jobs em</span>
          <span style={{ width: '96px' }} class="num">Jobs</span>
          <span style={{ width: '96px' }} class="num">Criado</span>
        </div>
        {!list.value ? (
          <div class="row">
            <Skel w={200} />
          </div>
        ) : list.value.length === 0 ? (
          <div class="empty">
            <span class="t-body-s">Nenhum projeto</span>
            <span class="t-cap">Crie o primeiro pelo terminal: runner project create meu-app --endpoint https://meu-app.com/jobs</span>
          </div>
        ) : (
          <div class="rows">
            {list.value.map((p) => (
              <div class="row" style={{ gap: '16px' }}>
                <div class="grow">
                  <span class="t-body-m fg">{p.slug}</span>
                  <span class="t-cap">{p.name}</span>
                </div>
                <span style={{ width: '380px' }} class="ellipsis">
                  {p.endpoint_url ? p.endpoint_url : <Pill tone="warning">Sem endpoint: os jobs falham</Pill>}
                </span>
                <span class="num" style={{ width: '96px' }}>{n(p.jobs)}</span>
                <span class="num t-cap" style={{ width: '96px' }}>{when(p.created_at)}</span>
              </div>
            ))}
          </div>
        )}
      </section>
      <div class="note t-cap">
        <Icon name="lock" />A API key aparece uma única vez, quando o projeto é criado pelo terminal (runner project create). O segredo de assinatura: runner project secret &lt;slug&gt;.
      </div>
    </div>
  );
}
