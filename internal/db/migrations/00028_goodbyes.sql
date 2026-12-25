-- +goose Up

-- When the user said goodbye to the agent; NULL while they have not. Until the
-- agent is dormant as well it is saying goodbye itself: it is awake for that in its
-- main conversation and nowhere else, and nobody reaches it any more. Then the two
-- have parted, until they meet again. One that is dormant without this is paused.
ALTER TABLE agents ADD COLUMN goodbye_at timestamptz,
    -- There is nobody to part from before the first answer.
    ADD CONSTRAINT agents_met CHECK (awake_at IS NOT NULL OR dormant_since IS NULL AND goodbye_at IS NULL);

-- unheard: it was on its way when the two parted. It is not handed over later, but
-- can be looked up, as anything that was said.
ALTER TABLE deliveries DROP CONSTRAINT deliveries_state_check;
ALTER TABLE deliveries ADD CONSTRAINT deliveries_state_check CHECK (state IN ('pending', 'seen', 'handled', 'unheard'));

-- What was called parting was a pause, and has its name from now on.
-- paused and resumed: the user paused an agent, and had it go on. The user is told
-- where the agent is, and so are the other agents there. In its main conversation
-- the second wakes the agent.
-- goodbye: the user says goodbye to an agent, which wakes for that in its main
-- conversation. It alone is told.
-- parted: the goodbye is over. The user is told where the agent was, and so are the
-- other agents there. met: the two meet again, and the agent wakes for that.
DROP INDEX events_ending;
ALTER TABLE events DROP CONSTRAINT events_kind_check;
UPDATE events SET kind = CASE kind WHEN 'parted' THEN 'paused' ELSE 'resumed' END WHERE kind IN ('parted', 'met');
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met'));
CREATE INDEX events_ending ON events (conversation_id, id) WHERE kind IN ('stopped', 'removed', 'paused', 'parted');

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'goodbye';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'goodbye';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'goodbye';
-- As in 00015: a turn ended behind the last event before it, and what the user
-- has read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'goodbye')
FROM events e WHERE e.id = c.after_event_id AND e.kind = 'goodbye';
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'goodbye')
FROM events e WHERE e.id = m.read_event_id AND e.kind = 'goodbye';
DELETE FROM events WHERE kind = 'goodbye';
DROP INDEX events_ending;
ALTER TABLE events DROP CONSTRAINT events_kind_check;
-- Before this there was one word for both.
UPDATE events SET kind = CASE kind WHEN 'paused' THEN 'parted' ELSE 'met' END WHERE kind IN ('paused', 'resumed');
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'parted', 'met'));
CREATE INDEX events_ending ON events (conversation_id, id) WHERE kind IN ('stopped', 'removed', 'parted');
UPDATE deliveries SET state = 'handled' WHERE state = 'unheard';
ALTER TABLE deliveries DROP CONSTRAINT deliveries_state_check;
ALTER TABLE deliveries ADD CONSTRAINT deliveries_state_check CHECK (state IN ('pending', 'seen', 'handled'));
ALTER TABLE agents DROP CONSTRAINT agents_met;
-- Whoever is saying goodbye is as good as gone.
UPDATE agents SET dormant_since = goodbye_at WHERE goodbye_at IS NOT NULL AND dormant_since IS NULL;
ALTER TABLE agents DROP COLUMN goodbye_at;
