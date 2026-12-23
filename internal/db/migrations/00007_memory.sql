-- +goose Up

-- What an agent keeps for itself: a list that every context begins with,
-- named '', and documents the list points to. Every change is a version with
-- the whole text, and the last one holds. An empty text means that the
-- document is gone.
CREATE TABLE memories (
    agent_id   uuid        NOT NULL,
    name       text        NOT NULL,
    version    integer     NOT NULL CHECK (version > 0),
    text       text        NOT NULL,
    -- The step whose call made it. It goes with that, when a first letter is
    -- taken back.
    step       bigint      NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, name, version),
    FOREIGN KEY (agent_id, step) REFERENCES timeline (agent_id, seq) ON DELETE CASCADE
);

-- The list as it was when the context began. What changed since then is in
-- the context as the calls that changed it, so the beginning of every request
-- stays the same, and with it the provider's cache.
ALTER TABLE contexts ADD COLUMN memory text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE contexts DROP COLUMN memory;
DROP TABLE memories;
