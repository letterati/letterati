-- +goose Up

-- The user's terminals in Spaces: that one is there, so that it can be found and ended.
-- What is typed and shown in it, and where it is, is only ever on that machine. The row
-- comes before the terminal and goes after it was ended; one that is over by itself
-- keeps it until the user closes it.
CREATE TABLE terminals (
    id                 uuid PRIMARY KEY,
    space_id           uuid NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    -- The room with a coding agent that it was opened in, or none for the one that is
    -- the Space's own.
    conversation_id    uuid REFERENCES conversations (id) ON DELETE CASCADE,
    opened_at          timestamptz NOT NULL,
    -- Since when it is over because Letterati stopped the machine.
    machine_stopped_at timestamptz
);
CREATE UNIQUE INDEX terminals_own ON terminals (space_id) WHERE conversation_id IS NULL;
CREATE INDEX terminals_space ON terminals (space_id);
CREATE INDEX terminals_conversation ON terminals (conversation_id);
