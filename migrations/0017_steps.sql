-- Phase 12: durable steps. A job may finish an invocation by recording one
-- step instead of completing; the runner stores the step and calls the app
-- again with every completed step, so finished work is never redone
-- (docs/decisions/011-passos-duraveis.md).

CREATE TABLE job_steps (
    job_id       uuid NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    step_id      text NOT NULL CHECK (length(step_id) BETWEEN 1 AND 255),
    -- NULL for a sleep: the step has no value, only a time.
    result       jsonb,
    -- When the step counts as done: now for step.run, the wake-up time for
    -- a sleep. Requests only carry steps whose time has come.
    completed_at timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (job_id, step_id)
);

-- Attempts count per step: a step that fails three times should not inherit
-- the attempts of the steps before it. attempts keeps growing (it is the
-- fencing token); step_base is its value when the last step was recorded, so
-- the current step's attempt is attempts - step_base.
ALTER TABLE jobs ADD COLUMN step_base integer NOT NULL DEFAULT 0;

-- An invocation that recorded a step is neither completed nor failed.
ALTER TABLE job_attempts DROP CONSTRAINT job_attempts_outcome_check;
ALTER TABLE job_attempts ADD CONSTRAINT job_attempts_outcome_check CHECK (outcome IN ('completed', 'failed', 'step'));
ALTER TABLE job_attempts ADD COLUMN step_id text;
