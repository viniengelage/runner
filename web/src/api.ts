import { computed, signal } from '@preact/signals';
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
  /** attempts when the last step was recorded: attempts - step_base is the current step's attempt. */
  step_base: number;
  retry_delay_ms: number;
  timeout_ms: number | null;
  last_error: string | null;
  worker: string | null;
  idempotency_key: string | null;
  schedule_id: string | null;
  concurrency_key: string | null;
  dedup_key: string | null;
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
  outcome: 'completed' | 'failed' | 'step';
  error: string | null;
  step_id: string | null;
}

export interface Step {
  id: string;
  result: unknown;
  completed_at: string;
  sleep: boolean;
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
  key_concurrency: number | null;
  rate_limit: number | null;
  rate_period_ms: number | null;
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
  payload: unknown;
  max_attempts: number | null;
  timeout_ms: number | null;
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
  role: 'viewer' | 'operator';
}

/** The signed-in user: undefined while checking, null when signed out. */
export const me = signal<User | null | undefined>(undefined);

/** Viewers see everything; only operators get the buttons that change things (the API refuses them too). */
export const canChange = computed(() => me.value?.role === 'operator');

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

/** Bumped by the server's event stream each time a job changes. */
export const pulse = signal(0);
/** Whether the event stream is open; without it, pages poll every `ms`. */
export const streaming = signal(false);

let events: EventSource | null = null;

/** Opens the event stream for a signed-in user (closed again on sign-out). */
export function streamEvents(on: boolean) {
  if (!on) {
    events?.close();
    events = null;
    streaming.value = false;
    return;
  }
  if (events) return;
  events = new EventSource('/api/events');
  events.onopen = () => {
    streaming.value = true;
    pulse.value++; // whatever changed while disconnected
  };
  events.addEventListener('changed', () => pulse.value++);
  // The browser reconnects by itself; meanwhile pages fall back to polling.
  events.onerror = () => (streaming.value = false);
}

/** While streaming, refetch at least this often anyway: "há 2 s" and rates move with the clock. */
const IDLE_REFRESH = 10_000;

/**
 * Fetches `path` now, then again after each change the server announces, at
 * most once every `ms`. Without the event stream it polls every `ms`. Hidden
 * tabs fetch nothing. Changing `path` restarts it.
 */
export function usePoll<T>(path: string | null, ms = 1000): Signal<T | undefined> {
  const data = useSignal<T | undefined>(undefined);
  useEffect(() => {
    if (!path) return;
    let stop = false;
    let inflight = false;
    let last = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const fetchNow = async () => {
      if (stop || inflight || document.hidden) return;
      inflight = true;
      last = Date.now();
      try {
        const v = await api<T>(path);
        if (!stop) data.value = v;
      } catch {}
      inflight = false;
    };
    // Coalesces bursts: many changes within `ms` cost one fetch.
    const soon = () => {
      if (timer !== undefined) return;
      timer = setTimeout(() => {
        timer = undefined;
        fetchNow();
      }, Math.max(0, last + ms - Date.now()));
    };

    fetchNow();
    const unsubscribe = pulse.subscribe(() => last && soon());
    const clock = setInterval(() => {
      if (!streaming.value || Date.now() - last >= IDLE_REFRESH) soon();
    }, ms);
    const onVisible = () => !document.hidden && soon();
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      stop = true;
      clearTimeout(timer);
      clearInterval(clock);
      unsubscribe();
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [path]);
  return data;
}
