-- Phase 5: the client may send the same enqueue twice (it timed out and
-- retried, a user double-clicked, a cron fired on two instances). With an
-- idempotency key, the second request gets the first job back instead of a
-- new one.
ALTER TABLE jobs ADD COLUMN idempotency_key text;

-- The guarantee lives here, not in application code: a SELECT-then-INSERT
-- check races (TestIdempotencyRace shows it). Partial, so jobs without a key
-- cost nothing. Scoped by project: two projects may use the same key.
CREATE UNIQUE INDEX jobs_idempotency_idx ON jobs (project_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
