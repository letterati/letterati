-- +goose Up

-- The exchanges with an agent that the user keeps. first_entry is where one begins on the
-- agent's timeline, which tells one from another (Exchange in internal/timeline). What was
-- said and done in it is read from there each time, so that what the agent goes on to say
-- about it is in it too. The agent is never told.
CREATE TABLE favorites (
    agent_id    uuid        NOT NULL,
    first_entry bigint      NOT NULL,
    kept_at     timestamptz NOT NULL,
    PRIMARY KEY (agent_id, first_entry),
    FOREIGN KEY (agent_id, first_entry) REFERENCES timeline (agent_id, seq) ON DELETE CASCADE
);
