-- +goose Up

-- The calls of a model that are made for an agent beside its own steps: to search the web, to
-- draw, to say something aloud. Nothing of what was asked or answered is in here. Each is
-- there before the provider is asked, since that may cost money whatever becomes of the
-- answer.
CREATE TABLE jobs (
    id            bigint           GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id      uuid             NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    purpose       text             NOT NULL CHECK (purpose IN ('search', 'draw', 'speak')),
    provider      text             NOT NULL,
    model         text             NOT NULL,
    began_at      timestamptz      NOT NULL,
    -- How it ended: internal/jobs. NULL while it goes on.
    result        text,
    -- NULL while it goes on, and of one that nobody saw the end of.
    took_ms       bigint,
    -- What the provider counted, and NULL where it did not. What was read from its cache is
    -- in the input as well.
    input_tokens  bigint,
    cached_tokens bigint,
    output_tokens bigint,
    -- In dollars, by the prices of that time. NULL where nobody knows it, which is not 0.
    cost          double precision
);
CREATE INDEX jobs_agent ON jobs (agent_id, id);
