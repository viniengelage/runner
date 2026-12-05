import { signal } from '@preact/signals';
import { useEffect } from 'preact/hooks';
import { useSignal, type Signal } from '@preact/signals';

export type State = 'pending' | 'running' | 'completed' | 'failed' | 'cancelled';

export interface Job {
  id: string;
  project_id: string;
  project_slug: string;
  queue: string;
  payload: unknown;
  state: State;
  attempts: number;
  max_attempts: number;
  retry_delay_ms: number;
  timeout_ms: number | null;
  last_error: string | null;
  worker: string | null;
  idempotency_key: string | null;
  schedule_id: string | null;
  run_at: string;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
}

export interface Attempt {
  attempt: number;
  worker: string;
  started_at: string;
  finished_at: string;
  outcome: 'completed' | 'failed';
  error: string | null;
}

export interface Overview {
  now: string;
  counts: Record<State | 'retrying', number>;
  window: { seconds: number; completed: number; failed: number; first_try: number };
  throughput: { at: string; completed: number; failed: number }[];
  workers: { worker: string; running: number; finished_last_minute: number; last_seen: string }[];
}

export interface QueueStat {
  project_id: string;
  project_slug: string;
  name: string;
  running: number;
  pending: number;
  retrying: number;
  failed_last_hour: number;
  concurrency: number | null;
}

export interface Schedule {
  id: string;
  key: string;
  queue: string;
  cron: string;
  timezone: string;
  next_run_at: string;
  project_slug: string;
  last_state: State | null;
  last_job_id: string | null;
  last_at: string | null;
}

export interface Project {
  id: string;
  slug: string;
  name: string;
  endpoint_url: string | null;
  created_at: string;
  jobs: number;
}

export interface User {
  id: string;
  email: string;
  name: string;
}

/** The signed-in user: undefined while checking, null when signed out. */
export const me = signal<User | null | undefined>(undefined);

/** When the API last answered, and whether the latest call failed. Drives the live pill. */
export const conn = signal<{ lastOk: Date | null; failing: boolean }>({ lastOk: null, failing: false });

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, { ...init, headers: { 'content-type': 'application/json', ...init?.headers } });
  } catch (e) {
    conn.value = { ...conn.value, failing: true };
    throw e;
  }
  conn.value = { lastOk: new Date(), failing: false };
  const body = res.status === 204 ? null : await res.json();
  // Any 401 means the session is gone (expired, signed out elsewhere, password
  // reset): back to the sign-in screen. The login call's own 401 is a wrong password.
  if (res.status === 401 && path !== '/api/auth/login') me.value = null;
  if (!res.ok) throw new ApiError(res.status, body?.error?.message ?? res.statusText);
  return body as T;
}

/** Fetches `path` now and every `ms` while the tab is visible. Changing `path` restarts it. */
export function usePoll<T>(path: string | null, ms = 1000): Signal<T | undefined> {
  const data = useSignal<T | undefined>(undefined);
  useEffect(() => {
    if (!path) return;
    let stop = false;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      if (!document.hidden) {
        try {
          const v = await api<T>(path);
          if (!stop) data.value = v;
        } catch {}
      }
      if (!stop) timer = setTimeout(tick, ms);
    };
    tick();
    return () => {
      stop = true;
      clearTimeout(timer);
    };
  }, [path]);
  return data;
}
