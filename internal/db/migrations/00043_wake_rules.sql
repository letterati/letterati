-- +goose Up

-- What wakes an agent, and how: its own rules, which come before those that every
-- agent has (internal/events). Without an event a rule is for all of them, and
-- without a place or a conversation it is for wherever that happens.
CREATE TABLE wake_rules (
    agent_id        uuid    NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    event           text    NOT NULL,
    place           text    NOT NULL CHECK (place IN ('', 'main', 'rooms', 'private')),
    conversation_id uuid    REFERENCES conversations (id) ON DELETE CASCADE,
    wake            text    NOT NULL CHECK (wake IN ('now', 'quiet', 'never')),
    -- How long nothing more has to have come.
    quiet_seconds   integer CHECK (quiet_seconds > 0),
    CHECK (conversation_id IS NULL OR place = ''),
    CHECK ((wake = 'quiet') = (quiet_seconds IS NOT NULL)),
    UNIQUE NULLS NOT DISTINCT (agent_id, event, place, conversation_id)
);

-- When a member is to wake for something it has not seen. With several rules that is
-- different for each, so it stands here, and in wakes the first of them. What waits
-- until it is quiet is put off when more comes that waits as long, but not past
-- latest_at.
ALTER TABLE deliveries ADD COLUMN due_at timestamptz, ADD COLUMN quiet_seconds integer, ADD COLUMN latest_at timestamptz,
    ADD CHECK ((quiet_seconds IS NULL) = (latest_at IS NULL));
UPDATE deliveries d SET due_at = w.due_at FROM wakes w WHERE w.member_id = d.member_id AND d.state = 'pending' AND d.wakes;
ALTER TABLE wakes DROP COLUMN since;

-- After how long without a word in its main conversation an agent takes a nap; NULL
-- when it wants none.
ALTER TABLE agents ADD COLUMN nap_minutes integer DEFAULT 120 CHECK (nap_minutes > 0);

-- What an agent waits for in a room.
CREATE TABLE awaits (
    agent_id        uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    -- Each agent counts its own from 1, and none is given twice.
    number          integer     NOT NULL CHECK (number > 0),
    -- The agent, in the conversation it set this in.
    member_id       uuid        NOT NULL REFERENCES members (id),
    -- The room it is about.
    conversation_id uuid        NOT NULL REFERENCES conversations (id),
    -- How long nobody else is to have said anything there; NULL when it waits for the
    -- coding agent there to stop.
    quiet_seconds   integer     CHECK (quiet_seconds > 0),
    -- When it has been quiet for that long; NULL for one that has come true and waits
    -- for the next word.
    due_at          timestamptz CHECK (due_at IS NULL OR quiet_seconds IS NOT NULL),
    every           boolean     NOT NULL,
    text            text        NOT NULL CHECK (text <> ''),
    -- When it is given up; NULL for never.
    until_at        timestamptz,
    -- How often it has come true.
    met             integer     NOT NULL DEFAULT 0,
    state           text        NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'over', 'cancelled')),
    set_at          timestamptz NOT NULL,
    PRIMARY KEY (agent_id, number)
);
CREATE INDEX awaits_waiting ON awaits (conversation_id) WHERE state = 'waiting';

-- await: something an agent waited for has come true, or it has given up. It is for
-- that agent alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'await'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'await';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'await';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'await';
-- As in 00015: a turn ended behind the last event before it, and what the user has
-- read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'await')
FROM events e WHERE e.id = c.after_event_id AND e.kind = 'await';
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'await')
FROM events e WHERE e.id = m.read_event_id AND e.kind = 'await';
DELETE FROM events WHERE kind = 'await';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced'));
DROP TABLE awaits;
ALTER TABLE agents DROP COLUMN nap_minutes;
ALTER TABLE wakes ADD COLUMN since timestamptz;
UPDATE wakes SET since = due_at;
ALTER TABLE wakes ALTER COLUMN since SET NOT NULL;
ALTER TABLE deliveries DROP COLUMN due_at, DROP COLUMN quiet_seconds, DROP COLUMN latest_at;
DROP TABLE wake_rules;
