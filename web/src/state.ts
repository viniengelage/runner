import { effect, signal } from '@preact/signals';

/** Project filter for the lists: a slug, or '' for all projects. */
export const project = signal(localStorage.getItem('runner.project') ?? '');
effect(() => localStorage.setItem('runner.project', project.value));

const prefersDark = matchMedia('(prefers-color-scheme: dark)').matches;
export const theme = signal<'light' | 'dark'>((localStorage.getItem('runner.theme') as 'light' | 'dark') ?? (prefersDark ? 'dark' : 'light'));
effect(() => {
  document.documentElement.dataset.theme = theme.value;
  localStorage.setItem('runner.theme', theme.value);
});

/** Keeps rows of the selected project only. */
export const byProject = <T extends { project_slug: string }>(rows: T[] | undefined) =>
  rows && project.value ? rows.filter((r) => r.project_slug === project.value) : rows;
