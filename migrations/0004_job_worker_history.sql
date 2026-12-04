-- worker now keeps who ran the job after it finishes (it used to be cleared),
-- so the dashboard can draw what each worker did over time.
ALTER TABLE jobs RENAME COLUMN locked_by TO worker;

CREATE INDEX jobs_finished_idx ON jobs (finished_at) WHERE finished_at IS NOT NULL;
