-- Phase 5, second part: deduplication. While a job with the same dedup_key
-- is unfinished in the queue (and, with a window, while one was created
-- within it), enqueueing returns that job instead of a new one. A unique
-- index cannot express "within the last hour", so enqueue serializes on an
-- advisory lock per key and looks this index up (queue.EnqueueWith).
ALTER TABLE jobs ADD COLUMN dedup_key text CHECK (length(dedup_key) BETWEEN 1 AND 255);
CREATE INDEX jobs_dedup_idx ON jobs (project_id, queue, dedup_key, created_at) WHERE dedup_key IS NOT NULL;
