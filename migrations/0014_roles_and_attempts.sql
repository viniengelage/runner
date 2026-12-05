-- Phase 11: what a dashboard user may do, and the sign-in limit shared by
-- every runner instance.

-- operator: everything the dashboard offers. viewer: reads only. Existing
-- users keep doing what they did.
ALTER TABLE users ADD COLUMN role text NOT NULL DEFAULT 'operator' CHECK (role IN ('viewer', 'operator'));

-- Password checks per email in the current window. A row is reserved before
-- the password is checked (users.Attempt), so parallel guesses and other
-- instances cannot slip past the limit.
CREATE TABLE login_attempts (
    key   text PRIMARY KEY,
    count integer NOT NULL,
    since timestamptz NOT NULL
);
CREATE INDEX login_attempts_since_idx ON login_attempts (since);
