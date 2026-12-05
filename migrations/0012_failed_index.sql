-- Phase 10: /metrics and the dashboard count failed jobs (the dead letter) on
-- every scrape. Failed jobs are few, so a partial index keeps that count cheap
-- however many completed jobs the table holds.
CREATE INDEX jobs_failed_queue_idx ON jobs (project_id, queue) WHERE state = 'failed';
