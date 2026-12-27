-- +goose Up

-- What waits for the user in a room with a coding agent, until an agent is told that they
-- are at no page (internal/rooms), or it is over. It is gone with the event that tells it,
-- in one transaction, so that it is told once.
CREATE TABLE user_waits (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id uuid        NOT NULL REFERENCES conversations (id),
    -- What the user is asked to approve; NULL for the end of a turn that they gave it.
    request_id      uuid        REFERENCES coding_requests (id),
    -- internal/events.Waits, without the room.
    body            jsonb       NOT NULL,
    since           timestamptz NOT NULL
);
CREATE INDEX user_waits_conversation ON user_waits (conversation_id);

-- away: what waits for the user in rooms. It is for the agent alone that is to tell them.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'terminal', 'profile', 'avatar', 'invited', 'group', 'reaction', 'away'));
