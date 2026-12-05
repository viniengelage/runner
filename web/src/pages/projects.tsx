import { usePoll, type Project } from '../api.ts';
import { n, when } from '../format.ts';
import { Icon, OfflineBanner, Pill, Skel } from '../ui.tsx';
import { tr } from '../i18n.ts';

export function ProjectsPage() {
  const list = usePoll<Project[]>('/api/projects', 5000);
  return (
    <div class="content">
      <div class="head">
        <div class="hgroup">
          <h1 class="t-title">{tr('Projetos', 'Projects')}</h1>
          <span class="t-cap">
            {tr(
              'Cada app que usa o runner é um projeto, com a sua API key, o seu segredo de assinatura e a URL que recebe os jobs.',
              'Each app that uses the runner is a project, with its own API key, signing secret and the URL that receives the jobs.',
            )}
          </span>
        </div>
      </div>
      <OfflineBanner />
      <section class="card table">
        <div class="row thead" style={{ gap: '16px' }}>
          <span style={{ flex: 1 }}>{tr('Projeto', 'Project')}</span>
          <span style={{ width: '420px' }}>{tr('Recebe os jobs em', 'Receives jobs at')}</span>
          <span style={{ width: '96px' }} class="num">Jobs</span>
          <span style={{ width: '96px' }} class="num">
            {tr('Criado', 'Created')}
          </span>
        </div>
        {!list.value ? (
          <div class="row">
            <Skel w={200} />
          </div>
        ) : list.value.length === 0 ? (
          <div class="empty">
            <span class="t-body-s">{tr('Nenhum projeto', 'No projects')}</span>
            <span class="t-cap">{tr('Crie o primeiro pelo terminal:', 'Create the first one from the terminal:')} runner project create my-app --endpoint https://my-app.com/jobs</span>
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
                      <Pill tone="neutral">{tr('Simulado', 'Simulated')}</Pill>
                      <span class="t-cap">{tr('simulate://, sem chamar nenhum app', 'simulate://, calls no app')}</span>
                    </>
                  ) : p.endpoint_url ? (
                    <span class="ellipsis" title={p.endpoint_url}>
                      {p.endpoint_url}
                    </span>
                  ) : (
                    <>
                      <Pill tone="warning">{tr('Sem endpoint', 'No endpoint')}</Pill>
                      <span class="t-cap">{tr('os jobs falham até configurar', 'jobs fail until it is set')}</span>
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
          <span class="t-body-s">{tr('Criar e configurar projetos é pelo terminal', 'Projects are created and configured from the terminal')}</span>
        </div>
        <span class="t-cap">
          {tr('A API key aparece uma única vez, na criação. Assim ela nunca passa pelo navegador.', 'The API key is shown once, at creation, so it never goes through a browser.')}
        </span>
        <pre class="code">
          {'runner project create meu-app --endpoint https://meu-app.com/jobs\nrunner project endpoint meu-app https://meu-app.com/jobs\nrunner project secret meu-app'}
        </pre>
      </section>
    </div>
  );
}
