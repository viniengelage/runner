-- Phase 3: retries with backoff, cancellation and a history of attempts.

-- 'failed' is now final: the job ran out of attempts or failed in a way that a
-- retry would not fix. A job waiting for its next attempt is just 'pending'
-- with run_at in the future, so the claim query does not change.
ALTER TABLE jobs DROP CONSTRAINT jobs_state_check;
ALTER TABLE jobs ADD CONSTRAINT jobs_state_check
    CHECK (state IN ('pending', 'running', 'completed', 'failed', 'cancelled'));

ALTER TABLE jobs
    -- Total attempts, the first one included (pg-boss retryLimit + 1).
    ADD COLUMN max_attempts   integer NOT NULL DEFAULT 3 CHECK (max_attempts BETWEEN 1 AND 100),
    -- Base of the exponential backoff: roughly 1x, 2x, 4x... this, with jitter.
    ADD COLUMN retry_delay_ms integer NOT NULL DEFAULT 1000 CHECK (retry_delay_ms BETWEEN 0 AND 3600000),
    -- Per-attempt dispatch timeout. NULL means RUNNER_DISPATCH_TIMEOUT.
    ADD COLUMN timeout_ms     integer CHECK (timeout_ms BETWEEN 100 AND 900000);

-- jobs keeps only the latest attempt (worker, started_at, last_error). This
-- keeps all of them: what really happened to a job, for debugging and the dashboard.
CREATE TABLE job_attempts (
    job_id      uuid NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    attempt     integer NOT NULL,
    worker      text NOT NULL,
    started_at  timestamptz NOT NULL,
    finished_at timestamptz NOT NULL,
    outcome     text NOT NULL CHECK (outcome IN ('completed', 'failed')),
    error       text,
    PRIMARY KEY (job_id, attempt)
);

-- The dashboard's timeline and throughput read recent attempts.
CREATE INDEX job_attempts_finished_idx ON job_attempts (finished_at);
