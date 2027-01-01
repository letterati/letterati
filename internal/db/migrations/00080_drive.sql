-- +goose Up

-- What an agent keeps for later, apart from any machine: each file under its path. There
-- are no directories but those that the paths speak of.
CREATE TABLE drive_files (
    agent_id        uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    -- A private chat or a group with people from outside has files of its own there, and sees
    -- no others. NULL is for those of the agent itself.
    conversation_id uuid        REFERENCES conversations (id) ON DELETE CASCADE,
    path            text        NOT NULL CHECK (path <> ''),
    -- A row of its own, which is part of no message, so no agent has it by its number. What
    -- is in it never changes: a file that is changed has another one.
    file_id         uuid        NOT NULL UNIQUE REFERENCES files (id),
    modified_at     timestamptz NOT NULL,
    UNIQUE NULLS NOT DISTINCT (agent_id, conversation_id, path)
);
