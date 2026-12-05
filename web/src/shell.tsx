import type { ComponentChildren } from 'preact';
import { useSignal } from '@preact/signals';
import { usePoll, type Overview, type Project } from './api.ts';
import { go, path } from './router.ts';
import { project, theme } from './state.ts';
import { Icon, LivePill, Pill } from './ui.tsx';
import type { IconName } from './icons.ts';

const NAV: [string, IconName, string][] = [
  ['/', 'house', 'Visão geral'],
  ['/jobs', 'list', 'Jobs'],
  ['/queues', 'layout-grid', 'Filas'],
  ['/schedules', 'calendar-check', 'Agendamentos'],
  ['/projects', 'folder', 'Projetos'],
];

export function Shell({ children }: { children: ComponentChildren }) {
  const projects = usePoll<Project[]>('/api/projects', 10_000);
  const ov = usePoll<{ overview: Overview }>('/api/overview', 5_000);
  const failed = ov.value?.overview.counts.failed ?? 0;
  const instances = Math.max(1, ov.value?.overview.workers.length ?? 1);
  const q = useSignal('');

  return (
    <div class="app">
      <nav class="nav" aria-label="Principal">
        <div class="nav-top">
          <a class="brand" href="#/">
            <span class="mark">
              <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M1 1l6 6-6 6M7.5 1l6 6-6 6" />
              </svg>
            </span>
            <span class="t-logo">Runner</span>
          </a>
          <label class="select">
            <Icon name="folder" />
            <span style={{ flex: 1 }} class="ellipsis">
              {project.value || 'Todos os projetos'}
            </span>
            <Icon name="chevrons-up-down" />
            <select aria-label="Projeto" value={project.value} onChange={(e) => (project.value = e.currentTarget.value)}>
              <option value="">Todos os projetos</option>
              {projects.value?.map((p) => (
                <option value={p.slug}>{p.slug}</option>
              ))}
            </select>
          </label>
          <div class="nav-items">
            {NAV.map(([to, icon, label]) => (
              <a href={`#${to}`} class={`nav-item${path.value === to ? ' on' : ''}`} aria-current={path.value === to ? 'page' : undefined}>
                <Icon name={icon} size={20} />
                <span>{label}</span>
                {to === '/jobs' && failed > 0 && <Pill tone="danger">{failed}</Pill>}
              </a>
            ))}
          </div>
        </div>
        <div class="nav-foot">
          <span class="dot-tile tone-success">
            <i class="dot" />
          </span>
          <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '2px' }}>
            <span class="t-body-s">{instances === 1 ? '1 instância ativa' : `${instances} instâncias ativas`}</span>
            <span class="t-cap">Postgres · schema runner</span>
          </div>
          <button class="icon-btn" aria-label="Trocar tema" onClick={() => (theme.value = theme.value === 'dark' ? 'light' : 'dark')}>
            <Icon name={theme.value === 'dark' ? 'sun' : 'moon'} />
          </button>
        </div>
      </nav>
      <main class="main">
        <div class="top">
          <form
            class="search"
            role="search"
            onSubmit={(e) => {
              e.preventDefault();
              const id = q.value.trim();
              if (id) go('/jobs', { job: id });
            }}
          >
            <Icon name="magnifier" />
            <input placeholder="Buscar job pelo id" value={q.value} onInput={(e) => (q.value = e.currentTarget.value)} aria-label="Buscar job pelo id" />
            <span class="kbd">↵</span>
          </form>
          <LivePill />
        </div>
        {children}
      </main>
    </div>
  );
}
