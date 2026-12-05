-- Phase 7, second part: a limit per key inside a queue ("one job per
-- customer at a time") and a rate limit per queue ("at most 60 per minute").
--
-- Both ride on the queue row lock the claim already takes for limited queues
-- (0010): while one claimer holds it, nobody else claims from that queue, so
-- counting running jobs per key and spending rate tokens are race-free.

ALTER TABLE jobs ADD COLUMN concurrency_key text CHECK (length(concurrency_key) BETWEEN 1 AND 255);

ALTER TABLE queues
    ADD COLUMN key_concurrency integer CHECK (key_concurrency BETWEEN 1 AND 10000),
    -- A token bucket: up to rate_limit claims per rate_period_ms, refilled
    -- continuously. rate_tokens and rate_refilled_at are its state.
    ADD COLUMN rate_limit integer CHECK (rate_limit BETWEEN 1 AND 1000000),
    ADD COLUMN rate_period_ms integer CHECK (rate_period_ms BETWEEN 1000 AND 86400000),
    ADD COLUMN rate_tokens double precision,
    ADD COLUMN rate_refilled_at timestamptz,
    ADD CONSTRAINT queues_rate_pair CHECK ((rate_limit IS NULL) = (rate_period_ms IS NULL)),
    -- Whether the claim must take this queue's lock. Kept by Postgres, so the
    -- claim's "everything else" query cannot forget a kind of limit.
    ADD COLUMN managed boolean GENERATED ALWAYS AS
        (concurrency IS NOT NULL OR key_concurrency IS NOT NULL OR rate_limit IS NOT NULL) STORED;
