-- Phase 6: recurring jobs (cron) and delayed jobs.
--
-- A schedule is declarative: the client PUTs "this key runs on this cron with
-- this payload" and the runner keeps next_run_at. Every runner instance runs
-- the scheduler; a row lock (FOR UPDATE SKIP LOCKED) on the due schedule, in
-- the same transaction that enqueues the job and moves next_run_at, makes sure
-- each due time fires once (docs/decisions/008-agendamento.md).
CREATE TABLE schedules (
    id             uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    key            text NOT NULL,
    queue          text NOT NULL,
    cron           text NOT NULL,
    timezone       text NOT NULL DEFAULT 'UTC',
    payload        jsonb NOT NULL DEFAULT '{}',
    max_attempts   integer CHECK (max_attempts BETWEEN 1 AND 100),
    retry_delay_ms integer CHECK (retry_delay_ms BETWEEN 0 AND 3600000),
    timeout_ms     integer CHECK (timeout_ms BETWEEN 100 AND 900000),
    next_run_at    timestamptz NOT NULL,
    last_run_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, key)
);

-- The scheduler's question every second: what is due?
CREATE INDEX schedules_due_idx ON schedules (next_run_at);

-- Which schedule created a job, for tracing. A deleted schedule keeps its jobs.
ALTER TABLE jobs ADD COLUMN schedule_id uuid REFERENCES schedules (id) ON DELETE SET NULL;
