import { computed, signal } from '@preact/signals';

// Hash routes (#/jobs?state=failed&job=…): no server routes to configure, and
// the Go file server keeps serving one index.html.
const read = () => {
  const [path, query = ''] = location.hash.slice(1).split('?');
  return { path: path || '/', params: new URLSearchParams(query) };
};

export const route = signal(read());
addEventListener('hashchange', () => (route.value = read()));

export const path = computed(() => route.value.path);
export const param = (k: string) => route.value.params.get(k);

export function go(to: string, params: Record<string, string | null | undefined> = {}) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v) q.set(k, v);
  const s = q.toString();
  location.hash = to + (s ? `?${s}` : '');
}

/** Changes some params of the current route, keeping the others. */
export function setParams(params: Record<string, string | null | undefined>) {
  const cur = Object.fromEntries(route.value.params);
  go(route.value.path, { ...cur, ...params });
}
