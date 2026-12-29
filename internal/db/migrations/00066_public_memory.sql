-- +goose Up

-- What an agent keeps for all of its conversations, those with people other than the user
-- among them. The agent writes it, and so does the user: there is no step then. Every
-- change is a version with the whole text, and the last one holds.
CREATE TABLE public_memories (
    agent_id   uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    version    integer     NOT NULL CHECK (version > 0),
    text       text        NOT NULL,
    step       bigint,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, version),
    FOREIGN KEY (agent_id, step) REFERENCES timeline (agent_id, seq) ON DELETE CASCADE
);

-- What it was when the context began, beside memory.
ALTER TABLE contexts ADD COLUMN public_memory text NOT NULL DEFAULT '';
