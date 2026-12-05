import { render } from 'preact';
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
  const Page = PAGES[path.value] ?? OverviewPage;
  return (
    <Shell>
      <Page />
    </Shell>
  );
}

render(<App />, document.getElementById('app')!);
