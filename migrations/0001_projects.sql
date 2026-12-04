-- uuidv7() needs Postgres 18 (docs/decisions/003-postgres-18.md).
CREATE TABLE projects (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    slug       text NOT NULL UNIQUE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
