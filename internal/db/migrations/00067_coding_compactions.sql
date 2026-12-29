-- +goose Up

-- That a coding agent makes the conversation shorter for its model because the user wants
-- it to. This is no turn and nothing that was said, so no agent is told of it and none
-- wakes for it; what it does by itself is a step of a turn.
CREATE TABLE coding_compactions (
    id              uuid        PRIMARY KEY,
    coding_agent_id uuid        NOT NULL REFERENCES coding_agents (id),
    -- It waits for the end of a turn, and for the program.
    state           text        NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'running', 'done', 'stopped', 'failed')),
    -- The user has stopped it. Whoever looks after the coding agent sees to it.
    stopping        boolean     NOT NULL DEFAULT false,
    problem         jsonb,
    asked_at        timestamptz NOT NULL,
    began_at        timestamptz,
    ended_at        timestamptz,
    -- The last event of the room when it began, or when it ended without having begun.
    after_event_id  bigint,
    -- How long the conversation was and is, in tokens; 0 is not known.
    tokens_before   bigint      NOT NULL DEFAULT 0,
    tokens_after    bigint      NOT NULL DEFAULT 0,
    CHECK ((state IN ('waiting', 'running')) = (ended_at IS NULL))
);
CREATE INDEX coding_compactions_coding_agent ON coding_compactions (coding_agent_id, asked_at);
-- One at a time.
CREATE UNIQUE INDEX coding_compactions_open ON coding_compactions (coding_agent_id) WHERE ended_at IS NULL;

-- The last event of the room that a coding agent is in or was.
-- +goose StatementBegin
CREATE FUNCTION last_event_of(coding_agent uuid) RETURNS bigint LANGUAGE sql STABLE AS $$
    SELECT max(e.id) FROM events e JOIN members m ON m.conversation_id = e.conversation_id WHERE m.coding_agent_id = coding_agent
$$;
-- +goose StatementEnd
