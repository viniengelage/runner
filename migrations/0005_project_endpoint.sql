-- Phase 2: the runner calls each project's app over HTTP.
--
-- endpoint_url: where jobs are POSTed. NULL means "not configured yet" and jobs
-- fail with a clear error. 'simulate://' keeps the in-process fake handler, for
-- the dashboard playground and demos.
--
-- signing_secret: the HMAC key shared with the app. Unlike API keys it is stored
-- in clear text, because the runner has to sign with it (a hash cannot sign).
-- Two random v4 UUIDs give 244 random bits from Postgres' strong RNG.
ALTER TABLE projects
    ADD COLUMN endpoint_url   text,
    ADD COLUMN signing_secret text NOT NULL
        DEFAULT 'rs_' || replace(uuidv4()::text, '-', '') || replace(uuidv4()::text, '-', '');

-- Every project before this migration ran on the simulator: keep it that way.
UPDATE projects SET endpoint_url = 'simulate://';
