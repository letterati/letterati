-- +goose Up

-- turn: that a coding agent's turn has ended without a last word, or could not
-- even begin. It is for the agent there alone; pages are shown the turn itself.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'turn';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'turn';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'turn';
-- A turn ended behind the last event before it, whatever that was.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'turn')
FROM events e WHERE e.id = c.after_event_id AND e.kind = 'turn';
DELETE FROM events WHERE kind = 'turn';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command'));
