-- The dashboard finds each schedule's latest jobs (ListAll, the schedule
-- sheet), and deleting a schedule nulls jobs.schedule_id (ON DELETE SET
-- NULL). Without this index both read the whole jobs table.
CREATE INDEX jobs_schedule_idx ON jobs (schedule_id, id) WHERE schedule_id IS NOT NULL;
