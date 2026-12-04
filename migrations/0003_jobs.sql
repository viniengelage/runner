-- state is text + CHECK instead of an enum: new states (retrying, cancelled...)
-- arrive in later phases, and changing a CHECK is simpler than altering an enum.
CREATE TABLE jobs (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    queue       text NOT NULL,
    payload     jsonb NOT NULL,
    state       text NOT NULL DEFAULT 'pending'
                CHECK (state IN ('pending', 'running', 'completed', 'failed')),
    attempts    integer NOT NULL DEFAULT 0,
    last_error  text,
    locked_by   text,
    run_at      timestamptz NOT NULL DEFAULT now(),
    created_at  timestamptz NOT NULL DEFAULT now(),
    started_at  timestamptz,
    finished_at timestamptz
);

-- Partial index: holds only pending jobs, so it stays small no matter how much
-- history piles up, and it matches the claim query's WHERE and ORDER BY.
CREATE INDEX jobs_claim_idx ON jobs (run_at, id) WHERE state = 'pending';

CREATE INDEX jobs_project_idx ON jobs (project_id, created_at DESC);
