-- +goose Up

-- A command that goes on in a Space after its call was answered, and whose end
-- the agent has not been told of. The row decides who tells it: whoever
-- deletes it does so, in the same transaction.
CREATE TABLE background_commands (
    process_id text        NOT NULL,
    -- No foreign key: that a Space is deleted has to be told, too.
    space_id   uuid        NOT NULL,
    -- What the Space was called, for the same reason.
    space_name text        NOT NULL,
    -- The beginning of the command, in case the machine cannot say it any more.
    command    text        NOT NULL,
    -- The agent, in the conversation it started the command in.
    member_id  uuid        NOT NULL REFERENCES members (id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    PRIMARY KEY (space_id, process_id)
);

-- command: how a command ended that went on in the background. It is for the
-- agent that started it alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'command';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'command';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'command';
DELETE FROM events WHERE kind = 'command';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass'));
DROP TABLE background_commands;
