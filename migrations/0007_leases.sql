-- Phase 4: a running job is leased, not owned. The worker renews the lease
-- while it works (heartbeat); when the lease runs out, the reaper puts the job
-- back in the queue, because nobody is working on it anymore.
ALTER TABLE jobs ADD COLUMN lease_until timestamptz;

-- Jobs left 'running' by workers that died before this migration (phase 1-3
-- zombies) get an already expired lease, so the reaper picks them up at once.
UPDATE jobs SET lease_until = now() WHERE state = 'running';

-- The reaper's query: running jobs whose lease is over. Partial, like the
-- claim index: it only holds running jobs, a handful at any time.
CREATE INDEX jobs_lease_idx ON jobs (lease_until) WHERE state = 'running';
