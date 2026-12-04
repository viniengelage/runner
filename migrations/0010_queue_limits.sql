-- Phase 7 (reduced): a concurrency limit per queue, across all runner
-- instances. A queue with no row here, or with concurrency NULL, is unlimited.
--
-- The row is also the semaphore's lock: a claim for a limited queue locks it
-- (FOR UPDATE SKIP LOCKED) before counting what is running, so two workers
-- cannot both see "1 of 2 running" and both take a job (docs/notes/fase-7.md).
CREATE TABLE queues (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name        text NOT NULL,
    concurrency integer CHECK (concurrency BETWEEN 1 AND 10000),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, name)
);

-- Counting running jobs of one queue, and finding its next pending jobs.
CREATE INDEX jobs_running_queue_idx ON jobs (project_id, queue) WHERE state = 'running';
CREATE INDEX jobs_pending_queue_idx ON jobs (project_id, queue, run_at, id) WHERE state = 'pending';
