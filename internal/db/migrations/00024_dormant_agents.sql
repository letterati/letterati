-- +goose Up

-- Since when the user and the agent have parted for a time; NULL while they have
-- not. Nothing wakes it until they meet again, and no model is asked for it.
-- What comes for it waits in deliveries, wakes and reminders, as while no core
-- runs.
ALTER TABLE agents ADD COLUMN dormant_since timestamptz;

-- The agent has parted from the user while the command may have been running: it
-- has to end, also when the agent is back by then. Unlike one that is ending, it
-- is still the agent's, which is told how it ended.
ALTER TABLE space_processes ADD COLUMN stopping boolean NOT NULL DEFAULT false;

-- parted and met: the user and an agent part for a time, and meet again. The user
-- is told where the agent is, and so are the other agents there. In its main
-- conversation the second wakes the agent.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'parted', 'met'));

-- Every step of an agent asks for the last of these where it is, and there are few
-- among all that is said in a main conversation.
CREATE INDEX events_ending ON events (conversation_id, id) WHERE kind IN ('stopped', 'removed', 'parted');

-- +goose Down
DROP INDEX events_ending;
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind IN ('parted', 'met');
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind IN ('parted', 'met');
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind IN ('parted', 'met');
-- As in 00015: a turn ended behind the last event before it, and what the user
-- has read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind NOT IN ('parted', 'met'))
FROM events e WHERE e.id = c.after_event_id AND e.kind IN ('parted', 'met');
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind NOT IN ('parted', 'met'))
FROM events e WHERE e.id = m.read_event_id AND e.kind IN ('parted', 'met');
DELETE FROM events WHERE kind IN ('parted', 'met');
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed'));
ALTER TABLE space_processes DROP COLUMN stopping;
ALTER TABLE agents DROP COLUMN dormant_since;
