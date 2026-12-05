import { render } from 'preact';
import { effect } from '@preact/signals';
import { api, me, streamEvents, type User } from './api.ts';
import { LoginPage } from './pages/login.tsx';
import { path } from './router.ts';
import { Shell } from './shell.tsx';
import { OverviewPage } from './pages/overview.tsx';
import { JobsPage } from './pages/jobs.tsx';
import { QueuesPage } from './pages/queues.tsx';
import { SchedulesPage } from './pages/schedules.tsx';
import { ProjectsPage } from './pages/projects.tsx';
import './state.ts';

const PAGES: Record<string, () => preact.JSX.Element> = {
  '/': OverviewPage,
  '/jobs': JobsPage,
  '/queues': QueuesPage,
  '/schedules': SchedulesPage,
  '/projects': ProjectsPage,
};

function App() {
  if (me.value === undefined) return null;
  if (me.value === null) return <LoginPage />;
  const Page = PAGES[path.value] ?? OverviewPage;
  return (
    <Shell>
      <Page />
    </Shell>
  );
}

// Until the API answers, nothing is drawn: no flash of the sign-in screen
// for someone who has a session.
async function boot() {
  try {
    me.value = await api<User>('/api/auth/me');
  } catch {
    if (me.value === undefined) setTimeout(boot, 2000);
  }
}
boot();
effect(() => streamEvents(!!me.value));

render(<App />, document.getElementById('app')!);
