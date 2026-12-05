import type { ComponentChildren } from 'preact';
import { useSignal } from '@preact/signals';
import { api, me, usePoll, type Overview, type Project } from './api.ts';
import { go, path } from './router.ts';
import { project, theme } from './state.ts';
import { BrandMark, Icon, LivePill, Pill } from './ui.tsx';
import type { IconName } from './icons.ts';
import { lang, tr } from './i18n.ts';

const NAV = (): [string, IconName, string][] => [
  ['/', 'house', tr('Visão geral', 'Overview')],
  ['/jobs', 'list', 'Jobs'],
  ['/queues', 'layout-grid', tr('Filas', 'Queues')],
  ['/schedules', 'calendar-check', tr('Agendamentos', 'Schedules')],
  ['/projects', 'folder', tr('Projetos', 'Projects')],
];

export function Shell({ children }: { children: ComponentChildren }) {
  const projects = usePoll<Project[]>('/api/projects', 10_000);
  const ov = usePoll<{ overview: Overview; self: { schema: string } }>('/api/overview', 5_000);
  const failed = ov.value?.overview.counts.failed ?? 0;
  const instances = Math.max(1, ov.value?.overview.workers.length ?? 1);
  const q = useSignal('');

  return (
    <div class="app">
      <nav class="nav" aria-label={tr('Principal', 'Main')}>
        <div class="nav-top">
          <a class="brand" href="#/">
            <BrandMark />
            <span class="t-logo">Runner</span>
          </a>
          <label class="select">
            <Icon name="folder" />
            <span style={{ flex: 1 }} class="ellipsis">
              {project.value || tr('Todos os projetos', 'All projects')}
            </span>
            <Icon name="chevrons-up-down" />
            <select aria-label={tr('Projeto', 'Project')} value={project.value} onChange={(e) => (project.value = e.currentTarget.value)}>
              <option value="">{tr('Todos os projetos', 'All projects')}</option>
              {projects.value?.map((p) => (
                <option value={p.slug}>{p.slug}</option>
              ))}
            </select>
          </label>
          <div class="nav-items">
            {NAV().map(([to, icon, label]) => (
              <a href={`#${to}`} class={`nav-item${path.value === to ? ' on' : ''}`} aria-current={path.value === to ? 'page' : undefined}>
                <Icon name={icon} size={20} />
                <span>{label}</span>
                {to === '/jobs' && failed > 0 && <Pill tone="danger">{failed}</Pill>}
              </a>
            ))}
          </div>
        </div>
        <div class="nav-foot">
          <div class="nav-row">
            <span class="dot-tile tone-success">
              <i class="dot" />
            </span>
            <div class="nav-text">
              <span class="t-body-s">{instances === 1 ? tr('1 instância ativa', '1 active instance') : tr(`${instances} instâncias ativas`, `${instances} active instances`)}</span>
              <span class="t-cap">Postgres · schema {ov.value?.self.schema ?? '…'}</span>
            </div>
            <button
              class="icon-btn lang-btn"
              aria-label={tr('Mudar para inglês', 'Switch to Portuguese')}
              title={tr('Mudar para inglês', 'Switch to Portuguese')}
              onClick={() => (lang.value = lang.value === 'pt' ? 'en' : 'pt')}
            >
              {lang.value === 'pt' ? 'EN' : 'PT'}
            </button>
            <button class="icon-btn" aria-label={tr('Trocar tema', 'Toggle theme')} title={tr('Trocar tema', 'Toggle theme')} onClick={() => (theme.value = theme.value === 'dark' ? 'light' : 'dark')}>
              <Icon name={theme.value === 'dark' ? 'sun' : 'moon'} />
            </button>
          </div>
          <hr />
          {me.value && (
            <div class="nav-row">
              <span class="dot-tile tone-neutral t-cap-s">{initials(me.value.name)}</span>
              <div class="nav-text">
                <span class="fg ellipsis" style={{ fontWeight: 500 }}>
                  {me.value.name}
                </span>
                <span class="t-cap ellipsis" title={me.value.email}>
                  {me.value.role === 'viewer' ? `${tr('Só leitura', 'Read only')} · ${me.value.email}` : me.value.email}
                </span>
              </div>
              <button class="icon-btn" aria-label={tr('Sair', 'Sign out')} title={tr('Sair', 'Sign out')} onClick={signOut}>
                <Icon name="log-out" />
              </button>
            </div>
          )}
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
            <input
              placeholder={tr('Buscar job pelo id', 'Find a job by id')}
              value={q.value}
              onInput={(e) => (q.value = e.currentTarget.value)}
              aria-label={tr('Buscar job pelo id', 'Find a job by id')}
            />
            <span class="kbd">↵</span>
          </form>
          <LivePill />
        </div>
        {children}
      </main>
    </div>
  );
}

function initials(name: string) {
  const parts = name.trim().split(/\s+/);
  return ((parts[0]?.[0] ?? '') + (parts.length > 1 ? (parts.at(-1)?.[0] ?? '') : '')).toUpperCase();
}

async function signOut() {
  try {
    await api('/api/auth/logout', { method: 'POST' });
  } finally {
    me.value = null;
  }
}
