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
          <span class="t-cap">Cada app que usa o runner é um projeto, com a sua API key, o seu segredo de assinatura e a URL que recebe os jobs.</span>
        </div>
      </div>
      <OfflineBanner />
      <section class="card table">
        <div class="row thead" style={{ gap: '16px' }}>
          <span style={{ flex: 1 }}>Projeto</span>
          <span style={{ width: '420px' }}>Recebe os jobs em</span>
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
                <span style={{ width: '420px', display: 'flex', gap: '8px', alignItems: 'center' }} class="ellipsis">
                  {p.endpoint_url === 'simulate://' ? (
                    <>
                      <Pill tone="neutral">Simulado</Pill>
                      <span class="t-cap">simulate://, sem chamar nenhum app</span>
                    </>
                  ) : p.endpoint_url ? (
                    <span class="ellipsis" title={p.endpoint_url}>
                      {p.endpoint_url}
                    </span>
                  ) : (
                    <>
                      <Pill tone="warning">Sem endpoint</Pill>
                      <span class="t-cap">os jobs falham até configurar</span>
                    </>
                  )}
                </span>
                <span class="num" style={{ width: '96px' }}>{n(p.jobs)}</span>
                <span class="num t-cap" style={{ width: '96px' }}>{when(p.created_at)}</span>
              </div>
            ))}
          </div>
        )}
      </section>
      <section class="card" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
        <div style={{ display: 'flex', gap: '10px', alignItems: 'center' }}>
          <Icon name="lock" />
          <span class="t-body-s">Criar e configurar projetos é pelo terminal</span>
        </div>
        <span class="t-cap">A API key aparece uma única vez, na criação. Assim ela nunca passa pelo navegador.</span>
        <pre class="code">
          {'runner project create meu-app --endpoint https://meu-app.com/jobs\nrunner project endpoint meu-app https://meu-app.com/jobs\nrunner project secret meu-app'}
        </pre>
      </section>
    </div>
  );
}
