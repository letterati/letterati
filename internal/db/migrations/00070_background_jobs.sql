-- +goose Up

-- What Letterati still has to do by itself with a model, such as to give a room a title
-- (internal/jobs). It is written down with what it comes of, so that it is done though the
-- core is killed in between, and its row goes in the transaction that keeps its result.
-- What was said is not in here, but only where to find it.
CREATE TABLE background_jobs (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind       text        NOT NULL,
    -- Whose models do it; none for the default ones. While the agent is dormant it waits.
    agent_id   uuid        REFERENCES agents (person_id) ON DELETE CASCADE,
    -- What it is about, by an id that its kind knows.
    about      text        NOT NULL,
    -- How often it was tried, and when it is the next time.
    tries      integer     NOT NULL DEFAULT 0,
    due_at     timestamptz NOT NULL,
    -- From then on nobody has any use for it.
    expires_at timestamptz NOT NULL,
    UNIQUE (kind, about)
);
CREATE INDEX background_jobs_due ON background_jobs (due_at);
