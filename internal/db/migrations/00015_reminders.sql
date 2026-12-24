-- +goose Up

-- What an agent wants to be woken for at a time it chose. Whoever tells the
-- agent of it moves the row on in the same transaction, so that each time comes
-- once.
CREATE TABLE reminders (
    agent_id  uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    -- Each agent counts its own from 1, and none is given twice.
    number    integer     NOT NULL CHECK (number > 0),
    -- The agent, in the conversation it set this in.
    member_id uuid        NOT NULL REFERENCES members (id),
    -- Every agent has one from the core, which wakes it once a day. Its words
    -- are in internal/prompt, and the row stays when it is cancelled, so that
    -- none is given twice.
    preset    boolean     NOT NULL,
    text      text        NOT NULL CHECK (preset = (text = '')),
    -- Empty when it comes only once.
    repeat    text        NOT NULL CHECK (repeat IN ('', 'daily', 'weekdays', 'weekly', 'monthly')),
    -- The date and the clock it comes at the first time, without a zone: one
    -- that repeats counts from here, in whatever zone it goes by then.
    first_at  timestamp   NOT NULL,
    -- The last day it may come.
    until     date        CHECK (until IS NULL OR repeat <> ''),
    -- The zone it stays with; empty when it goes by the one the user is in.
    time_zone text        NOT NULL,
    -- When it comes next, or when it was to come last.
    due_at    timestamptz NOT NULL,
    state     text        NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'cancelled')),
    set_at    timestamptz NOT NULL,
    ended_at  timestamptz,
    PRIMARY KEY (agent_id, number),
    CHECK ((state = 'pending') = (ended_at IS NULL))
);
CREATE UNIQUE INDEX reminders_preset ON reminders (agent_id) WHERE preset;
CREATE INDEX reminders_due ON reminders (due_at) WHERE state = 'pending';

-- reminder: one of these is due. It is for the agent that set it alone.
-- daily: an agent has got the one from the core. It is for the user alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'reminder';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'reminder';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'reminder';
-- A turn ended behind the last event before it, whatever that was.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind NOT IN ('reminder', 'daily'))
FROM events e WHERE e.id = c.after_event_id AND e.kind IN ('reminder', 'daily');
-- What the user has read stays read.
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind NOT IN ('reminder', 'daily'))
FROM events e WHERE e.id = m.read_event_id AND e.kind IN ('reminder', 'daily');
DELETE FROM events WHERE kind IN ('reminder', 'daily');
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn'));
DROP TABLE reminders;
